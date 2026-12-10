// Package mutator generates the rule-based mutants of one type-checked file.
//
// Each AST kind lives in its own file and registers a definition from init; the token kinds share token.go.
package mutator

import (
	"bytes"
	"cmp"
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"slices"
	"strings"

	"github.com/marshallku/go-mutants/internal/mutant"
	"github.com/marshallku/go-mutants/internal/source"
)

type group string

const (
	groupAST   group = "ast"
	groupToken group = "token"

	selectAll  = "all"
	selectNone = "none"

	outsideFunc = "_"
)

type definition struct {
	kind mutant.Kind
	// name is the spelling accepted by --mutators.
	name  string
	group group
	// find returns the candidates anchored at n. stack holds n's ancestors, outermost first.
	find func(p *pass, n ast.Node, stack []ast.Node) []candidate
}

// candidate is one syntactic mutation site. Every candidate takes an ordinal, also when it is not emitted.
type candidate struct {
	pos  token.Pos
	edit mutant.Edit
	// line, when valid, is where the mutant counts as located instead of at the start of its edit.
	line token.Pos
	hint mutant.Hint
	// equivalent marks a site whose mutant is known to be indistinguishable; it is numbered but not emitted.
	equivalent bool
}

var registry = map[mutant.Kind]definition{}

func register(d definition) {
	registry[d.kind] = d
}

// Select resolves a --mutators value, a comma-separated list of kind names and of the groups all, ast, token
// and none, to the set of selected kinds.
func Select(list string) (map[mutant.Kind]bool, error) {
	selected := map[mutant.Kind]bool{}
	for name := range strings.SplitSeq(list, ",") {
		if name == selectNone {
			continue
		}
		matched := name == selectAll || name == string(groupAST) || name == string(groupToken)
		for kind, d := range registry {
			if name == selectAll || name == string(d.group) || name == d.name {
				selected[kind] = true
				matched = true
			}
		}
		if !matched {
			return nil, fmt.Errorf("unknown mutator %q", name)
		}
	}
	return selected, nil
}

type pass struct {
	file *source.File
	info *types.Info
	tok  *token.File
}

type located struct {
	candidate
	kind mutant.Kind
	fn   string
}

// Generate returns every mutant of every kind for file, in source order. Ordinals count all candidates of a
// kind within a function, so the IDs do not depend on which mutants a caller later filters out.
func Generate(file *source.File) []mutant.Mutant {
	p := &pass{
		file: file,
		info: file.Pkg.Info,
		tok:  file.Pkg.Fset.File(file.Syntax.FileStart),
	}
	var found []located
	var stack []ast.Node
	ast.Inspect(file.Syntax, func(n ast.Node) bool {
		if n == nil {
			stack = stack[:len(stack)-1]
			return true
		}
		for kind, d := range registry {
			for _, c := range d.find(p, n, stack) {
				found = append(found, located{candidate: c, kind: kind, fn: enclosingFunc(stack)})
			}
		}
		stack = append(stack, n)
		return true
	})
	slices.SortStableFunc(found, func(a, b located) int {
		return cmp.Or(cmp.Compare(a.pos, b.pos), cmp.Compare(a.kind, b.kind))
	})

	type counter struct {
		fn   string
		kind mutant.Kind
	}
	ordinals := map[counter]int{}
	var mutants []mutant.Mutant
	for _, c := range found {
		key := counter{c.fn, c.kind}
		ordinals[key]++
		if c.equivalent {
			continue
		}
		mutants = append(mutants, mutant.Mutant{
			ID:    fmt.Sprintf("%s:%s:%s:%d", file.Rel, c.fn, c.kind, ordinals[key]),
			Kind:  c.kind,
			File:  file.Rel,
			Abs:   file.Abs,
			Pkg:   file.Pkg.ImportPath,
			Func:  c.fn,
			Line:  p.lineOf(c.candidate),
			Edits: []mutant.Edit{c.edit},
			Hint:  c.hint,
		})
	}
	return mutants
}

// enclosingFunc names the top-level function around a node: "Recv.Method" for methods, "_" outside functions.
func enclosingFunc(stack []ast.Node) string {
	for _, n := range stack {
		decl, ok := n.(*ast.FuncDecl)
		if !ok {
			continue
		}
		if decl.Recv == nil {
			return decl.Name.Name
		}
		return receiverName(decl.Recv.List[0].Type) + "." + decl.Name.Name
	}
	return outsideFunc
}

func receiverName(expr ast.Expr) string {
	for {
		switch t := expr.(type) {
		case *ast.StarExpr:
			expr = t.X
		case *ast.IndexExpr:
			expr = t.X
		case *ast.IndexListExpr:
			expr = t.X
		case *ast.Ident:
			return t.Name
		default:
			return outsideFunc
		}
	}
}

func (p *pass) lineOf(c candidate) int {
	if c.line.IsValid() {
		return p.tok.Line(c.line)
	}
	return p.tok.Line(p.tok.Pos(c.edit.Start))
}

func (p *pass) offset(pos token.Pos) int {
	return p.tok.Offset(pos)
}

// removal deletes src[start:end). When only whitespace and a trailing line comment share its lines, the whole
// lines go, so the mutant leaves no blank line behind.
func (p *pass) removal(start, end int) mutant.Edit {
	src := p.file.Src
	lineStart := bytes.LastIndexByte(src[:start], '\n') + 1
	lineEnd := len(src)
	if i := bytes.IndexByte(src[end:], '\n'); i >= 0 {
		lineEnd = end + i + 1
	}
	before := bytes.TrimSpace(src[lineStart:start])
	after := bytes.TrimSpace(src[end:lineEnd])
	if len(before) == 0 && (len(after) == 0 || bytes.HasPrefix(after, []byte("//"))) {
		return mutant.Edit{Start: lineStart, End: lineEnd}
	}
	return mutant.Edit{Start: start, End: end}
}

func (p *pass) isUniverse(expr ast.Expr, name string) bool {
	id, ok := ast.Unparen(expr).(*ast.Ident)
	return ok && p.info.Uses[id] == types.Universe.Lookup(name)
}

func (p *pass) isStdStream(expr ast.Expr) bool {
	sel, ok := ast.Unparen(expr).(*ast.SelectorExpr)
	if !ok {
		return false
	}
	v, ok := p.info.Uses[sel.Sel].(*types.Var)
	return ok && packagePath(v) == "os" && (v.Name() == "Stdout" || v.Name() == "Stderr")
}

func packagePath(obj types.Object) string {
	if obj.Pkg() == nil {
		return ""
	}
	return obj.Pkg().Path()
}

func (p *pass) fprintsToStdStream(fn *types.Func, call *ast.CallExpr) bool {
	return packagePath(fn) == "fmt" && strings.HasPrefix(fn.Name(), "Fprint") &&
		len(call.Args) > 0 && p.isStdStream(call.Args[0])
}
