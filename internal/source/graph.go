package source

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"slices"
)

const (
	graphFields  = "-json=ImportPath,Imports,TestImports,XTestImports"
	everyPackage = "./..."
)

// Graph holds the imports between the packages of one module.
type Graph struct {
	// importers maps a package to the packages whose non-test files import it.
	importers map[string][]string
	// linked maps a package to everything its files and its test files import.
	linked map[string][]string
}

type graphNode struct {
	ImportPath   string
	Imports      []string
	TestImports  []string
	XTestImports []string
}

// Graph lists every package of the module whose root is g.Dir with its imports. Nothing is compiled, and a
// package that go list cannot fully read is kept with the imports it has.
func (g Go) Graph() (*Graph, error) {
	cmd := exec.Command("go", "list", "-e", graphFields, everyPackage)
	cmd.Dir = g.Dir
	cmd.Env = g.env()
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("go list %s: %w: %s", everyPackage, err, bytes.TrimSpace(stderr.Bytes()))
	}
	graph := &Graph{importers: map[string][]string{}, linked: map[string][]string{}}
	dec := json.NewDecoder(bytes.NewReader(out))
	for {
		var node graphNode
		err := dec.Decode(&node)
		if errors.Is(err, io.EOF) {
			return graph, nil
		}
		if err != nil {
			return nil, fmt.Errorf("go list %s: %w", everyPackage, err)
		}
		for _, dep := range node.Imports {
			graph.importers[dep] = append(graph.importers[dep], node.ImportPath)
		}
		graph.linked[node.ImportPath] = slices.Concat(node.Imports, node.TestImports, node.XTestImports)
	}
}

// Dependents returns, sorted, the packages of the module other than pkg whose test binary holds pkg: the ones
// whose files or test files import pkg itself or a package that imports it, directly or not.
func (g *Graph) Dependents(pkg string) []string {
	reaching := map[string]bool{pkg: true}
	for queue := []string{pkg}; len(queue) > 0; queue = queue[1:] {
		for _, importer := range g.importers[queue[0]] {
			if !reaching[importer] {
				reaching[importer] = true
				queue = append(queue, importer)
			}
		}
	}
	var dependents []string
	for candidate, imports := range g.linked {
		reaches := func(dep string) bool { return reaching[dep] }
		if candidate != pkg && slices.ContainsFunc(imports, reaches) {
			dependents = append(dependents, candidate)
		}
	}
	slices.Sort(dependents)
	return dependents
}
