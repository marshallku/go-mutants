package config_test

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/marshallku/go-mutants/internal/config"
)

func TestLoad(t *testing.T) {
	const absent = "\x00absent"
	tests := []struct {
		name    string
		content string
		want    config.Config
		// wantErr is a part of the offending input that the error must name; "" means Load succeeds.
		wantErr string
	}{
		{
			name:    "no file",
			content: absent,
			want:    config.Config{Output: config.OutputHint},
		},
		{
			name:    "empty file",
			content: "",
			want:    config.Config{Output: config.OutputHint},
		},
		{
			name: "output and skips",
			content: `output = "gap"

[[skip]]
id = "a.go:F:CALL_DROP:1"
why = "stdout only"

[[skip]]
id = "pkg/b.go:T.M:ERROR_BRANCH_SKIP:2"
why = "cannot fail in tests"
`,
			want: config.Config{Output: config.OutputGap, Skips: []config.Skip{
				{ID: "a.go:F:CALL_DROP:1", Why: "stdout only"},
				{ID: "pkg/b.go:T.M:ERROR_BRANCH_SKIP:2", Why: "cannot fail in tests"},
			}},
		},
		{
			name: "run defaults and excludes",
			content: `mutators = "ast,arith"
exclude = ["gen/**", "**/*_mock.go"]
jobs = 1
timeout = "1m30s"
`,
			want: config.Config{
				Output:   config.OutputHint,
				Mutators: "ast,arith",
				Exclude:  []string{"gen/**", "**/*_mock.go"},
				Jobs:     1,
				Timeout:  90 * time.Second,
			},
		},
		{
			name:    "output skip",
			content: `output = "skip"`,
			want:    config.Config{Output: config.OutputSkip},
		},
		{
			name:    "skips keep the default output",
			content: "[[skip]]\nid = \"a.go:F:CALL_DROP:1\"\nwhy = \"x\"\n",
			want: config.Config{Output: config.OutputHint, Skips: []config.Skip{
				{ID: "a.go:F:CALL_DROP:1", Why: "x"},
			}},
		},
		{name: "unknown output value", content: `output = "loud"`, wantErr: "loud"},
		{name: "empty output value", content: `output = ""`, wantErr: "output"},
		{name: "skip without why", content: "[[skip]]\nid = \"a.go:F:CALL_DROP:1\"\n", wantErr: "a.go:F:CALL_DROP:1"},
		{name: "skip with blank why", content: "[[skip]]\nid = \"a.go:F:CALL_DROP:1\"\nwhy = \"  \"\n", wantErr: "a.go:F:CALL_DROP:1"},
		{name: "skip without id", content: "[[skip]]\nwhy = \"x\"\n", wantErr: "skip 1"},
		{
			name:    "duplicate id",
			content: "[[skip]]\nid = \"a.go:F:ARITH:1\"\nwhy = \"x\"\n\n[[skip]]\nid = \"a.go:F:ARITH:1\"\nwhy = \"y\"\n",
			wantErr: "a.go:F:ARITH:1",
		},
		{name: "unknown top-level key", content: `outptu = "gap"`, wantErr: "outptu"},
		{name: "unknown skip key", content: "[[skip]]\nid = \"a.go:F:ARITH:1\"\nwhy = \"x\"\nreason = \"y\"\n", wantErr: "skip.reason"},
		{name: "wrong value type", content: `output = 3`, wantErr: "output"},
		{name: "syntax error", content: `output = `, wantErr: config.FileName},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			if tt.content != absent {
				if err := os.WriteFile(filepath.Join(root, config.FileName), []byte(tt.content), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			got, err := config.Load(root)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("Load = %+v, %v; want an error naming %q", got, err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Load = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestStale(t *testing.T) {
	cfg := config.Config{Skips: []config.Skip{
		{ID: "a.go", Why: "not a mutant ID"},
		{ID: "a.go:F:PATCH:0123abcd", Why: "only its patch file regenerates it"},
		{ID: "a.go:F:CALL_DROP:1", Why: "still generated"},
		{ID: "a.go:F:CALL_DROP:9", Why: "ordinal gone"},
		{ID: "b.go:G:ARITH:1", Why: "file not mutated in this run"},
		{ID: "c.go:H:ARITH:1", Why: "file mutated, no mutants left"},
		{ID: "sub/dir/d.go:T.M:FIELD_DROP:2", Why: "nested path, another function has the ordinal"},
	}}
	generated := map[string][]string{
		"a.go":         {"a.go:F:CALL_DROP:1", "a.go:F:CALL_DROP:2"},
		"c.go":         nil,
		"sub/dir/d.go": {"sub/dir/d.go:T.N:FIELD_DROP:2"},
	}
	want := []string{"a.go:F:CALL_DROP:9", "c.go:H:ARITH:1", "sub/dir/d.go:T.M:FIELD_DROP:2"}
	if got := cfg.Stale(generated); !slices.Equal(got, want) {
		t.Errorf("Stale = %q, want %q", got, want)
	}
}

func TestExcludes(t *testing.T) {
	cfg := config.Config{Exclude: []string{"internal/gen/**", "**/*_mock.go", "cmd/*/main.go", "top.go"}}
	tests := map[string]bool{
		"internal/gen/a.go":         true,
		"internal/gen/deep/er/b.go": true,
		"internal/generated/a.go":   false,
		"store_mock.go":             true,
		"a/b/c/store_mock.go":       true,
		"a/b/store_mock.go.txt":     false,
		"cmd/tool/main.go":          true,
		"cmd/tool/sub/main.go":      false,
		"top.go":                    true,
		"sub/top.go":                false,
	}
	for file, want := range tests {
		if got := cfg.Excludes(file); got != want {
			t.Errorf("Excludes(%q) = %v, want %v", file, got, want)
		}
	}
}
