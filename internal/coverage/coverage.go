// Package coverage reads Go cover profiles and reports which source ranges were never executed.
package coverage

import (
	"bufio"
	"cmp"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
)

const modePrefix = "mode: "

var (
	validModes = map[string]bool{"set": true, "count": true, "atomic": true}
	blockLine  = regexp.MustCompile(`^(.+):(\d+)\.(\d+),(\d+)\.(\d+) (\d+) (\d+)$`)
)

// Pos is a source position; Line and Col are 1-based and Col counts bytes, as in a cover profile.
type Pos struct {
	Line, Col int
}

func (p Pos) compare(q Pos) int {
	return cmp.Or(cmp.Compare(p.Line, q.Line), cmp.Compare(p.Col, q.Col))
}

// Profile holds the coverage blocks of every file by module-relative path.
type Profile struct {
	files map[string][]block
}

// block is the half-open source range [start, end) that one counter stands for.
type block struct {
	start, end Pos
	executed   bool
}

// Parse reads a cover profile as written by go test -coverprofile in any mode. Blocks of files outside modulePath
// are dropped. It returns an error for a missing or unknown mode header and for any malformed block line.
func Parse(r io.Reader, modulePath string) (*Profile, error) {
	scanner := bufio.NewScanner(r)
	if err := readHeader(scanner); err != nil {
		return nil, err
	}
	profile := &Profile{files: map[string][]block{}}
	prefix := modulePath + "/"
	for scanner.Scan() {
		file, b, err := parseBlock(scanner.Text())
		if err != nil {
			return nil, err
		}
		if rel, ok := strings.CutPrefix(file, prefix); ok {
			profile.files[rel] = append(profile.files[rel], b)
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("read cover profile: %w", err)
	}
	return profile, nil
}

// Unexecuted reports whether the range [start, end) of the module-relative, slash-separated file lies within at
// least one coverage block and no block it lies within executed. A range that no single block holds, such as one
// outside every function or one that reaches past the end of its block, reports false.
func (p *Profile) Unexecuted(file string, start, end Pos) bool {
	inside := false
	for _, b := range p.files[file] {
		if b.start.compare(start) > 0 || end.compare(b.end) > 0 {
			continue
		}
		if b.executed {
			return false
		}
		inside = true
	}
	return inside
}

func readHeader(scanner *bufio.Scanner) error {
	if !scanner.Scan() {
		if err := scanner.Err(); err != nil {
			return fmt.Errorf("read cover profile: %w", err)
		}
		return errors.New("cover profile is empty")
	}
	mode, ok := strings.CutPrefix(scanner.Text(), modePrefix)
	if !ok || !validModes[mode] {
		return fmt.Errorf("bad cover profile mode line %q", scanner.Text())
	}
	return nil
}

func parseBlock(text string) (string, block, error) {
	m := blockLine.FindStringSubmatch(text)
	if m == nil {
		return "", block{}, fmt.Errorf("malformed cover profile line %q", text)
	}
	nums := make([]int, 0, len(m)-2)
	for _, field := range m[2:] {
		n, err := strconv.Atoi(field)
		if err != nil {
			return "", block{}, fmt.Errorf("malformed cover profile line %q: %w", text, err)
		}
		nums = append(nums, n)
	}
	b := block{start: Pos{nums[0], nums[1]}, end: Pos{nums[2], nums[3]}, executed: nums[5] > 0}
	if b.start.Line < 1 || b.start.Col < 1 || b.end.Line < 1 || b.end.Col < 1 || b.start.compare(b.end) > 0 {
		return "", block{}, fmt.Errorf("malformed cover profile line %q: invalid block range", text)
	}
	return m[1], b, nil
}
