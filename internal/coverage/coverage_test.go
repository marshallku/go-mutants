package coverage_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/marshallku/go-mutants/internal/coverage"
	"github.com/marshallku/go-mutants/internal/testmod"
)

const literalProfile = `mode: count
example.com/mod/a.go:3.2,5.10 2 4
example.com/mod/a.go:7.3,9.1 1 0
example.com/mod/a.go:11.2,13.4 1 0
example.com/mod/a.go:21.3,21.9 1 1
example.com/mod/a.go:20.2,22.5 2 0
example.com/mod/a.go:30.2,30.12 1 3
example.com/mod/a.go:30.2,30.12 1 0
example.com/mod/a.go:31.2,31.12 1 0
example.com/mod/a.go:31.2,31.12 1 0
example.com/mod/sub/s.go:2.2,2.8 1 0
example.com/mod2/b.go:3.2,3.10 1 0
other.org/x/a.go:40.2,40.9 1 0
`

func TestUnexecuted(t *testing.T) {
	tests := []struct {
		name    string
		profile string
		file    string
		line    int
		want    bool
	}{
		{"executed block", literalProfile, "a.go", 4, false},
		{"line before any block", literalProfile, "a.go", 1, false},
		{"line between blocks", literalProfile, "a.go", 6, false},
		{"first line of unexecuted block", literalProfile, "a.go", 7, true},
		{"inner line of unexecuted block", literalProfile, "a.go", 8, true},
		{"block ending at column 1 excludes that line", literalProfile, "a.go", 9, false},
		{"block ending past column 1 includes that line", literalProfile, "a.go", 13, true},
		{"line after block", literalProfile, "a.go", 14, false},
		{"overlap outer only", literalProfile, "a.go", 20, true},
		{"overlap with executed inner block", literalProfile, "a.go", 21, false},
		{"duplicate blocks add counts", literalProfile, "a.go", 30, false},
		{"duplicate unexecuted blocks", literalProfile, "a.go", 31, true},
		{"subpackage file", literalProfile, "sub/s.go", 2, true},
		{"unknown file", literalProfile, "c.go", 3, false},
		{"module path sharing a prefix", literalProfile, "2/b.go", 3, false},
		{"same file name in another module", literalProfile, "a.go", 40, false},
		{"header-only profile", "mode: set\n", "a.go", 4, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			profile, err := coverage.Parse(strings.NewReader(tt.profile), "example.com/mod")
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			if got := profile.Unexecuted(tt.file, tt.line); got != tt.want {
				t.Errorf("Unexecuted(%q, %d) = %v, want %v", tt.file, tt.line, got, tt.want)
			}
		})
	}
}

func TestParseRejectsMalformed(t *testing.T) {
	tests := []struct {
		name    string
		profile string
	}{
		{"empty input", ""},
		{"missing mode line", "example.com/mod/a.go:3.2,5.10 2 4\n"},
		{"empty mode", "mode: \n"},
		{"unknown mode", "mode: sometimes\n"},
		{"missing count", "mode: set\nexample.com/mod/a.go:3.2,5.10 2\n"},
		{"non-numeric column", "mode: set\nexample.com/mod/a.go:3.x,5.10 2 4\n"},
		{"missing file name", "mode: set\n:3.2,5.10 2 4\n"},
		{"zero line", "mode: set\nexample.com/mod/a.go:0.2,5.10 2 4\n"},
		{"zero column", "mode: set\nexample.com/mod/a.go:3.2,5.0 2 4\n"},
		{"end line before start", "mode: set\nexample.com/mod/a.go:5.2,3.10 2 4\n"},
		{"end column before start on one line", "mode: set\nexample.com/mod/a.go:5.9,5.3 2 4\n"},
		{"count overflows", "mode: count\nexample.com/mod/a.go:3.2,5.10 2 99999999999999999999\n"},
		{"blank line in body", "mode: set\n\nexample.com/mod/a.go:3.2,5.10 2 4\n"},
		{"second mode line", "mode: set\nexample.com/mod/a.go:3.2,5.10 2 4\nmode: set\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := coverage.Parse(strings.NewReader(tt.profile), "example.com/mod"); err == nil {
				t.Errorf("Parse(%q) returned no error", tt.profile)
			}
		})
	}
}

const halfTestedSource = `package p

var x = f()

func f() int { return 1 }

func Sign(n int) int {
	if n > 0 {
		return 1
	}
	return -1
}

func Never() int {
	return 2
}
`

const halfTestedTest = `package p

import "testing"

func TestSign(t *testing.T) {
	if Sign(-1) != -1 {
		t.Fatal("Sign(-1)")
	}
}
`

func TestUnexecutedMatchesGoTestProfile(t *testing.T) {
	root := testmod.Write(t, map[string]string{"p/p.go": halfTestedSource, "p/p_test.go": halfTestedTest})
	profilePath := filepath.Join(t.TempDir(), "cover.out")
	cmd := exec.Command("go", "test", "-coverprofile="+profilePath, "-count=1", "./p")
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go test: %v\n%s", err, out)
	}
	file, err := os.Open(profilePath)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	profile, err := coverage.Parse(file, testmod.ModulePath)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}

	tests := []struct {
		name string
		line int
		want bool
	}{
		{"package-level initialiser", 3, false},
		{"one-line function called by initialiser", 5, false},
		{"function signature", 7, false},
		{"executed condition", 8, false},
		{"uncovered branch", 9, true},
		{"closing brace of uncovered branch", 10, false},
		{"covered branch", 11, false},
		{"never-called function body", 15, true},
	}
	for _, tt := range tests {
		if got := profile.Unexecuted("p/p.go", tt.line); got != tt.want {
			t.Errorf("%s: Unexecuted(p/p.go, %d) = %v, want %v", tt.name, tt.line, got, tt.want)
		}
	}
}
