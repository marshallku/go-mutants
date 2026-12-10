package mutator

import (
	"bytes"
	"go/ast"
	"go/types"

	"github.com/marshallku/go-mutants/internal/mutant"
)

const kindFieldDrop mutant.Kind = "FIELD_DROP"

func init() {
	register(definition{kind: kindFieldDrop, name: "field-drop", group: groupAST, find: findFieldDrop})
}

const inlineSpace = " \t"

func findFieldDrop(p *pass, n ast.Node, _ []ast.Node) []candidate {
	lit, ok := n.(*ast.CompositeLit)
	if !ok {
		return nil
	}
	typ := p.info.TypeOf(lit)
	// An elided &T{…} element is recorded with its pointer type.
	if ptr, ok := typ.Underlying().(*types.Pointer); ok {
		typ = ptr.Elem()
	}
	isStruct := false
	switch typ.Underlying().(type) {
	case *types.Struct:
		isStruct = true
	case *types.Map:
	default:
		return nil
	}
	var found []candidate
	for i, elt := range lit.Elts {
		kv, ok := elt.(*ast.KeyValueExpr)
		if !ok {
			continue
		}
		found = append(found, candidate{
			pos:        kv.Pos(),
			edit:       p.elementRemoval(lit, i),
			equivalent: isStruct && p.setsZeroValue(kv),
		})
	}
	return found
}

// setsZeroValue reports whether a struct field is set to the literal false, 0, "" or nil that it would hold
// anyway. A non-nil literal stored in an interface field is not that field's zero value.
func (p *pass) setsZeroValue(kv *ast.KeyValueExpr) bool {
	if p.isUniverse(kv.Value, "nil") {
		return true
	}
	if types.IsInterface(p.info.TypeOf(kv.Key)) {
		return false
	}
	if lit, ok := ast.Unparen(kv.Value).(*ast.BasicLit); ok {
		return lit.Value == "0" || lit.Value == `""`
	}
	return p.isUniverse(kv.Value, "false")
}

// elementRemoval deletes element i together with the comma that separates it from its neighbours.
func (p *pass) elementRemoval(lit *ast.CompositeLit, i int) mutant.Edit {
	src := p.file.Src
	start, end := p.offset(lit.Elts[i].Pos()), p.offset(lit.Elts[i].End())
	if comma := skipInlineSpace(src, end); comma < len(src) && src[comma] == ',' {
		return p.removal(start, skipInlineSpace(src, comma+1))
	}
	if i > 0 {
		start = p.offset(lit.Elts[i-1].End())
	}
	return mutant.Edit{Start: start, End: end}
}

func skipInlineSpace(src []byte, offset int) int {
	return offset + len(src[offset:]) - len(bytes.TrimLeft(src[offset:], inlineSpace))
}
