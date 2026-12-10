// Command go-mutants runs mutation testing on the Go module in the current directory.
package main

import (
	"os"

	"github.com/marshallku/go-mutants/internal/app"
)

func main() {
	os.Exit(app.Run(os.Args[1:], os.Stdout, os.Stderr))
}
