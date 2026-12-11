package gitdiff_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/marshallku/go-mutants/internal/gitdiff"
)

func TestParse(t *testing.T) {
	tests := []struct {
		name    string
		diff    string
		want    gitdiff.Lines
		wantErr bool
	}{
		{
			name: "empty diff",
			diff: "",
			want: gitdiff.Lines{},
		},
		{
			name: "modified, added and deletion-only hunks",
			diff: `diff --git a/pkg/a.go b/pkg/a.go
index 1111111..2222222 100644
--- a/pkg/a.go
+++ b/pkg/a.go
@@ -3 +3,2 @@ package a
-old
+new
+more
@@ -10,2 +11 @@ func f() {
-x
-y
+z
@@ -20,3 +19,0 @@ func g() {
-p
-q
-r
`,
			want: gitdiff.Lines{"pkg/a.go": {3: true, 4: true, 11: true}},
		},
		{
			name: "file with only deleted lines is absent",
			diff: `diff --git a/a.go b/a.go
index 1111111..2222222 100644
--- a/a.go
+++ b/a.go
@@ -4,2 +3,0 @@
-x
-y
`,
			want: gitdiff.Lines{},
		},
		{
			name: "new file",
			diff: `diff --git a/new.go b/new.go
new file mode 100644
index 0000000..3333333
--- /dev/null
+++ b/new.go
@@ -0,0 +1,3 @@
+package a
+
+func f() {}
`,
			want: gitdiff.Lines{"new.go": {1: true, 2: true, 3: true}},
		},
		{
			name: "deleted file, then a modified one",
			diff: `diff --git a/gone.go b/gone.go
deleted file mode 100644
index 3333333..0000000
--- a/gone.go
+++ /dev/null
@@ -1,2 +0,0 @@
-package a
-var x int
diff --git a/kept.go b/kept.go
index 1111111..2222222 100644
--- a/kept.go
+++ b/kept.go
@@ -7,0 +8 @@
+added
`,
			want: gitdiff.Lines{"kept.go": {8: true}},
		},
		{
			name: "rename with a change is reported under the new path, pure rename is not reported",
			diff: `diff --git a/old.go b/dir/new.go
similarity index 80%
rename from old.go
rename to dir/new.go
index 1111111..2222222 100644
--- a/old.go
+++ b/dir/new.go
@@ -2 +2 @@
-a
+b
diff --git a/moved.go b/dir/moved.go
similarity index 100%
rename from moved.go
rename to dir/moved.go
`,
			want: gitdiff.Lines{"dir/new.go": {2: true}},
		},
		{
			name: "path with a space ends in a tab",
			diff: "diff --git a/has space.go b/has space.go\n" +
				"index 1111111..2222222 100644\n" +
				"--- a/has space.go\t\n" +
				"+++ b/has space.go\t\n" +
				"@@ -1 +1 @@\n" +
				"-a\n" +
				"+b\n",
			want: gitdiff.Lines{"has space.go": {1: true}},
		},
		{
			name: "quoted paths",
			diff: `diff --git "a/tab\there.go" "b/tab\there.go"
index 1111111..2222222 100644
--- "a/tab\there.go"
+++ "b/tab\there.go"
@@ -4 +4 @@
-a
+b
diff --git "a/\355\225\234.go" "b/\355\225\234.go"
index 1111111..2222222 100644
--- "a/\355\225\234.go"
+++ "b/\355\225\234.go"
@@ -5,0 +6 @@
+c
`,
			want: gitdiff.Lines{"tab\there.go": {4: true}, "한.go": {6: true}},
		},
		{
			name: "unquoted non-ASCII path",
			diff: `diff --git a/한글.go b/한글.go
index 1111111..2222222 100644
--- a/한글.go
+++ b/한글.go
@@ -1 +1 @@
-a
+b
`,
			want: gitdiff.Lines{"한글.go": {1: true}},
		},
		{
			name: "binary file",
			diff: `diff --git a/img.png b/img.png
index 1111111..2222222 100644
Binary files a/img.png and b/img.png differ
`,
			want: gitdiff.Lines{},
		},
		{
			name: "changed lines that look like headers stay in their hunk",
			diff: `diff --git a/a.go b/a.go
index 1111111..2222222 100644
--- a/a.go
+++ b/a.go
@@ -1,2 +1,2 @@
--- a/evil.go
-@@ -9 +9 @@
+++ b/evil.go
+@@ -7 +7,5 @@
@@ -5 +5 @@
-x
+y
`,
			want: gitdiff.Lines{"a.go": {1: true, 2: true, 5: true}},
		},
		{
			name: "missing final newline markers are not hunk lines",
			diff: `diff --git a/a.go b/a.go
index 1111111..2222222 100644
--- a/a.go
+++ b/a.go
@@ -2 +2 @@
-b
\ No newline at end of file
+++ not a header
\ No newline at end of file
`,
			want: gitdiff.Lines{"a.go": {2: true}},
		},
		{
			name:    "malformed hunk header",
			diff:    "diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -x +y @@\n",
			wantErr: true,
		},
		{
			name:    "new path without the b/ prefix",
			diff:    "diff --git a/a.go b/a.go\n--- a/a.go\n+++ a.go\n@@ -1 +1 @@\n-a\n+b\n",
			wantErr: true,
		},
		{
			name:    "unterminated quoted path",
			diff:    "diff --git a/a.go b/a.go\n--- a/a.go\n+++ \"b/a.go\n@@ -1 +1 @@\n-a\n+b\n",
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := gitdiff.Parse([]byte(tt.diff))
			if tt.wantErr {
				if err == nil {
					t.Fatalf("Parse = %v, want an error", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Parse = %v, want %v", got, tt.want)
			}
		})
	}
}

// hostileConfig sets every option that would change the diff format if the tool did not pin it.
const hostileConfig = `[user]
	name = test
	email = test@example.com
[commit]
	gpgsign = false
[diff]
	noprefix = true
	mnemonicPrefix = true
	external = false
[diff "firstline"]
	textconv = head -n 1
[color]
	ui = always
[core]
	quotepath = true
`

func TestBaseAndStagedAgainstRealGit(t *testing.T) {
	repo := t.TempDir()
	config := filepath.Join(t.TempDir(), "gitconfig")
	writeFile(t, config, hostileConfig)
	t.Setenv("GIT_CONFIG_GLOBAL", config)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")

	module := filepath.Join(repo, "mod")
	writeFile(t, filepath.Join(repo, ".gitattributes"), "*.go diff=firstline\n")
	writeFile(t, filepath.Join(repo, "top.go"), "package top\n")
	writeFile(t, filepath.Join(module, "a.go"), "package m\n\nvar a = 1\n")
	writeFile(t, filepath.Join(module, "old name.go"), "package m\n\nvar b = 1\n\nvar c = 1\n")
	writeFile(t, filepath.Join(module, "한글.go"), "package m\n")
	writeFile(t, filepath.Join(module, "gone.go"), "package m\n")
	writeFile(t, filepath.Join(module, "unstaged.go"), "package m\n")
	runGit(t, repo, "init", "--quiet")
	runGit(t, repo, "add", "--all")
	runGit(t, repo, "commit", "--quiet", "--message", "base")

	writeFile(t, filepath.Join(repo, "top.go"), "package changed\n")
	writeFile(t, filepath.Join(module, "a.go"), "package m\n\nvar a = 2\nvar d = 3\n")
	writeFile(t, filepath.Join(module, "한글.go"), "package m\n\nvar h = 1\n")
	if err := os.Remove(filepath.Join(module, "gone.go")); err != nil {
		t.Fatal(err)
	}

	changed := gitdiff.Lines{
		"top.go":    {1: true},
		"mod/a.go":  {3: true, 4: true},
		"mod/한글.go": {2: true, 3: true},
	}
	base, err := gitdiff.Base(module, "HEAD")
	if err != nil {
		t.Fatalf("Base: %v", err)
	}
	if want := (&gitdiff.Diff{Lines: changed, Prefix: "mod/"}); !reflect.DeepEqual(base, want) {
		t.Errorf("Base = %+v, want %+v", base, want)
	}

	runGit(t, repo, "add", "--all")
	runGit(t, repo, "mv", "mod/old name.go", "mod/new name.go")
	writeFile(t, filepath.Join(module, "new name.go"), "package m\n\nvar b = 2\n\nvar c = 1\n")
	runGit(t, repo, "add", "mod/new name.go")
	writeFile(t, filepath.Join(module, "한글.go"), "package m\n\nvar later = 0\n\nvar h = 1\n")
	writeFile(t, filepath.Join(module, "unstaged.go"), "package m\n\nvar u = 1\n")
	writeFile(t, filepath.Join(module, "fresh.go"), "package m\n")

	changed["mod/new name.go"] = map[int]bool{3: true}
	staged, err := gitdiff.Staged(module)
	if err != nil {
		t.Fatalf("Staged: %v", err)
	}
	want := &gitdiff.Diff{
		Lines:    changed,
		Prefix:   "mod/",
		Dirty:    []string{"mod/한글.go"},
		Unstaged: []string{"mod/unstaged.go", "mod/한글.go", "mod/fresh.go"},
	}
	if !reflect.DeepEqual(staged, want) {
		t.Errorf("Staged = %+v, want %+v", staged, want)
	}

	if _, err := gitdiff.Base(module, "no-such-ref"); err == nil {
		t.Error("Base with an unknown ref returned no error")
	}
	outside := t.TempDir()
	if _, err := gitdiff.Base(outside, "HEAD"); err == nil || !strings.HasPrefix(err.Error(), outside+" is not in a git repository") {
		t.Errorf("Base outside a git repository = %v, want an error that says so of %s", err, outside)
	}
	if diff, err := gitdiff.Base(filepath.Join(outside, "missing"), "HEAD"); err == nil {
		t.Errorf("Base in a directory that does not exist = %+v, want an error", diff)
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}
