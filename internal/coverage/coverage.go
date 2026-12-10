// Package coverage reads Go cover profiles and reports which source lines were never executed.
package coverage

import (
	"bufio"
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

// Profile records, per module-relative file and line, whether any coverage block spanning the line executed.
type Profile struct {
	files map[string]map[int]bool
}

type block struct {
	file                                 string
	startLine, startCol, endLine, endCol int
	count                                int
}

// Parse reads a cover profile as written by go test -coverprofile in any mode. Blocks of files outside modulePath
// are dropped. It returns an error for a missing or unknown mode header and for any malformed block line.
func Parse(r io.Reader, modulePath string) (*Profile, error) {
	scanner := bufio.NewScanner(r)
	if err := readHeader(scanner); err != nil {
		return nil, err
	}
	profile := &Profile{files: map[string]map[int]bool{}}
	prefix := modulePath + "/"
	for scanner.Scan() {
		b, err := parseBlock(scanner.Text())
		if err != nil {
			return nil, err
		}
		rel, ok := strings.CutPrefix(b.file, prefix)
		if !ok {
			continue
		}
		profile.add(rel, b)
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("read cover profile: %w", err)
	}
	return profile, nil
}

// Unexecuted reports whether line of the module-relative, slash-separated file lies inside at least one coverage
// block and no block spanning it executed. Lines outside every block report false.
func (p *Profile) Unexecuted(file string, line int) bool {
	executed, inside := p.files[file][line]
	return inside && !executed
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

func parseBlock(text string) (block, error) {
	m := blockLine.FindStringSubmatch(text)
	if m == nil {
		return block{}, fmt.Errorf("malformed cover profile line %q", text)
	}
	nums := make([]int, 0, len(m)-2)
	for _, field := range m[2:] {
		n, err := strconv.Atoi(field)
		if err != nil {
			return block{}, fmt.Errorf("malformed cover profile line %q: %w", text, err)
		}
		nums = append(nums, n)
	}
	b := block{file: m[1], startLine: nums[0], startCol: nums[1], endLine: nums[2], endCol: nums[3], count: nums[5]}
	if !b.valid() {
		return block{}, fmt.Errorf("malformed cover profile line %q: invalid block range", text)
	}
	return b, nil
}

func (b block) valid() bool {
	if b.startLine < 1 || b.startCol < 1 || b.endLine < 1 || b.endCol < 1 {
		return false
	}
	return b.startLine < b.endLine || (b.startLine == b.endLine && b.startCol <= b.endCol)
}

// lastLine is the last line holding part of the block. The end column is exclusive, and the cover tool ends a
// multi-line body at column 1 of the closing-brace line, so that line is not part of the block.
func (b block) lastLine() int {
	if b.endCol == 1 {
		return b.endLine - 1
	}
	return b.endLine
}

func (p *Profile) add(file string, b block) {
	lines := p.files[file]
	if lines == nil {
		lines = map[int]bool{}
		p.files[file] = lines
	}
	for line := b.startLine; line <= b.lastLine(); line++ {
		lines[line] = lines[line] || b.count > 0
	}
}
