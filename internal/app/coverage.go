package app

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/token"
	"os"
	"unicode"

	"golang.org/x/tools/go/ast/astutil"

	"github.com/marshallku/go-mutants/internal/coverage"
	"github.com/marshallku/go-mutants/internal/mutant"
	"github.com/marshallku/go-mutants/internal/source"
)

const (
	runDirPattern    = "go-mutants-"
	coverProfileName = "cover.out"
)

// probe finds the mutants whose change the baseline tests never executed.
type probe struct {
	// module is the module path, which starts every file name of a cover profile.
	module string
	// files holds the mutated files by absolute path.
	files map[string]*source.File
	// changes holds, by mutant ID, the edits a rule-based mutant makes itself, without the repairs of the
	// pre-filter: a repair only keeps the file compiling, wherever it lands. A patch has no entry and always
	// runs, because its text may close the block around it and so run where the replaced lines never did.
	changes map[string][]mutant.Edit
}

// unexecuted reads the cover profile the baseline wrote and returns the test for runner.Config.Unexecuted: a
// mutant is unexecuted when, for every edit it makes, the statement that holds the edit starts within coverage
// blocks that never ran.
func (p *probe) unexecuted(profilePath string) (func(mutant.Mutant) bool, error) {
	file, err := os.Open(profilePath)
	if err != nil {
		return nil, fmt.Errorf("cover profile: %w", err)
	}
	defer file.Close()
	profile, err := coverage.Parse(file, p.module)
	if err != nil {
		return nil, err
	}
	return func(m mutant.Mutant) bool {
		changes := p.changes[m.ID]
		for _, e := range changes {
			entry, ok := entryOf(p.files[m.Abs], e)
			if !ok || !profile.Unexecuted(m.File, entry) {
				return false
			}
		}
		return len(changes) > 0
	}, nil
}

// entryOf returns where the code that e changes in file starts to run: the start of the innermost statement
// around it that the cover tool counts at. Nothing in a statement runs before the statement is entered, a
// function literal aside, whose body holds statements of its own. There is no such place outside every function
// and in a function with a goto, whose target runs without passing the count ahead of it.
func entryOf(file *source.File, e mutant.Edit) (coverage.Pos, bool) {
	fset := file.Pkg.Fset
	at := fset.File(file.Syntax.FileStart).Pos(changeStart(file.Src, e))
	path, _ := astutil.PathEnclosingInterval(file.Syntax, at, at+1)
	entry := token.NoPos
	for i, node := range path {
		switch {
		case !entry.IsValid():
			if counted(path, i) {
				entry = node.Pos()
			}
		case isFunction(node):
			if jumps(node) {
				return coverage.Pos{}, false
			}
			position := fset.Position(entry)
			return coverage.Pos{Line: position.Line, Col: position.Column}, true
		}
	}
	return coverage.Pos{}, false
}

// changeStart returns the offset of the first byte e replaces that is no white space, which no statement
// starts with. An insertion counts as the byte it follows: appended to a statement, as the break after the last
// statement of a loop body is, it runs only after that statement.
func changeStart(src []byte, e mutant.Edit) int {
	if replaced := bytes.TrimLeftFunc(src[e.Start:e.End], unicode.IsSpace); len(replaced) > 0 {
		return e.End - len(replaced)
	}
	return max(e.Start-1, 0)
}

// counted reports whether path[i] is a statement in a statement list or the if of an else if. The clauses of a
// switch or select are not: a change to a case expression runs with the switch, not with the clause's body.
func counted(path []ast.Node, i int) bool {
	stmt, ok := path[i].(ast.Stmt)
	if !ok {
		return false
	}
	switch parent := path[i+1].(type) {
	case *ast.BlockStmt:
		switch stmt.(type) {
		case *ast.CaseClause, *ast.CommClause:
			return false
		}
		return true
	case *ast.CaseClause:
		return true
	case *ast.CommClause:
		return parent.Comm != stmt
	case *ast.IfStmt:
		_, elseIf := stmt.(*ast.IfStmt)
		return elseIf
	}
	return false
}

func isFunction(node ast.Node) bool {
	switch node.(type) {
	case *ast.FuncDecl, *ast.FuncLit:
		return true
	}
	return false
}

func jumps(fn ast.Node) bool {
	found := false
	ast.Inspect(fn, func(n ast.Node) bool {
		branch, ok := n.(*ast.BranchStmt)
		found = found || ok && branch.Tok == token.GOTO
		return !found
	})
	return found
}
