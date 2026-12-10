package mutator

import (
	"go/ast"

	"github.com/marshallku/go-mutants/internal/mutant"
)

const kindLoopBreak mutant.Kind = "LOOP_BREAK"

const trailingBreak = "; break"

func init() {
	register(definition{kind: kindLoopBreak, name: "loop-break", group: groupAST, find: findLoopBreak})
}

// findLoopBreak ends a loop after its first iteration. The mutant is located at the body's opening brace, so
// that a changed loop header selects it although the edit sits at the end of the body.
func findLoopBreak(p *pass, n ast.Node, _ []ast.Node) []candidate {
	var body *ast.BlockStmt
	switch loop := n.(type) {
	case *ast.ForStmt:
		body = loop.Body
	case *ast.RangeStmt:
		body = loop.Body
	default:
		return nil
	}
	if len(body.List) == 0 {
		return nil
	}
	last := body.List[len(body.List)-1]
	return []candidate{{
		pos:        n.Pos(),
		edit:       p.trailingBreak(last),
		line:       body.Lbrace,
		equivalent: p.leavesBody(last),
	}}
}

func (p *pass) trailingBreak(last ast.Stmt) mutant.Edit {
	end := p.offset(last.End())
	return mutant.Edit{Start: end, End: end, New: trailingBreak}
}

// leavesBody reports a statement that never falls through to what follows it, which makes a break after it
// unreachable.
func (p *pass) leavesBody(stmt ast.Stmt) bool {
	switch stmt := stmt.(type) {
	case *ast.ReturnStmt, *ast.BranchStmt:
		return true
	case *ast.ExprStmt:
		call, ok := ast.Unparen(stmt.X).(*ast.CallExpr)
		return ok && p.isUniverse(call.Fun, "panic")
	}
	return false
}
