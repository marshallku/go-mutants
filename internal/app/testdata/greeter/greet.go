// Package greet welcomes new members.
package greet

import (
	"fmt"
	"strings"
)

func IsBlank(name string) bool {
	if strings.TrimSpace(name) == "" {
		return true
	}
	return false
}

func Greeting(name string) string {
	if IsBlank(name) {
		return "Hello, stranger!"
	}
	return "Hello, " + name + "!"
}

// Welcome prints a greeting per non-blank name and returns how many it printed.
func Welcome(names []string) int {
	welcomed := 0
	for _, name := range names {
		if IsBlank(name) {
			continue
		}
		fmt.Println(Greeting(name))
		welcomed++
	}
	return welcomed
}
