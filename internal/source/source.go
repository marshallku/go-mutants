// Package source loads the packages of one Go module with syntax and types and picks the files that may be mutated.
package source

import (
	"bytes"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"golang.org/x/tools/go/packages"
)

type Module struct {
	// Root is the absolute directory that holds go.mod.
	Root string
	// Path is the module path, which starts every import path in Packages; "" when Packages is empty.
	Path     string
	Packages []*Package
}

// Package is the non-test variant of a package.
type Package struct {
	ImportPath string
	Fset       *token.FileSet
	Types      *types.Package
	Info       *types.Info
	// Syntax holds every compiled file, including the ones that are not mutation targets.
	Syntax []*ast.File
	// Imports holds the direct dependencies by the import path written in the source.
	Imports map[string]*types.Package
	// Files holds the mutation targets: hand-written, non-test files, in go list's file name order.
	Files []*File
}

type File struct {
	Abs string
	// Rel is the slash-separated path relative to the module root.
	Rel    string
	Src    []byte
	Syntax *ast.File
	Pkg    *Package
}

const loadMode = packages.NeedName | packages.NeedFiles | packages.NeedCompiledGoFiles | packages.NeedImports |
	packages.NeedTypes | packages.NeedTypesSizes | packages.NeedSyntax | packages.NeedTypesInfo | packages.NeedModule

// Load loads the packages matching patterns from the module that contains dir. A missing go.mod, a failing
// `go list`, and a package that does not parse or type-check are errors.
func Load(dir string, patterns []string) (*Module, error) {
	root, err := ModuleRoot(dir)
	if err != nil {
		return nil, err
	}
	sources := &sourceCache{bytes: map[string][]byte{}}
	loaded, err := packages.Load(&packages.Config{
		Mode:      loadMode,
		Dir:       dir,
		Fset:      token.NewFileSet(),
		ParseFile: sources.parse,
	}, patterns...)
	if err != nil {
		return nil, fmt.Errorf("load packages: %w", err)
	}
	module := &Module{Root: root}
	for _, p := range loaded {
		pkg, err := newPackage(root, p, sources)
		if err != nil {
			return nil, err
		}
		module.Packages = append(module.Packages, pkg)
		if p.Module != nil {
			module.Path = p.Module.Path
		}
	}
	return module, nil
}

// ModuleRoot returns the absolute directory holding the go.mod of the module that contains dir.
func ModuleRoot(dir string) (string, error) {
	cmd := exec.Command("go", "env", "GOMOD")
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("go env GOMOD: %w: %s", err, bytes.TrimSpace(stderr.Bytes()))
	}
	gomod := strings.TrimSpace(string(out))
	if gomod == "" || gomod == os.DevNull {
		return "", fmt.Errorf("%s is not inside a Go module (no go.mod found)", dir)
	}
	return filepath.Dir(gomod), nil
}

// sourceCache keeps the exact bytes each syntax tree was parsed from, so byte offsets always match the tree.
type sourceCache struct {
	mu    sync.Mutex
	bytes map[string][]byte
}

func (c *sourceCache) parse(fset *token.FileSet, filename string, src []byte) (*ast.File, error) {
	c.mu.Lock()
	c.bytes[filename] = src
	c.mu.Unlock()
	return parser.ParseFile(fset, filename, src, parser.AllErrors|parser.ParseComments|parser.SkipObjectResolution)
}

func (c *sourceCache) get(filename string) []byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.bytes[filename]
}

func newPackage(root string, p *packages.Package, sources *sourceCache) (*Package, error) {
	if len(p.Errors) > 0 {
		errs := make([]error, len(p.Errors))
		for i, e := range p.Errors {
			errs[i] = e
		}
		return nil, fmt.Errorf("package %s: %w", p.PkgPath, errors.Join(errs...))
	}
	pkg := &Package{
		ImportPath: p.PkgPath,
		Fset:       p.Fset,
		Types:      p.Types,
		Info:       p.TypesInfo,
		Syntax:     p.Syntax,
		Imports:    map[string]*types.Package{},
	}
	for path, dep := range p.Imports {
		pkg.Imports[path] = dep.Types
	}
	// A file that imports "C" is compiled from a generated copy in the build cache, so its syntax tree does not
	// describe the file in the package directory. Only the files listed in GoFiles do.
	for _, syntax := range p.Syntax {
		abs := p.Fset.File(syntax.FileStart).Name()
		if !slices.Contains(p.GoFiles, abs) || ast.IsGenerated(syntax) {
			continue
		}
		rel, err := filepath.Rel(root, abs)
		if err != nil || !filepath.IsLocal(rel) {
			return nil, fmt.Errorf("package %s: %s is outside the module at %s", p.PkgPath, abs, root)
		}
		pkg.Files = append(pkg.Files, &File{
			Abs:    abs,
			Rel:    filepath.ToSlash(rel),
			Src:    sources.get(abs),
			Syntax: syntax,
			Pkg:    pkg,
		})
	}
	return pkg, nil
}
