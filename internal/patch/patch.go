// Package patch reads externally written mutants: JSON lines of {"file", "diff", "why"}, each a unified diff of
// one module file. Lines that pass validation become mutants; the others are rejected with a reason.
package patch

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"path"
	"path/filepath"
	"strings"

	"github.com/marshallku/go-mutants/internal/mutant"
	"github.com/marshallku/go-mutants/internal/source"
)

const (
	testSuffix = "_test.go"
	// hashLen is how many hex digits of the diff's SHA-256 end a patch mutant ID.
	hashLen      = 8
	maxLineBytes = 16 << 20
)

// Rejection is a patch line that did not become a mutant.
type Rejection struct {
	// Line is the 1-based line number in the patch file.
	Line int
	// File is the cleaned module-relative path the line names, or "" when the line has none.
	File   string
	Reason string
}

// Rules decide which patches are accepted.
type Rules struct {
	Module *source.Module
	// Excluded reports a module-relative file that may not be mutated; nil excludes nothing.
	Excluded func(file string) bool
	// Targets reports whether a line of a module-relative file may change; nil allows every line.
	Targets func(file string, line int) bool
}

type entry struct {
	File string `json:"file"`
	Diff string `json:"diff"`
	Why  string `json:"why"`
}

// Load reads one patch per non-blank line of r. A patch is rejected when it is not a JSON object of exactly
// file, diff and why, misses one of them, names a file outside the module (after resolving symlinks), a test
// file, an excluded file, generated code or any other file that is not a mutation target of the loaded
// packages, carries a diff that is malformed, names another file or several files in its headers, does not
// apply exactly at its stated lines, changes nothing or changes a line the rules do not allow, or repeats an
// earlier patch. Only a failure to read r or to resolve the module root is an error.
func Load(r io.Reader, rules Rules) ([]mutant.Mutant, []Rejection, error) {
	realRoot, err := filepath.EvalSymlinks(rules.Module.Root)
	if err != nil {
		return nil, nil, fmt.Errorf("patch: %w", err)
	}
	l := loader{rules: rules, realRoot: realRoot, targets: map[string]*source.File{}}
	for _, pkg := range rules.Module.Packages {
		for _, file := range pkg.Files {
			l.targets[file.Rel] = file
		}
	}
	var mutants []mutant.Mutant
	var rejections []Rejection
	seen := map[string]int{}
	scanner := bufio.NewScanner(r)
	scanner.Buffer(nil, maxLineBytes)
	for n := 1; scanner.Scan(); n++ {
		text := bytes.TrimSpace(scanner.Bytes())
		if len(text) == 0 {
			continue
		}
		m, file, err := l.accept(text)
		if err == nil {
			if first, dup := seen[m.ID]; dup {
				err = fmt.Errorf("repeats the patch on line %d", first)
			}
		}
		if err != nil {
			rejections = append(rejections, Rejection{Line: n, File: file, Reason: err.Error()})
			continue
		}
		seen[m.ID] = n
		mutants = append(mutants, m)
	}
	if err := scanner.Err(); err != nil {
		return nil, nil, fmt.Errorf("patch: %w", err)
	}
	return mutants, rejections, nil
}

type loader struct {
	rules    Rules
	realRoot string
	targets  map[string]*source.File
}

func (l *loader) accept(text []byte) (mutant.Mutant, string, error) {
	var e entry
	dec := json.NewDecoder(bytes.NewReader(text))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&e); err != nil {
		return mutant.Mutant{}, "", fmt.Errorf("not a JSON object of file, diff and why: %w", err)
	}
	if dec.More() {
		return mutant.Mutant{}, "", errors.New("not a JSON object of file, diff and why: text follows the object")
	}
	switch {
	case strings.TrimSpace(e.Why) == "":
		return mutant.Mutant{}, "", errors.New("why is missing")
	case e.File == "":
		return mutant.Mutant{}, "", errors.New("file is missing")
	case e.Diff == "":
		return mutant.Mutant{}, "", errors.New("diff is missing")
	}
	rel := path.Clean(e.File)
	file, err := l.target(rel)
	if err != nil {
		return mutant.Mutant{}, rel, err
	}
	m, err := newMutant(file, e, l.rules.Targets)
	return m, rel, err
}

func (l *loader) target(rel string) (*source.File, error) {
	native := filepath.FromSlash(rel)
	if !filepath.IsLocal(native) {
		return nil, fmt.Errorf("file %s is outside the module", rel)
	}
	resolved, err := filepath.EvalSymlinks(filepath.Join(l.rules.Module.Root, native))
	if err != nil {
		return nil, fmt.Errorf("file %s cannot be resolved: %w", rel, err)
	}
	if inside, err := filepath.Rel(l.realRoot, resolved); err != nil || !filepath.IsLocal(inside) {
		return nil, fmt.Errorf("file %s is outside the module: it resolves to %s", rel, resolved)
	}
	switch {
	case strings.HasSuffix(rel, testSuffix):
		return nil, fmt.Errorf("file %s is a test file", rel)
	case l.rules.Excluded != nil && l.rules.Excluded(rel):
		return nil, fmt.Errorf("file %s is excluded by the configuration", rel)
	}
	if file, ok := l.targets[rel]; ok {
		return file, nil
	}
	if isGenerated(resolved) {
		return nil, fmt.Errorf("file %s is generated code", rel)
	}
	return nil, fmt.Errorf("file %s is not a mutation target of the loaded packages", rel)
}

func isGenerated(filename string) bool {
	syntax, err := parser.ParseFile(token.NewFileSet(), filename, nil, parser.PackageClauseOnly|parser.ParseComments)
	return err == nil && ast.IsGenerated(syntax)
}

func newMutant(file *source.File, e entry, targets func(string, int) bool) (mutant.Mutant, error) {
	hunks, err := parseDiff(e.Diff, file.Rel)
	if err != nil {
		return mutant.Mutant{}, err
	}
	src := newLines(file.Src)
	changes, err := src.apply(hunks)
	if err != nil {
		return mutant.Mutant{}, fmt.Errorf("diff does not apply: %w", err)
	}
	if targets != nil {
		if err := checkTargets(changes, func(line int) bool { return targets(file.Rel, line) }); err != nil {
			return mutant.Mutant{}, err
		}
	}
	edits := src.edits(changes)
	if mutated, err := mutant.Apply(file.Src, edits); err != nil || bytes.Equal(mutated, file.Src) {
		return mutant.Mutant{}, errors.New("diff changes nothing")
	}
	sum := sha256.Sum256([]byte(e.Diff))
	fn := funcAt(file, edits[0].Start)
	return mutant.Mutant{
		ID:    fmt.Sprintf("%s:%s:%s:%s", file.Rel, fn, mutant.KindPatch, hex.EncodeToString(sum[:])[:hashLen]),
		Kind:  mutant.KindPatch,
		File:  file.Rel,
		Abs:   file.Abs,
		Pkg:   file.Pkg.ImportPath,
		Func:  fn,
		Line:  changes[0].first + 1,
		Edits: edits,
		Why:   e.Why,
	}, nil
}

// checkTargets requires every original line a change removes to be a target line, and for a change that only
// inserts, the original line right before or right after the insertion point.
func checkTargets(changes []change, isTarget func(line int) bool) error {
	for _, c := range changes {
		if c.removed == 0 {
			before, after := c.first, c.first+1
			if !isTarget(before) && !isTarget(after) {
				return fmt.Errorf("diff inserts between lines %d and %d, neither of which is a target line", before, after)
			}
			continue
		}
		for line := c.first + 1; line <= c.first+c.removed; line++ {
			if !isTarget(line) {
				return fmt.Errorf("diff changes line %d, which is not a target line", line)
			}
		}
	}
	return nil
}

func funcAt(file *source.File, offset int) string {
	pos := file.Pkg.Fset.File(file.Syntax.FileStart).Pos(offset)
	for _, decl := range file.Syntax.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok && fn.Pos() <= pos && pos < fn.End() {
			return source.FuncName(fn)
		}
	}
	return source.OutsideFunc
}
