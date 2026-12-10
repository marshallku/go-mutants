package mutant_test

import (
	"testing"

	"github.com/marshallku/go-mutants/internal/mutant"
)

func TestApply(t *testing.T) {
	const src = "abcdef"
	tests := []struct {
		name    string
		edits   []mutant.Edit
		want    string
		wantErr bool
	}{
		{name: "no edits", want: "abcdef"},
		{name: "unsorted replace, delete and insert", edits: []mutant.Edit{{4, 6, "Z"}, {0, 1, ""}, {2, 2, "-"}}, want: "b-cdZ"},
		{name: "touching ranges", edits: []mutant.Edit{{0, 2, "x"}, {2, 4, "y"}}, want: "xyef"},
		{name: "insertions at one offset keep order", edits: []mutant.Edit{{3, 3, "1"}, {3, 3, "2"}}, want: "abc12def"},
		{name: "insertion at the start of a replaced range", edits: []mutant.Edit{{2, 4, "R"}, {2, 2, "i"}}, want: "abiRef"},
		{name: "insertion at end of file", edits: []mutant.Edit{{6, 6, "!"}}, want: "abcdef!"},
		{name: "overlap", edits: []mutant.Edit{{2, 4, "y"}, {0, 3, "x"}}, wantErr: true},
		{name: "insertion inside a replaced range", edits: []mutant.Edit{{1, 4, "x"}, {2, 2, "y"}}, wantErr: true},
		{name: "end past the file", edits: []mutant.Edit{{4, 7, ""}}, wantErr: true},
		{name: "negative start", edits: []mutant.Edit{{-1, 2, ""}}, wantErr: true},
		{name: "end before start", edits: []mutant.Edit{{3, 2, ""}}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := mutant.Apply([]byte(src), tt.edits)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("Apply = %q, want an error", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("Apply: %v", err)
			}
			if string(got) != tt.want {
				t.Errorf("Apply = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestDiff(t *testing.T) {
	const lines = "a\nb\nc\nd\ne\n"
	tests := []struct {
		name    string
		src     string
		edits   []mutant.Edit
		want    string
		wantErr bool
	}{
		{
			name:  "replacement inside a line",
			src:   lines,
			edits: []mutant.Edit{{4, 5, "C"}},
			want:  "@@ -3 +3 @@\n-c\n+C\n",
		},
		{
			name:  "deleted line",
			src:   lines,
			edits: []mutant.Edit{{2, 4, ""}},
			want:  "@@ -2 +1,0 @@\n-b\n",
		},
		{
			name:  "line inserted at a line start",
			src:   lines,
			edits: []mutant.Edit{{4, 4, "x\n"}},
			want:  "@@ -2,0 +3 @@\n+x\n",
		},
		{
			name:  "line inserted at a line end",
			src:   lines,
			edits: []mutant.Edit{{3, 3, "\nx"}},
			want:  "@@ -2,0 +3 @@\n+x\n",
		},
		{
			name:  "line appended at end of file",
			src:   lines,
			edits: []mutant.Edit{{10, 10, "f\n"}},
			want:  "@@ -5,0 +6 @@\n+f\n",
		},
		{
			name:  "separate hunks shift the new line numbers",
			src:   lines,
			edits: []mutant.Edit{{6, 7, "D"}, {0, 2, ""}},
			want:  "@@ -1 +0,0 @@\n-a\n@@ -4 +3 @@\n-d\n+D\n",
		},
		{
			name:  "insertion next to a deleted line is one hunk",
			src:   lines,
			edits: []mutant.Edit{{3, 3, "\nx"}, {4, 6, ""}},
			want:  "@@ -3 +3 @@\n-c\n+x\n",
		},
		{
			name:  "unchanged line between two changes splits the hunk",
			src:   lines,
			edits: []mutant.Edit{{2, 4, ""}, {6, 7, "D"}},
			want:  "@@ -2 +1,0 @@\n-b\n@@ -4 +3 @@\n-d\n+D\n",
		},
		{
			name:  "two edits on one line",
			src:   "foo(a, b)\n",
			edits: []mutant.Edit{{4, 5, "x"}, {7, 8, "y"}},
			want:  "@@ -1 +1 @@\n-foo(a, b)\n+foo(x, y)\n",
		},
		{
			name:  "removed newline joins two lines",
			src:   lines,
			edits: []mutant.Edit{{3, 4, ""}},
			want:  "@@ -2,2 +2 @@\n-b\n-c\n+bc\n",
		},
		{
			name:  "replacement through a newline joins the next line",
			src:   lines,
			edits: []mutant.Edit{{2, 4, "x"}},
			want:  "@@ -2,2 +2 @@\n-b\n-c\n+xc\n",
		},
		{
			name:  "second edit extends the lines the first one touches",
			src:   lines,
			edits: []mutant.Edit{{3, 4, ""}, {5, 6, ""}},
			want:  "@@ -2,3 +2 @@\n-b\n-c\n-d\n+bcd\n",
		},
		{
			name:  "multi-line replacement",
			src:   lines,
			edits: []mutant.Edit{{2, 6, "x\ny\nz\n"}},
			want:  "@@ -2,2 +2,3 @@\n-b\n-c\n+x\n+y\n+z\n",
		},
		{
			name:  "last line without a newline",
			src:   "a\nb",
			edits: []mutant.Edit{{2, 3, "B"}},
			want:  "@@ -2 +2 @@\n-b\n\\ No newline at end of file\n+B\n\\ No newline at end of file\n",
		},
		{
			name:  "edit that changes nothing",
			src:   lines,
			edits: []mutant.Edit{{2, 3, "b"}},
			want:  "",
		},
		{
			name:    "overlapping edits",
			src:     lines,
			edits:   []mutant.Edit{{0, 3, ""}, {2, 4, ""}},
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := mutant.Diff([]byte(tt.src), tt.edits)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("Diff = %q, want an error", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("Diff: %v", err)
			}
			if got != tt.want {
				t.Errorf("Diff:\n%s\nwant:\n%s", got, tt.want)
			}
		})
	}
}
