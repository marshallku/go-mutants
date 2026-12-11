package mutator

import (
	"go/ast"
	"go/types"

	"github.com/marshallku/go-mutants/internal/mutant"
)

const kindDeferDrop mutant.Kind = "DEFER_DROP"

func init() {
	register(definition{kind: kindDeferDrop, name: "defer-drop", group: groupAST, find: findDeferDrop})
}

func findDeferDrop(p *pass, n ast.Node, stack []ast.Node) []candidate {
	stmt, ok := n.(*ast.DeferStmt)
	if !ok {
		return nil
	}
	return []candidate{{
		pos:        stmt.Pos(),
		edit:       p.removal(p.offset(stmt.Pos()), p.offset(stmt.End())),
		equivalent: p.isCancelFunc(stmt.Call.Fun) && !startsGoroutine(stack),
	}}
}

// isCancelFunc reports a value of type context.CancelFunc. Not calling it when the function returns only leaves
// the context's timer and its registration with the parent to expire on their own, unless a goroutine that
// outlives the function waits on the context.
func (p *pass) isCancelFunc(expr ast.Expr) bool {
	named, ok := types.Unalias(p.info.TypeOf(expr)).(*types.Named)
	return ok && packagePath(named.Obj()) == "context" && named.Obj().Name() == "CancelFunc"
}

// startsGoroutine reports a go statement anywhere in the outermost function around stack's innermost node,
// function literals included.
func startsGoroutine(stack []ast.Node) bool {
	// A defer statement always lies in a function, so the search ends before the stack does.
	for i := 0; ; i++ {
		switch stack[i].(type) {
		case *ast.FuncDecl, *ast.FuncLit:
			return containsGo(stack[i])
		}
	}
}

func containsGo(root ast.Node) bool {
	found := false
	ast.Inspect(root, func(n ast.Node) bool {
		_, isGo := n.(*ast.GoStmt)
		found = found || isGo
		return !found
	})
	return found
}
