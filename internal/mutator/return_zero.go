package mutator

import (
	"go/ast"
	"go/types"
	"slices"

	"github.com/marshallku/go-mutants/internal/mutant"
)

const kindReturnZero mutant.Kind = "RETURN_ZERO"

const (
	zeroNumber   = "0"
	zeroString   = `""`
	zeroBool     = "false"
	zeroNil      = "nil"
	emptyLiteral = "{}"
)

func init() {
	register(definition{kind: kindReturnZero, name: "return-zero", group: groupAST, find: findReturnZero})
}

// findReturnZero replaces each returned value with the zero value of the declared result type. A return that
// forwards a multi-value call has fewer expressions than results and is left alone.
func findReturnZero(p *pass, n ast.Node, stack []ast.Node) []candidate {
	ret, ok := n.(*ast.ReturnStmt)
	if !ok {
		return nil
	}
	declared := resultTypes(stack)
	if len(declared) != len(ret.Results) {
		return nil
	}
	var found []candidate
	for i, result := range ret.Results {
		zero, ok := p.zeroValue(declared[i])
		if !ok {
			continue
		}
		found = append(found, candidate{
			pos:        result.Pos(),
			edit:       mutant.Edit{Start: p.offset(result.Pos()), End: p.offset(result.End()), New: zero},
			equivalent: p.alreadyZero(result, zero),
		})
	}
	return found
}

// resultTypes returns the type expression of every result of the innermost function around a node, one per
// result also when several names share a type.
func resultTypes(stack []ast.Node) []ast.Expr {
	for _, n := range slices.Backward(stack) {
		var fn *ast.FuncType
		switch n := n.(type) {
		case *ast.FuncDecl:
			fn = n.Type
		case *ast.FuncLit:
			fn = n.Type
		default:
			continue
		}
		if fn.Results == nil {
			return nil
		}
		var exprs []ast.Expr
		for _, field := range fn.Results.List {
			for range max(len(field.Names), 1) {
				exprs = append(exprs, field.Type)
			}
		}
		return exprs
	}
	return nil
}

// zeroValue spells the zero value of a declared result type. Structs and arrays reuse the type as the
// signature writes it, so the literal is valid wherever the signature is. A type parameter has no literal.
func (p *pass) zeroValue(typeExpr ast.Expr) (string, bool) {
	typ := types.Unalias(p.info.TypeOf(typeExpr))
	if _, ok := typ.(*types.TypeParam); ok {
		return "", false
	}
	switch underlying := typ.Underlying().(type) {
	case *types.Basic:
		return zeroBasic(underlying)
	case *types.Struct, *types.Array:
		return string(p.file.Src[p.offset(typeExpr.Pos()):p.offset(typeExpr.End())]) + emptyLiteral, true
	case *types.Pointer, *types.Slice, *types.Map, *types.Chan, *types.Signature, *types.Interface:
		return zeroNil, true
	}
	return "", false
}

func zeroBasic(basic *types.Basic) (string, bool) {
	switch {
	case basic.Info()&types.IsBoolean != 0:
		return zeroBool, true
	case basic.Info()&types.IsNumeric != 0:
		return zeroNumber, true
	case basic.Info()&types.IsString != 0:
		return zeroString, true
	case basic.Kind() == types.UnsafePointer:
		return zeroNil, true
	}
	return "", false
}

// alreadyZero reports whether result is the literal form of zero. Both boolean literals count: flipping them
// belongs to RETURN_BOOL_FLIP.
func (p *pass) alreadyZero(result ast.Expr, zero string) bool {
	expr := ast.Unparen(result)
	switch zero {
	case zeroBool:
		return p.isUniverse(expr, "true") || p.isUniverse(expr, "false")
	case zeroNil:
		return p.isUniverse(expr, "nil")
	case zeroNumber, zeroString:
		lit, ok := expr.(*ast.BasicLit)
		return ok && lit.Value == zero
	}
	lit, ok := expr.(*ast.CompositeLit)
	return ok && len(lit.Elts) == 0
}
