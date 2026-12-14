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

// loggedError returns, without its indent, the first line of reason that a test of testdata/greeter reported,
// or reason itself when it holds none: the rest of a failure excerpt carries timings.
func loggedError(reason string) string {
	for line := range strings.Lines(reason) {
		if logged := strings.TrimSpace(line); strings.HasPrefix(logged, "greet_test.go:") {
			return logged
		}
	}
	return reason
}

func runText(t *testing.T, dir string, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr strings.Builder
	code := run(t.Context(), invocation{dir: dir, args: userCache(args), stdout: &stdout, stderr: &stderr})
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
		plainCode, plain, _ := runText(t, dir, "all", "--mutators", "return-zero,call-drop")
		code, stdout, stderr := runText(t, dir, "all", "--mutators", "return-zero,call-drop",
			"--report-json", "report.json", "--report-html", html)
		if code != report.ExitClean || plainCode != report.ExitClean || stdout != plain {
			t.Errorf("exit %d and %d, stdout with report files:\n%s\nwithout:\n%s\nstderr: %s; want 0 and the same stdout",
				code, plainCode, stdout, plain, stderr)
		}

		want := map[string]schemaVerdict{
			"greet.go:Greeting:RETURN_ZERO:1": {"Ignored", "fixture reason"},
			"greet.go:Greeting:RETURN_ZERO:2": {"Killed", `greet_test.go:12: Greeting("Ada") = "", want "Hello, Ada!"`},
			survivor:                          {"Survived", ""},
			"greet.go:Welcome:RETURN_ZERO:1":  {"Killed", "greet_test.go:19: Welcome = 0, want 2"},
		}
		got := readSchema(t, filepath.Join(dir, "report.json"))
		for id, v := range got {
			if v.status == "Killed" {
				got[id] = schemaVerdict{v.status, loggedError(v.reason)}
			}
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("report.json verdicts %v, want %v", got, want)
		}
		page, err := os.ReadFile(html)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(page), survivor) || !strings.Contains(string(page), ">Output not verified (1)<") {
			t.Errorf("report.html does not name the survivor %s as the one mutant whose output is not verified", survivor)
		}
	})
	t.Run("the HTML report follows output = gap", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		copyFixture(t, "greeter", dir)
		writeConfig(t, dir, `output = "gap"`)
		html := filepath.Join(dir, "report.html")
		if code, _, stderr := runText(t, dir, "all", "--mutators", "call-drop", "--report-html", html); code != report.ExitGaps {
			t.Fatalf("exit %d, stderr %s; want 1", code, stderr)
		}
		page, err := os.ReadFile(html)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(page), ">Gaps (1)<") || strings.Contains(string(page), ">Output not verified (") {
			t.Errorf("report.html does not show the one survivor as a gap:\n%s", page)
		}
	})
	t.Run("survivors grouped by function", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		copyFixture(t, "quota", dir)
		code, stdout, stderr := runText(t, dir, "all", "--mutators", "cond-boundary")
		const wantText = `Gaps (1):
  quota.go: Largest (1)
    quota.go:Largest:COND_BOUNDARY:1  LIVED
      quota.go:47
      @@ -47 +47 @@
      -		if v > top {
      +		if v >= top {

Output not verified (1):
  quota.go: Remaining (1)
    quota.go:Remaining:COND_BOUNDARY:1  LIVED
      quota.go:37
      @@ -37 +37 @@
      -	if left <= 0 {
      +	if left < 0 {

3 mutants: KILLED 1, LIVED 2
`
		if code != report.ExitGaps || stdout != wantText {
			t.Errorf("exit %d, stdout:\n%s\nwant 1 and:\n%s\nstderr: %s", code, stdout, wantText, stderr)
		}
	})
	t.Run("of a list over several files", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		copyFixture(t, "inventory", dir)
		if code, _, stderr := runText(t, dir, "all", "--list", "--report-json", "report.json"); code != report.ExitClean {
			t.Fatalf("exit %d, stderr %s; want 0", code, stderr)
		}
		want := map[string]schemaVerdict{}
		for id := range inventoryVerdicts {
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
