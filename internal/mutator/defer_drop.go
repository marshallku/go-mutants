package mutator

import (
	"go/ast"

	"github.com/marshallku/go-mutants/internal/mutant"
)

const kindDeferDrop mutant.Kind = "DEFER_DROP"

func init() {
	register(definition{kind: kindDeferDrop, name: "defer-drop", group: groupAST, find: findDeferDrop})
}

func findDeferDrop(p *pass, n ast.Node, _ []ast.Node) []candidate {
	stmt, ok := n.(*ast.DeferStmt)
	if !ok {
		return nil
	}
	return []candidate{{
		pos:  stmt.Pos(),
		edit: p.removal(p.offset(stmt.Pos()), p.offset(stmt.End())),
	}}
}
