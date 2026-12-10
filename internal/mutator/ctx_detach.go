package mutator

import (
	"go/ast"
	"go/types"
	"strconv"

	"golang.org/x/tools/go/types/typeutil"

	"github.com/marshallku/go-mutants/internal/mutant"
)

const kindCtxDetach mutant.Kind = "CTX_DETACH"

const (
	contextPath     = "context"
	contextType     = "Context"
	detachedContext = ".Background()"

	blankImport = "_"
	dotImport   = "."
)

var detachedConstructors = map[string]bool{"Background": true, "TODO": true}

func init() {
	register(definition{kind: kindCtxDetach, name: "ctx-detach", group: groupAST, find: findCtxDetach})
}

func findCtxDetach(p *pass, n ast.Node, _ []ast.Node) []candidate {
	call, ok := n.(*ast.CallExpr)
	if !ok {
		return nil
	}
	qualifier, ok := p.importedAs(contextPath)
	if !ok {
		return nil
	}
	var found []candidate
	for _, arg := range call.Args {
		if !p.info.Types[arg].IsValue() || !isContext(p.info.TypeOf(arg)) {
			continue
		}
		found = append(found, candidate{
			pos:        arg.Pos(),
			edit:       mutant.Edit{Start: p.offset(arg.Pos()), End: p.offset(arg.End()), New: qualifier + detachedContext},
			equivalent: p.isDetached(arg),
		})
	}
	return found
}

// importedAs returns the name the file refers to the package at path by. A blank or dot import gives none.
func (p *pass) importedAs(path string) (string, bool) {
	for _, spec := range p.file.Syntax.Imports {
		if imported, err := strconv.Unquote(spec.Path.Value); err != nil || imported != path {
			continue
		}
		if spec.Name == nil {
			return path, true
		}
		if spec.Name.Name != blankImport && spec.Name.Name != dotImport {
			return spec.Name.Name, true
		}
	}
	return "", false
}

func isContext(typ types.Type) bool {
	named, ok := types.Unalias(typ).(*types.Named)
	return ok && packagePath(named.Obj()) == contextPath && named.Obj().Name() == contextType
}

func (p *pass) isDetached(arg ast.Expr) bool {
	call, ok := ast.Unparen(arg).(*ast.CallExpr)
	if !ok {
		return false
	}
	fn, ok := typeutil.Callee(p.info, call).(*types.Func)
	return ok && packagePath(fn) == contextPath && detachedConstructors[fn.Name()]
}
