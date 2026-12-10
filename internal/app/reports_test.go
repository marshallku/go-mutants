package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/marshallku/go-mutants/internal/report"
)

type schemaVerdict struct {
	status, reason string
}

// readSchema decodes a --report-json file into the status and status reason of every mutant by ID.
func readSchema(t *testing.T, path string) map[string]schemaVerdict {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		SchemaVersion string
		Files         map[string]struct {
			Mutants []struct {
				ID, Status, StatusReason string
			}
		}
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	if doc.SchemaVersion != "2" {
		t.Errorf("schemaVersion %q, want 2", doc.SchemaVersion)
	}
	got := map[string]schemaVerdict{}
	for _, file := range doc.Files {
		for _, m := range file.Mutants {
			got[m.ID] = schemaVerdict{m.Status, m.StatusReason}
		}
	}
	return got
}

func runText(t *testing.T, dir string, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr strings.Builder
	code := run(t.Context(), invocation{dir: dir, args: args, stdout: &stdout, stderr: &stderr})
	return code, stdout.String(), stderr.String()
}

func TestReportFiles(t *testing.T) {
	t.Run("next to the text report", func(t *testing.T) {
		t.Parallel()
		const survivor = "greet.go:Welcome:CALL_DROP:1"
		dir := t.TempDir()
		copyFixture(t, "greeter", dir)
		writeConfig(t, dir, `[[skip]]
id = "greet.go:Greeting:RETURN_ZERO:1"
why = "fixture reason"
`)
		html := filepath.Join(dir, "report.html")
		plainCode, plain, _ := runText(t, dir, "all")
		code, stdout, stderr := runText(t, dir, "all", "--report-json", "report.json", "--report-html", html)
		if code != report.ExitClean || plainCode != report.ExitClean || stdout != plain {
			t.Errorf("exit %d and %d, stdout with report files:\n%s\nwithout:\n%s\nstderr: %s; want 0 and the same stdout",
				code, plainCode, stdout, plain, stderr)
		}

		want := map[string]schemaVerdict{
			"greet.go:IsBlank:COND_NEGATE:1":      {"Killed", ""},
			"greet.go:IsBlank:RETURN_BOOL_FLIP:1": {"Killed", ""},
			"greet.go:IsBlank:RETURN_BOOL_FLIP:2": {"Killed", ""},
			"greet.go:Greeting:RETURN_ZERO:1":     {"Ignored", "fixture reason"},
			"greet.go:Greeting:RETURN_ZERO:2":     {"Killed", ""},
			"greet.go:Welcome:LOOP_BREAK:1":       {"Killed", ""},
			"greet.go:Welcome:LOOP_CTRL:1":        {"Killed", ""},
			survivor:                              {"Survived", ""},
			"greet.go:Welcome:INCDEC:1":           {"Killed", ""},
			"greet.go:Welcome:RETURN_ZERO:1":      {"Killed", ""},
		}
		if got := readSchema(t, filepath.Join(dir, "report.json")); !reflect.DeepEqual(got, want) {
			t.Errorf("report.json verdicts %v, want %v", got, want)
		}
		page, err := os.ReadFile(html)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(page), survivor) {
			t.Errorf("report.html does not name the survivor %s", survivor)
		}
	})
	t.Run("of a list", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		copyFixture(t, "ledger", dir)
		if code, _, stderr := runText(t, dir, "all", "--list", "--report-json", "report.json"); code != report.ExitClean {
			t.Fatalf("exit %d, stderr %s; want 0", code, stderr)
		}
		want := map[string]schemaVerdict{}
		for _, id := range ledgerIDs {
			want[id] = schemaVerdict{status: "Pending"}
		}
		if got := readSchema(t, filepath.Join(dir, "report.json")); !reflect.DeepEqual(got, want) {
			t.Errorf("report.json verdicts %v, want %v", got, want)
		}
	})
	t.Run("unwritable path", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		copyFixture(t, "greeter", dir)
		code, _, stderr := runText(t, dir, "all", "--list", "--report-html", filepath.Join("missing", "report.html"))
		if code != report.ExitUnmeasurable || !strings.Contains(stderr, "report.html") {
			t.Errorf("exit %d, stderr %q; want 2 and the report path on stderr", code, stderr)
		}
	})
}
