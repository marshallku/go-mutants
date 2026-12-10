package coverage_test

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/marshallku/go-mutants/internal/coverage"
	"github.com/marshallku/go-mutants/internal/testmod"
)

const literalProfile = `mode: count
example.com/mod/a.go:3.2,5.10 2 4
example.com/mod/a.go:7.3,9.1 1 0
example.com/mod/a.go:11.2,13.4 1 0
example.com/mod/a.go:21.3,21.9 1 1
example.com/mod/a.go:20.2,22.5 2 0
example.com/mod/a.go:30.2,30.12 1 0
example.com/mod/a.go:30.2,30.12 1 3
example.com/mod/a.go:31.2,31.12 1 0
example.com/mod/a.go:31.2,31.12 1 0
example.com/mod/a.go:40.9,40.9 0 0
example.com/mod/sub/s.go:2.2,2.8 1 0
example.com/mod/one.go:1.1,1.20 1 0
example.com/mod2/b.go:3.2,3.10 1 0
other.org/x/a.go:50.2,50.9 1 0
`

func at(line, col int) coverage.Pos {
	return coverage.Pos{Line: line, Col: col}
}

func TestUnexecuted(t *testing.T) {
	tests := []struct {
		name       string
		profile    string
		file       string
		start, end coverage.Pos
		want       bool
	}{
		{"inside an executed block", literalProfile, "a.go", at(4, 1), at(4, 5), false},
		{"before any block", literalProfile, "a.go", at(1, 1), at(1, 8), false},
		{"between blocks", literalProfile, "a.go", at(6, 1), at(6, 3), false},
		{"a whole unexecuted block", literalProfile, "a.go", at(7, 3), at(9, 1), true},
		{"inside an unexecuted block", literalProfile, "a.go", at(8, 4), at(8, 9), true},
		{"starting one column before the block", literalProfile, "a.go", at(7, 2), at(8, 1), false},
		{"ending one column past the block", literalProfile, "a.go", at(8, 4), at(9, 2), false},
		{"reaching from one unexecuted block into the next", literalProfile, "a.go", at(8, 4), at(12, 2), false},
		{"on the last column of a block", literalProfile, "a.go", at(13, 3), at(13, 4), true},
		{"inside the outer of two overlapping blocks only", literalProfile, "a.go", at(20, 3), at(20, 6), true},
		{"inside an executed block within an unexecuted one", literalProfile, "a.go", at(21, 4), at(21, 6), false},
		{"a block listed twice, executed once", literalProfile, "a.go", at(30, 3), at(30, 5), false},
		{"a block listed twice, never executed", literalProfile, "a.go", at(31, 3), at(31, 5), true},
		{"at an empty block", literalProfile, "a.go", at(40, 9), at(40, 10), false},
		{"subpackage file", literalProfile, "sub/s.go", at(2, 3), at(2, 5), true},
		{"block that starts at the first byte of the file", literalProfile, "one.go", at(1, 1), at(1, 2), true},
		{"unknown file", literalProfile, "c.go", at(3, 2), at(3, 4), false},
		{"module path sharing a prefix", literalProfile, "2/b.go", at(3, 3), at(3, 5), false},
		{"same file name in another module", literalProfile, "a.go", at(50, 3), at(50, 5), false},
		{"header-only profile", "mode: atomic\n", "a.go", at(4, 1), at(4, 5), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			profile, err := coverage.Parse(strings.NewReader(tt.profile), "example.com/mod")
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			if got := profile.Unexecuted(tt.file, tt.start, tt.end); got != tt.want {
				t.Errorf("Unexecuted(%q, %v, %v) = %v, want %v", tt.file, tt.start, tt.end, got, tt.want)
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
		{"zero start column", "mode: set\nexample.com/mod/a.go:3.0,5.10 2 4\n"},
		{"zero end column", "mode: set\nexample.com/mod/a.go:3.2,5.0 2 4\n"},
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
	t.Run("read error after a block", func(t *testing.T) {
		read := strings.NewReader("mode: set\nexample.com/mod/a.go:3.2,5.10 2 4\n")
		failing := io.MultiReader(read, iotest.ErrReader(errors.New("disk failure")))
		if _, err := coverage.Parse(failing, "example.com/mod"); err == nil {
			t.Error("Parse returned no error")
		}
	})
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

func Size(n int) string {
	switch {
	case n > 10: return "big"
	}
	return "small"
}
`

const halfTestedTest = `package p

import "testing"

func TestSign(t *testing.T) {
	if Sign(-1) != -1 {
		t.Fatal("Sign(-1)")
	}
	if Size(10) != "small" {
		t.Fatal("Size(10)")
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
		name       string
		start, end coverage.Pos
		want       bool
	}{
		{"call in a package-level initialiser", at(3, 9), at(3, 12), false},
		{"result of a one-line function the initialiser calls", at(5, 23), at(5, 24), false},
		{"operator of an executed condition", at(8, 7), at(8, 8), false},
		{"result in a branch never taken", at(9, 10), at(9, 11), true},
		{"the whole if statement around that branch", at(8, 2), at(10, 3), false},
		{"result after the branch", at(11, 9), at(11, 10), false},
		{"result of a function never called", at(15, 9), at(15, 10), true},
		{"case expression evaluated although its body never ran", at(20, 9), at(20, 10), false},
		{"result in that case body", at(20, 22), at(20, 27), true},
	}
	for _, tt := range tests {
		if got := profile.Unexecuted("p/p.go", tt.start, tt.end); got != tt.want {
			t.Errorf("%s: Unexecuted(p/p.go, %v, %v) = %v, want %v", tt.name, tt.start, tt.end, got, tt.want)
		}
	}
}
