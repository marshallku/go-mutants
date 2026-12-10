package mutator

import (
	"go/ast"
	"go/types"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/tools/go/types/typeutil"

	"github.com/marshallku/go-mutants/internal/mutant"
)

const kindCallDrop mutant.Kind = "CALL_DROP"

func init() {
	register(definition{kind: kindCallDrop, name: "call-drop", group: groupAST, find: findCallDrop})
}

var outputPackages = map[string]bool{"log": true, "log/slog": true}

// outputNameStems start the name of a function that prints or logs. The first letter matches in either case.
var outputNameStems = []string{"print", "log"}

var outputNameSuffixes = []string{"", "f", "ln"}

func findCallDrop(p *pass, n ast.Node, _ []ast.Node) []candidate {
	stmt, ok := n.(*ast.ExprStmt)
	if !ok {
		return nil
	}
	call, ok := ast.Unparen(stmt.X).(*ast.CallExpr)
	if !ok {
		return nil
	}
	callee := typeutil.Callee(p.info, call)
	if neverDropped(callee) {
		return nil
	}
	return []candidate{{
		pos:  stmt.Pos(),
		edit: p.removal(p.offset(stmt.Pos()), p.offset(stmt.End())),
		hint: p.outputHint(callee, call),
	}}
}

func neverDropped(callee types.Object) bool {
	switch callee := callee.(type) {
	case *types.Builtin:
		return callee.Name() == "panic"
	case *types.Func:
		return callee.Signature().Recv() != nil && packagePath(callee) == "sync"
	}
	return false
}

// onlyOutput reports an if statement whose condition decides nothing but whether something is printed or
// logged: it has no else, its body holds only output calls, and evaluating the condition changes nothing, so a
// mutant that skips or adds an operand leaves the program state alone. The init statement runs either way.
func (p *pass) onlyOutput(stmt *ast.IfStmt) bool {
	if stmt.Else != nil || len(stmt.Body.List) == 0 || !p.pure(stmt.Cond) {
		return false
	}
	return !slices.ContainsFunc(stmt.Body.List, func(s ast.Stmt) bool {
		expr, ok := s.(*ast.ExprStmt)
		if !ok {
			return true
		}
		call, ok := ast.Unparen(expr.X).(*ast.CallExpr)
		return !ok || p.outputHint(typeutil.Callee(p.info, call), call) == ""
	})
}

// outputHint marks calls that only print or log. callee is nil when the call has no named target.
func (p *pass) outputHint(callee types.Object, call *ast.CallExpr) mutant.Hint {
	if callee == nil {
		return ""
	}
	if namedLikeOutput(callee.Name()) {
		return mutant.HintOutput
	}
	fn, ok := callee.(*types.Func)
	if !ok {
		return ""
	}
	if outputPackages[packagePath(fn)] || p.fprintsToStdStream(fn, call) {
		return mutant.HintOutput
	}
	return ""
}

// namedLikeOutput matches print, Logf, println, printReport and log_event, but not login or printer: after the
// stem the name ends, ends in f or ln, or starts a new word.
func namedLikeOutput(name string) bool {
	for _, stem := range outputNameStems {
		if len(name) < len(stem) || !strings.EqualFold(name[:1], stem[:1]) || name[1:len(stem)] != stem[1:] {
			continue
		}
		rest := name[len(stem):]
		if slices.Contains(outputNameSuffixes, rest) {
			return true
		}
		next, _ := utf8.DecodeRuneInString(rest)
		if next == '_' || unicode.IsUpper(next) || unicode.IsDigit(next) {
			return true
		}
	}
	return false
}
