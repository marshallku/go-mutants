package mutator

import (
	"go/ast"
	"go/token"
	"go/types"
	"slices"
	"strings"

	"golang.org/x/tools/go/types/typeutil"

	"github.com/marshallku/go-mutants/internal/mutant"
)

const kindErrorBranchSkip mutant.Kind = "ERROR_BRANCH_SKIP"

func init() {
	register(definition{kind: kindErrorBranchSkip, name: "error-branch", group: groupAST, find: findErrorBranch})
}

// findErrorBranch disables `if x != nil` for an x of type error. Appending `&& false` instead of replacing the
// condition keeps a variable declared in the if's init statement used.
func findErrorBranch(p *pass, n ast.Node, stack []ast.Node) []candidate {
	stmt, ok := n.(*ast.IfStmt)
	if !ok {
		return nil
	}
	checked := p.nilComparedError(stmt.Cond)
	if checked == nil {
		return nil
	}
	end := p.offset(stmt.Cond.End())
	found := candidate{
		pos:        stmt.Pos(),
		edit:       mutant.Edit{Start: end, End: end, New: " && false"},
		equivalent: p.assignedFromStdStreamWrite(checked, stmt, stack),
	}
	if p.onlyOutput(stmt) {
		found.hint = mutant.HintOutput
	}
	return []candidate{found}
}

func (p *pass) nilComparedError(cond ast.Expr) ast.Expr {
	bin, ok := ast.Unparen(cond).(*ast.BinaryExpr)
	if !ok || bin.Op != token.NEQ {
		return nil
	}
	errorType := types.Universe.Lookup("error").Type()
	for _, operands := range [][2]ast.Expr{{bin.X, bin.Y}, {bin.Y, bin.X}} {
		if p.isUniverse(operands[1], "nil") && types.Identical(p.info.TypeOf(operands[0]), errorType) {
			return operands[0]
		}
	}
	return nil
}

// assignedFromStdStreamWrite reports whether the checked error comes from a write to os.Stdout or os.Stderr,
// a failure tests cannot provoke. Only the if's init statement and the statement right before the if count.
func (p *pass) assignedFromStdStreamWrite(checked ast.Expr, stmt *ast.IfStmt, stack []ast.Node) bool {
	id, ok := ast.Unparen(checked).(*ast.Ident)
	if !ok {
		return false
	}
	for _, source := range []ast.Stmt{stmt.Init, previousStmt(stmt, stack[len(stack)-1])} {
		assign, ok := source.(*ast.AssignStmt)
		if !ok {
			continue
		}
		assigns := slices.ContainsFunc(assign.Lhs, func(lhs ast.Expr) bool {
			target, ok := lhs.(*ast.Ident)
			return ok && p.info.ObjectOf(target) == p.info.ObjectOf(id)
		})
		if assigns {
			return slices.ContainsFunc(assign.Rhs, p.writesStdStream)
		}
	}
	return false
}

func previousStmt(stmt ast.Stmt, parent ast.Node) ast.Stmt {
	var list []ast.Stmt
	switch parent := parent.(type) {
	case *ast.BlockStmt:
		list = parent.List
	case *ast.CaseClause:
		list = parent.Body
	case *ast.CommClause:
		list = parent.Body
	}
	if i := slices.Index(list, stmt); i > 0 {
		return list[i-1]
	}
	return nil
}

// writesStdStream matches fmt.Print*, fmt.Fprint*(os.Stdout|os.Stderr, …) and os.Stdout.Write* / os.Stderr.Write*.
func (p *pass) writesStdStream(expr ast.Expr) bool {
	call, ok := ast.Unparen(expr).(*ast.CallExpr)
	if !ok {
		return false
	}
	fn, ok := typeutil.Callee(p.info, call).(*types.Func)
	if !ok {
		return false
	}
	if packagePath(fn) == "fmt" && strings.HasPrefix(fn.Name(), "Print") {
		return true
	}
	if p.fprintsToStdStream(fn, call) {
		return true
	}
	sel, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	return ok && strings.HasPrefix(fn.Name(), "Write") && p.isStdStream(sel.X)
}
