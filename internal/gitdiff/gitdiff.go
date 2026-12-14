// Package gitdiff turns git's view of a change into the set of lines that the change added or modified, and
// reads the status of the working tree.
package gitdiff

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
)

// Lines maps a path relative to the git root to the new-file line numbers a diff added or modified.
type Lines map[string]map[int]bool

type Diff struct {
	Lines Lines
	// Prefix is the queried directory relative to the git root: "" at the root, otherwise ending in "/".
	Prefix string
	// Dirty lists the files in Lines whose working tree content differs from the index, in git's path order.
	// Their line numbers describe the index and do not match the file on disk. Only Staged fills it.
	Dirty []string
	// Unstaged lists the files whose working tree content the index does not hold: the tracked files changed
	// since they were staged, in git's path order, then the untracked files below the queried directory that
	// git does not ignore. Only Staged fills it.
	Unstaged []string
}

// Base diffs the working tree of the repository containing dir against ref.
func Base(dir, ref string) (*Diff, error) {
	return load(dir, ref)
}

// Staged diffs the index of the repository containing dir against HEAD.
func Staged(dir string) (*Diff, error) {
	diff, err := load(dir, "--cached")
	if err != nil {
		return nil, err
	}
	changed, err := git(dir, "diff", "--name-only", "-z")
	if err != nil {
		return nil, err
	}
	untracked, err := git(dir, "ls-files", "--others", "--exclude-standard", "--full-name", "-z")
	if err != nil {
		return nil, err
	}
	for _, name := range names(changed) {
		if _, staged := diff.Lines[name]; staged {
			diff.Dirty = append(diff.Dirty, name)
		}
	}
	diff.Unstaged = append(names(changed), names(untracked)...)
	return diff, nil
}

// Indexed returns the staged content of the file at the slash-separated path name below dir.
func Indexed(dir, name string) ([]byte, error) {
	return git(dir, "show", ":./"+name)
}

// Status maps every path below dir that git status lists, relative to the git root and untracked files
// included, to its two-letter status, such as " M" or "??". It fails outside a git work tree.
func Status(dir string) (map[string]string, error) {
	// Without optional locks git leaves the index alone, which may be in use by the user's own git commands.
	out, err := git(dir, "--no-optional-locks", "status", "--porcelain=v1", "-z", "--untracked-files=all",
		"--no-renames", "--", ".")
	if err != nil {
		return nil, err
	}
	status := map[string]string{}
	for _, entry := range names(out) {
		if len(entry) <= statusWidth+1 || entry[statusWidth] != ' ' {
			return nil, fmt.Errorf("git status: malformed entry %q", entry)
		}
		status[entry[statusWidth+1:]] = entry[:statusWidth]
	}
	return status, nil
}

// statusWidth is the length of the XY status that opens every entry of git status --porcelain=v1.
const statusWidth = 2

// names splits the NUL-terminated paths that git prints with -z.
func names(out []byte) []string {
	return strings.FieldsFunc(string(out), func(r rune) bool { return r == 0 })
}

func load(dir, against string) (*Diff, error) {
	prefix, err := git(dir, "rev-parse", "--show-prefix")
	if err != nil {
		return nil, outsideRepository(dir, err)
	}
	if err := requireCommit(dir); err != nil {
		return nil, err
	}
	// The explicit flags pin the output format against user configuration (diff.noprefix,
	// diff.mnemonicPrefix, diff.external, color.ui, core.quotepath).
	out, err := git(dir, "-c", "core.quotepath=off", "diff", "--no-color", "--no-ext-diff", "--no-textconv",
		"-U0", "-M", "--src-prefix=a/", "--dst-prefix=b/", against, "--")
	if err != nil {
		return nil, err
	}
	lines, err := Parse(out)
	if err != nil {
		return nil, err
	}
	return &Diff{Lines: lines, Prefix: strings.TrimSuffix(string(prefix), "\n")}, nil
}

// notARepository is what git, which runs in the C locale, says about a directory that no repository contains.
const notARepository = "not a git repository"

// outsideRepository puts git's failure outside a repository in one line; any other failure stays as it is.
func outsideRepository(dir string, err error) error {
	if !strings.Contains(err.Error(), notARepository) {
		return err
	}
	return fmt.Errorf("%s is not in a git repository, so there is nothing to diff: "+
		"mutate every line with the all subcommand", dir)
}

// requireCommit fails in a repository without any commit. There git rejects every ref, and it diffs the index
// against the empty tree, which would make every staged line a changed line.
func requireCommit(dir string) error {
	_, err := git(dir, "rev-parse", "--verify", "--quiet", "HEAD")
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == unresolvedRef {
		return errors.New("the git repository has no commit yet, so there is nothing to diff against: " +
			"commit first, or mutate every line with the all subcommand")
	}
	return err
}

func git(dir string, args ...string) ([]byte, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, bytes.TrimSpace(stderr.Bytes()))
	}
	return out, nil
}

// unresolvedRef is the exit status of `git rev-parse --verify --quiet` for a ref that names nothing.
const unresolvedRef = 1

const (
	newPathPrefix   = "+++ "
	hunkPrefix      = "@@ "
	noNewlinePrefix = `\`
	deletedPath     = "/dev/null"
	dstPrefix       = "b/"
)

var hunkHeader = regexp.MustCompile(`^@@ -\d+(?:,(\d+))? \+(\d+)(?:,(\d+))? @@`)

// Parse reads `git diff -U0` output whose new paths carry the "b/" prefix. Hunks that only delete, deleted
// files, pure renames and binary files contribute nothing; a renamed file is reported under its new path.
func Parse(diff []byte) (Lines, error) {
	lines := Lines{}
	file := ""
	// Hunk bodies are skipped by count: a changed line may itself start with "+++ " or "@@ ".
	body := 0
	for line := range strings.SplitSeq(string(diff), "\n") {
		switch {
		case body > 0:
			if !strings.HasPrefix(line, noNewlinePrefix) {
				body--
			}
		case strings.HasPrefix(line, newPathPrefix):
			path, err := newPath(strings.TrimPrefix(line, newPathPrefix))
			if err != nil {
				return nil, err
			}
			file = path
		case strings.HasPrefix(line, hunkPrefix):
			h, err := parseHunk(line)
			if err != nil {
				return nil, err
			}
			body = h.removed + h.added
			lines.add(file, h)
		}
	}
	return lines, nil
}

func (l Lines) add(file string, h hunk) {
	if h.added == 0 {
		return
	}
	if l[file] == nil {
		l[file] = map[int]bool{}
	}
	for n := h.start; n < h.start+h.added; n++ {
		l[file][n] = true
	}
}

// newPath decodes the path of a "+++ " line: "" for a deleted file, whose hunks add no lines, otherwise the
// path below the git root.
func newPath(field string) (string, error) {
	// git appends a tab to an unquoted path that contains a space.
	path := strings.TrimSuffix(field, "\t")
	if strings.HasPrefix(path, `"`) {
		unquoted, err := strconv.Unquote(path)
		if err != nil {
			return "", fmt.Errorf("git diff: quoted path %s: %w", path, err)
		}
		path = unquoted
	}
	if path == deletedPath {
		return "", nil
	}
	rel, ok := strings.CutPrefix(path, dstPrefix)
	if !ok {
		return "", fmt.Errorf("git diff: new path %q lacks the %q prefix", path, dstPrefix)
	}
	return rel, nil
}

type hunk struct {
	removed, start, added int
}

func parseHunk(line string) (hunk, error) {
	m := hunkHeader.FindStringSubmatch(line)
	if m == nil {
		return hunk{}, fmt.Errorf("git diff: malformed hunk header %q", line)
	}
	removed, err := count(m[1])
	if err != nil {
		return hunk{}, err
	}
	start, err := strconv.Atoi(m[2])
	if err != nil {
		return hunk{}, fmt.Errorf("git diff: hunk header %q: %w", line, err)
	}
	added, err := count(m[3])
	if err != nil {
		return hunk{}, err
	}
	return hunk{removed: removed, start: start, added: added}, nil
}

// count reads the optional line count of a hunk range, which git omits when it is 1.
func count(field string) (int, error) {
	if field == "" {
		return 1, nil
	}
	n, err := strconv.Atoi(field)
	if err != nil {
		return 0, fmt.Errorf("git diff: line count %q: %w", field, err)
	}
	return n, nil
}
