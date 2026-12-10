// Package viable drops mutants that cannot compile before any test run is spent on them, after repairing the
// two failures a deletion commonly causes: an import or a local variable that is no longer used.
package viable

import (
	"bytes"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"slices"

	"golang.org/x/tools/go/ast/astutil"

	"github.com/marshallku/go-mutants/internal/mutant"
	"github.com/marshallku/go-mutants/internal/source"
)

const blankName = "_"

// Filter type-checks the mutants of one package in process.
type Filter struct {
	pkg      *source.Package
	disabled bool
}

// New prepares a filter for pkg. When the unmutated package does not type-check this way, the filter is disabled.
func New(pkg *source.Package) *Filter {
	f := &Filter{pkg: pkg}
	f.disabled = len(f.typeErrors(pkg.Syntax)) > 0
	return f
}

// Disabled reports whether Check passes every mutant through unchecked.
func (f *Filter) Disabled() bool {
	return f.disabled
}

// Check reports whether m still type-checks. The returned mutant carries any repair as extra edits in original
// file coordinates. An error means m itself is malformed: its file is not a target of the package or its
// edits do not apply.
func (f *Filter) Check(m mutant.Mutant) (mutant.Mutant, bool, error) {
	if f.disabled {
		return m, true, nil
	}
	i := slices.IndexFunc(f.pkg.Files, func(file *source.File) bool { return file.Abs == m.Abs })
	if i < 0 {
		return m, false, fmt.Errorf("mutant %s: %s is not a mutation target of package %s", m.ID, m.Abs, f.pkg.ImportPath)
	}
	file := f.pkg.Files[i]
	edits, err := mutant.Sorted(m.Edits, len(file.Src))
	if err != nil {
		return m, false, fmt.Errorf("mutant %s: %w", m.ID, err)
	}

	repairs, ok := f.attempt(file, edits)
	if !ok {
		return m, false, nil
	}
	if len(repairs) == 0 {
		return m, true, nil
	}
	repaired, err := mutant.Sorted(append(edits, repairs...), len(file.Src))
	if err != nil {
		return m, false, fmt.Errorf("mutant %s: merge repairs: %w", m.ID, err)
	}
	// A repair is a guess from the position of an error, so only this second check decides.
	if leftover, ok := f.attempt(file, repaired); !ok || len(leftover) > 0 {
		return m, false, nil
	}
	m.Edits = repaired
	return m, true, nil
}

// attempt type-checks file with edits applied. It returns ok with no repairs when the package type-checks, ok
// with the repairs to try when every error points at something repairable, and not ok otherwise.
func (f *Filter) attempt(file *source.File, edits []mutant.Edit) ([]mutant.Edit, bool) {
	src, err := mutant.Apply(file.Src, edits)
	if err != nil {
		return nil, false
	}
	fset := f.pkg.Fset
	parsed, err := parser.ParseFile(fset, file.Abs, src, parser.SkipObjectResolution)
	tok := fset.File(parsed.FileStart)
	// The shared file set would otherwise keep one more file per checked mutant.
	defer fset.RemoveFile(tok)
	if err != nil {
		return nil, false
	}
	files := slices.Clone(f.pkg.Syntax)
	files[slices.Index(files, file.Syntax)] = parsed

	mutated := &mutatedFile{src: src, syntax: parsed, tok: tok, edits: edits}
	var repairs []mutant.Edit
	for _, typeErr := range f.typeErrors(files) {
		repair, ok := mutated.repair(typeErr)
		if !ok {
			return nil, false
		}
		repairs = append(repairs, repair)
	}
	return repairs, true
}

func (f *Filter) typeErrors(files []*ast.File) []types.Error {
	var found []types.Error
	config := types.Config{
		Importer: dependencies(f.pkg.Imports),
		Error: func(err error) {
			var typeErr types.Error
			if errors.As(err, &typeErr) {
				found = append(found, typeErr)
			}
		},
	}
	// Check returns the first of the errors already handed to config.Error.
	_, _ = config.Check(f.pkg.ImportPath, f.pkg.Fset, files, nil)
	return found
}

type dependencies map[string]*types.Package

func (d dependencies) Import(path string) (*types.Package, error) {
	if pkg, ok := d[path]; ok {
		return pkg, nil
	}
	return nil, fmt.Errorf("package %s is not among the loaded dependencies", path)
}

type mutatedFile struct {
	src    []byte
	syntax *ast.File
	tok    *token.File
	// edits produced src from the original file; they are sorted.
	edits []mutant.Edit
}

// repair returns the edit, in original file coordinates, that removes typeErr if it reports an unused import or
// an unused local variable. It goes by where the error points, not by its wording: an error inside an import
// spec blanks the import, an error at an identifier adds a blank use, at the start of the body for a variable
// of a range clause or of a for or if init statement, otherwise after the enclosing statement. For any other
// error such an edit changes nothing, and after a declaration in a switch or select header it does not parse.
func (m *mutatedFile) repair(typeErr types.Error) (mutant.Edit, bool) {
	path, _ := astutil.PathEnclosingInterval(m.syntax, typeErr.Pos, typeErr.Pos)
	for i, node := range path {
		switch node := node.(type) {
		case *ast.ImportSpec:
			return m.toOriginal(m.blankImport(node))
		case ast.Stmt:
			id, ok := path[0].(*ast.Ident)
			if !ok {
				return mutant.Edit{}, false
			}
			if body := headerBody(id, node, path[i+1]); body != nil {
				return m.toOriginal(m.useFirst(body, id.Name))
			}
			return m.toOriginal(m.useAfter(node, id.Name))
		}
	}
	return mutant.Edit{}, false
}

// headerBody returns the body that a variable declared in a statement header is in scope of: id as the key or
// value of the range statement stmt, or stmt as the init statement of the for or if statement parent.
func headerBody(id *ast.Ident, stmt ast.Stmt, parent ast.Node) *ast.BlockStmt {
	if loop, ok := stmt.(*ast.RangeStmt); ok && (loop.Key == id || loop.Value == id) {
		return loop.Body
	}
	switch parent := parent.(type) {
	case *ast.ForStmt:
		if parent.Init == stmt {
			return parent.Body
		}
	case *ast.IfStmt:
		if parent.Init == stmt {
			return parent.Body
		}
	}
	return nil
}

// blankImport keeps the import for its side effects under the blank name.
func (m *mutatedFile) blankImport(spec *ast.ImportSpec) mutant.Edit {
	if spec.Name != nil {
		return mutant.Edit{Start: m.tok.Offset(spec.Name.Pos()), End: m.tok.Offset(spec.Name.End()), New: blankName}
	}
	at := m.tok.Offset(spec.Path.Pos())
	return mutant.Edit{Start: at, End: at, New: blankName + " "}
}

func (m *mutatedFile) useAfter(stmt ast.Stmt, name string) mutant.Edit {
	at := m.tok.Offset(stmt.End())
	return mutant.Edit{Start: at, End: at, New: "\n" + m.indentAt(stmt.Pos()) + blankName + " = " + name}
}

// useFirst puts the blank use right after the opening brace of body: on a line of its own when nothing but a
// comment follows the brace on its line, otherwise in front of the statement that does.
func (m *mutatedFile) useFirst(body *ast.BlockStmt, name string) mutant.Edit {
	at := m.tok.Offset(body.Lbrace) + 1
	rest, _, _ := bytes.Cut(m.src[at:], []byte("\n"))
	rest = bytes.TrimSpace(rest)
	if len(rest) > 0 && !bytes.HasPrefix(rest, []byte("//")) {
		return mutant.Edit{Start: at, End: at, New: " " + blankName + " = " + name + ";"}
	}
	return mutant.Edit{Start: at, End: at, New: "\n" + m.indentAt(body.Lbrace) + "\t" + blankName + " = " + name}
}

func (m *mutatedFile) indentAt(pos token.Pos) string {
	offset := m.tok.Offset(pos)
	line := m.src[bytes.LastIndexByte(m.src[:offset], '\n')+1 : offset]
	return string(line[:len(line)-len(bytes.TrimLeft(line, " \t"))])
}

// toOriginal maps an edit of the mutated file back to the original file. It fails when the edit reaches into
// text the mutant wrote, which has no original position.
func (m *mutatedFile) toOriginal(e mutant.Edit) (mutant.Edit, bool) {
	shift := 0
	for _, applied := range m.edits {
		start := applied.Start + shift
		end := start + len(applied.New)
		if e.End <= start {
			break
		}
		if e.Start < end {
			return mutant.Edit{}, false
		}
		shift += len(applied.New) - (applied.End - applied.Start)
	}
	return mutant.Edit{Start: e.Start - shift, End: e.End - shift, New: e.New}, true
}
