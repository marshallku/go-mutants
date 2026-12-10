package mutator

import (
	"go/ast"
	"go/token"
	"go/types"

	"github.com/marshallku/go-mutants/internal/mutant"
)

const kindAppendSkip mutant.Kind = "APPEND_SKIP"

// appendMinArgs is the slice plus at least one appended element.
const appendMinArgs = 2

func init() {
	register(definition{kind: kindAppendSkip, name: "append-skip", group: groupAST, find: findAppendSkip})
}

func findAppendSkip(p *pass, n ast.Node, _ []ast.Node) []candidate {
	stmt, ok := n.(*ast.AssignStmt)
	if !ok || stmt.Tok != token.ASSIGN || len(stmt.Lhs) != 1 || len(stmt.Rhs) != 1 {
		return nil
	}
	call, ok := ast.Unparen(stmt.Rhs[0]).(*ast.CallExpr)
	if !ok || !p.isUniverse(call.Fun, "append") || len(call.Args) < appendMinArgs {
		return nil
	}
	if types.ExprString(stmt.Lhs[0]) != types.ExprString(call.Args[0]) {
		return nil
	}
	return []candidate{{
		pos:  stmt.Pos(),
		edit: p.removal(p.offset(stmt.Pos()), p.offset(stmt.End())),
	}}
}
