package mutator

import (
	"go/ast"
	"go/token"
	"go/types"
	"slices"

	"github.com/marshallku/go-mutants/internal/mutant"
)

const (
	kindNegation mutant.Kind = "NEGATION"
	kindLoopCtrl mutant.Kind = "LOOP_CTRL"
	kindAssignOp mutant.Kind = "ASSIGN_OP"
)

// makeArgsWithCapacity is the argument count of make(T, len, cap).
const makeArgsWithCapacity = 3

// swapKind is a token kind that only trades one operator for another.
type swapKind struct {
	kind  mutant.Kind
	name  string
	swaps map[token.Token]token.Token
}

var swapKinds = []swapKind{
	{kind: "COND_BOUNDARY", name: "cond-boundary", swaps: map[token.Token]token.Token{
		token.LSS: token.LEQ, token.LEQ: token.LSS,
		token.GTR: token.GEQ, token.GEQ: token.GTR,
	}},
	{kind: "COND_NEGATE", name: "cond-negate", swaps: map[token.Token]token.Token{
		token.EQL: token.NEQ, token.NEQ: token.EQL,
		token.LSS: token.GEQ, token.GEQ: token.LSS,
		token.GTR: token.LEQ, token.LEQ: token.GTR,
	}},
	{kind: "ARITH", name: "arith", swaps: map[token.Token]token.Token{
		token.ADD: token.SUB, token.SUB: token.ADD,
		token.MUL: token.QUO, token.QUO: token.MUL,
		token.REM:        token.MUL,
		token.ADD_ASSIGN: token.SUB_ASSIGN, token.SUB_ASSIGN: token.ADD_ASSIGN,
		token.MUL_ASSIGN: token.QUO_ASSIGN, token.QUO_ASSIGN: token.MUL_ASSIGN,
		token.REM_ASSIGN: token.MUL_ASSIGN,
	}},
	{kind: "LOGICAL", name: "logical", swaps: map[token.Token]token.Token{
		token.LAND: token.LOR, token.LOR: token.LAND,
	}},
	{kind: "INCDEC", name: "incdec", swaps: map[token.Token]token.Token{
		token.INC: token.DEC, token.DEC: token.INC,
	}},
	{kind: "BITWISE", name: "bitwise", swaps: map[token.Token]token.Token{
		token.AND: token.OR, token.OR: token.AND,
		token.XOR: token.AND, token.AND_NOT: token.AND,
		token.SHL: token.SHR, token.SHR: token.SHL,
		token.AND_ASSIGN: token.OR_ASSIGN, token.OR_ASSIGN: token.AND_ASSIGN,
		token.XOR_ASSIGN: token.AND_ASSIGN, token.AND_NOT_ASSIGN: token.AND_ASSIGN,
		token.SHL_ASSIGN: token.SHR_ASSIGN, token.SHR_ASSIGN: token.SHL_ASSIGN,
	}},
}

func init() {
	for _, k := range swapKinds {
		registerToken(k.kind, k.name, k.find)
	}
	registerToken(kindNegation, "negation", findNegation)
	registerToken(kindLoopCtrl, "loop-ctrl", findLoopCtrl)
	registerToken(kindAssignOp, "assign-op", findAssignOp)
}

// tokenFinder returns the one candidate a token kind has at n, if any.
type tokenFinder func(p *pass, n ast.Node, stack []ast.Node) (candidate, bool)

func registerToken(kind mutant.Kind, name string, find tokenFinder) {
	register(definition{kind: kind, name: name, group: groupToken, find: func(p *pass, n ast.Node, stack []ast.Node) []candidate {
		c, ok := find(p, n, stack)
		if !ok {
			return nil
		}
		c.equivalent = p.inMakeCapacity(n, stack)
		return []candidate{c}
	}})
}

// inMakeCapacity reports whether n lies in the capacity argument of make(T, len, cap): a different capacity
// changes how the slice grows, not what it holds.
func (p *pass) inMakeCapacity(n ast.Node, stack []ast.Node) bool {
	for _, ancestor := range stack {
		call, ok := ancestor.(*ast.CallExpr)
		if !ok || len(call.Args) != makeArgsWithCapacity || !p.isUniverse(call.Fun, "make") {
			continue
		}
		capacity := call.Args[makeArgsWithCapacity-1]
		if capacity.Pos() <= n.Pos() && n.End() <= capacity.End() {
			return true
		}
	}
	return false
}

func (p *pass) retoken(pos token.Pos, old token.Token, replacement string) candidate {
	start := p.offset(pos)
	return candidate{pos: pos, edit: mutant.Edit{Start: start, End: start + len(old.String()), New: replacement}}
}

// operator is the operator token of a binary expression, an assignment or an inc/dec statement.
type operator struct {
	tok token.Token
	pos token.Pos
	// operand is an expression that has the type the operator works on.
	operand ast.Expr
}

func operatorOf(n ast.Node) (operator, bool) {
	switch n := n.(type) {
	case *ast.BinaryExpr:
		return operator{tok: n.Op, pos: n.OpPos, operand: n.X}, true
	case *ast.AssignStmt:
		return operator{tok: n.Tok, pos: n.TokPos, operand: n.Lhs[0]}, true
	case *ast.IncDecStmt:
		return operator{tok: n.Tok, pos: n.TokPos, operand: n.X}, true
	}
	return operator{}, false
}

func (k swapKind) find(p *pass, n ast.Node, _ []ast.Node) (candidate, bool) {
	op, ok := operatorOf(n)
	if !ok {
		return candidate{}, false
	}
	swapped, ok := k.swaps[op.tok]
	if !ok || p.concatenates(op) {
		return candidate{}, false
	}
	return p.retoken(op.pos, op.tok, swapped.String()), true
}

// concatenates reports a + or += on strings, the one swapped operator whose replacement never type-checks.
func (p *pass) concatenates(op operator) bool {
	if op.tok != token.ADD && op.tok != token.ADD_ASSIGN {
		return false
	}
	basic, ok := p.info.TypeOf(op.operand).Underlying().(*types.Basic)
	return ok && basic.Info()&types.IsString != 0
}

func findNegation(p *pass, n ast.Node, _ []ast.Node) (candidate, bool) {
	unary, ok := n.(*ast.UnaryExpr)
	if !ok || unary.Op != token.SUB {
		return candidate{}, false
	}
	return p.retoken(unary.OpPos, token.SUB, ""), true
}

func findLoopCtrl(p *pass, n ast.Node, stack []ast.Node) (candidate, bool) {
	branch, ok := n.(*ast.BranchStmt)
	if !ok || branch.Label != nil {
		return candidate{}, false
	}
	switch {
	case branch.Tok == token.CONTINUE:
		return p.retoken(branch.TokPos, token.CONTINUE, token.BREAK.String()), true
	case branch.Tok == token.BREAK && leavesLoop(stack):
		return p.retoken(branch.TokPos, token.BREAK, token.CONTINUE.String()), true
	}
	return candidate{}, false
}

// leavesLoop reports whether an unlabeled break under stack ends a loop; inside a switch or select it only
// ends that statement, where continue means something else entirely.
func leavesLoop(stack []ast.Node) bool {
	for _, n := range slices.Backward(stack) {
		switch n.(type) {
		case *ast.ForStmt, *ast.RangeStmt:
			return true
		case *ast.SwitchStmt, *ast.TypeSwitchStmt, *ast.SelectStmt, *ast.FuncLit:
			return false
		}
	}
	return false
}

// findAssignOp turns `x op= y` into `x = y`. A shift count of another type than x cannot be assigned to it.
func findAssignOp(p *pass, n ast.Node, _ []ast.Node) (candidate, bool) {
	stmt, ok := n.(*ast.AssignStmt)
	if !ok || stmt.Tok == token.ASSIGN || stmt.Tok == token.DEFINE {
		return candidate{}, false
	}
	if !types.AssignableTo(p.info.TypeOf(stmt.Rhs[0]), p.info.TypeOf(stmt.Lhs[0])) {
		return candidate{}, false
	}
	return p.retoken(stmt.TokPos, stmt.Tok, token.ASSIGN.String()), true
}
