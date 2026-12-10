package mutator

import (
	"go/ast"

	"github.com/marshallku/go-mutants/internal/mutant"
)

const kindReturnBoolFlip mutant.Kind = "RETURN_BOOL_FLIP"

func init() {
	register(definition{kind: kindReturnBoolFlip, name: "return-flip", group: groupAST, find: findReturnFlip})
}

func findReturnFlip(p *pass, n ast.Node, _ []ast.Node) []candidate {
	ret, ok := n.(*ast.ReturnStmt)
	if !ok {
		return nil
	}
	var found []candidate
	for _, result := range ret.Results {
		flipped := ""
		switch {
		case p.isUniverse(result, "true"):
			flipped = "false"
		case p.isUniverse(result, "false"):
			flipped = "true"
		default:
			continue
		}
		id := ast.Unparen(result)
		found = append(found, candidate{
			pos:  id.Pos(),
			edit: mutant.Edit{Start: p.offset(id.Pos()), End: p.offset(id.End()), New: flipped},
		})
	}
	return found
}
