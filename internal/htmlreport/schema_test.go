package htmlreport_test

import (
	"bytes"
	"encoding/json"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/marshallku/go-mutants/internal/htmlreport"
	"github.com/marshallku/go-mutants/internal/mutant"
)

const srcA = `package a

func F(x int) int {
	if x > 0 {
		return x + 1
	}
	println("done")
	return 0
}
`

const srcB = "package b\n\nvar s = \"😀é\" + t\n"

// replace builds an edit over the n-th occurrence (1-based) of old in src.
func replace(t *testing.T, src, old string, n int, repl string) mutant.Edit {
	t.Helper()
	start := -1
	for range n {
		next := strings.Index(src[start+1:], old)
		if next < 0 {
			t.Fatalf("occurrence %d of %q not in source", n, old)
		}
		start += next + 1
	}
	return mutant.Edit{Start: start, End: start + len(old), New: repl}
}

func result(id, kind, file string, line int, status mutant.Status, edits ...mutant.Edit) mutant.Result {
	return mutant.Result{
		Mutant: mutant.Mutant{ID: id, Kind: mutant.Kind(kind), File: file, Line: line, Edits: edits},
		Status: status,
	}
}

func schemaInput(t *testing.T) htmlreport.Input {
	ifBlock := "\tif x > 0 {\n\t\treturn x + 1\n\t}\n"
	outputDrop := result("pkg/a.go:F:CALL_DROP:1", "CALL_DROP", "pkg/a.go", 7, mutant.StatusLived,
		replace(t, srcA, "\tprintln(\"done\")\n", 1, ""))
	outputDrop.Mutant.Hint = mutant.HintOutput
	errored := result("pkg/a.go:F:LITERAL:2", "LITERAL", "pkg/a.go", 8, mutant.StatusError, replace(t, srcA, "0\n", 1, "1\n"))
	errored.Detail = "go test: signal: killed"
	skipped := result("pkg/a.go:F:LITERAL:3", "LITERAL", "pkg/a.go", 8, mutant.StatusSkipped, replace(t, srcA, "0\n", 1, "1\n"))
	skipped.Detail = "flaky under -race"
	killed := result("pkg/a.go:F:CONDITIONALS_BOUNDARY:1", "CONDITIONALS_BOUNDARY", "pkg/a.go", 4, mutant.StatusKilled,
		replace(t, srcA, ">", 1, ">="))
	killed.KilledBy = []string{"TestF", "TestF/positive"}
	killed.Detail = "the test binary ran out of memory under the memory limit of 1024 bytes"
	killed.Failure = "--- FAIL: TestF/positive (0.00s)\nfatal error: out of memory\n"
	killedB := result("cmd/b.go:_:ARITHMETIC:1", "ARITHMETIC", "cmd/b.go", 3, mutant.StatusKilled, replace(t, srcB, "+", 1, "-"))
	killedB.Failure = "    b_test.go:9: Sum() = -1, want 3\n"
	return htmlreport.Input{
		Results: []mutant.Result{
			result("pkg/a.go:F:LITERAL:5", "LITERAL", "pkg/a.go", 8, "SURPRISE", replace(t, srcA, "0\n", 1, "1\n")),
			skipped,
			result("pkg/a.go:F:STATEMENT_DROP:1", "STATEMENT_DROP", "pkg/a.go", 4, mutant.StatusNotCovered,
				replace(t, srcA, ifBlock, 1, "\t_ = x\n")),
			result("pkg/a.go:F:ARITHMETIC:1", "ARITHMETIC", "pkg/a.go", 5, mutant.StatusLived,
				replace(t, srcA, "x int", 1, "_ int"), replace(t, srcA, "+", 1, "-")),
			outputDrop,
			result("pkg/a.go:F:CONDITIONALS_NEGATION:1", "CONDITIONALS_NEGATION", "pkg/a.go", 4, mutant.StatusTimedOut,
				replace(t, srcA, ">", 1, "<=")),
			result("pkg/a.go:F:LITERAL:4", "LITERAL", "pkg/a.go", 8, "PENDING", replace(t, srcA, "0\n", 1, "1\n")),
			errored,
			result("pkg/a.go:F:LITERAL:1", "LITERAL", "pkg/a.go", 8, mutant.StatusNotViable, replace(t, srcA, "0\n", 1, "1\n")),
			killed,
			killedB,
		},
		Sources: map[string][]byte{"pkg/a.go": []byte(srcA), "cmd/b.go": []byte(srcB)},
	}
}

func loc(startLine, startCol, endLine, endCol float64) map[string]any {
	return map[string]any{
		"start": map[string]any{"line": startLine, "column": startCol},
		"end":   map[string]any{"line": endLine, "column": endCol},
	}
}

func mut(id, kind string, location map[string]any, status, replacement, description string) map[string]any {
	return map[string]any{
		"id": id, "mutatorName": kind, "location": location, "status": status,
		"replacement": replacement, "description": description,
	}
}

func with(m map[string]any, key string, value any) map[string]any {
	m[key] = value
	return m
}

func withReason(m map[string]any, reason string) map[string]any {
	return with(m, "statusReason", reason)
}

func header(files map[string]any) map[string]any {
	return map[string]any{
		"schemaVersion": "2",
		"thresholds":    map[string]any{"high": 80.0, "low": 60.0},
		"framework":     map[string]any{"name": "go-mutants"},
		"files":         files,
	}
}

func TestWriteSchemaJSON(t *testing.T) {
	line8 := loc(8, 9, 9, 1)
	tests := []struct {
		name string
		in   htmlreport.Input
		want map[string]any
	}{
		{
			name: "every status, sorted files and mutants, locations from the generator edit",
			in:   schemaInput(t),
			want: header(map[string]any{
				"cmd/b.go": map[string]any{
					"language": "go",
					"source":   srcB,
					"mutants": []any{
						withReason(mut("cmd/b.go:_:ARITHMETIC:1", "ARITHMETIC", loc(3, 15, 3, 16), "Killed", "-",
							"cmd/b.go:_:ARITHMETIC:1"), "    b_test.go:9: Sum() = -1, want 3\n"),
					},
				},
				"pkg/a.go": map[string]any{
					"language": "go",
					"source":   srcA,
					"mutants": []any{
						withReason(with(mut("pkg/a.go:F:CONDITIONALS_BOUNDARY:1", "CONDITIONALS_BOUNDARY", loc(4, 7, 4, 8),
							"Killed", ">=", "pkg/a.go:F:CONDITIONALS_BOUNDARY:1"), "killedBy", []any{"TestF", "TestF/positive"}),
							"the test binary ran out of memory under the memory limit of 1024 bytes\n"+
								"--- FAIL: TestF/positive (0.00s)\nfatal error: out of memory\n"),
						mut("pkg/a.go:F:CONDITIONALS_NEGATION:1", "CONDITIONALS_NEGATION", loc(4, 7, 4, 8), "Timeout", "<=",
							"pkg/a.go:F:CONDITIONALS_NEGATION:1"),
						mut("pkg/a.go:F:STATEMENT_DROP:1", "STATEMENT_DROP", loc(4, 1, 7, 1), "NoCoverage", "\t_ = x\n",
							"pkg/a.go:F:STATEMENT_DROP:1"),
						mut("pkg/a.go:F:ARITHMETIC:1", "ARITHMETIC", loc(5, 12, 5, 13), "Survived", "-",
							"pkg/a.go:F:ARITHMETIC:1"),
						mut("pkg/a.go:F:CALL_DROP:1", "CALL_DROP", loc(7, 1, 8, 1), "Survived", "",
							"pkg/a.go:F:CALL_DROP:1 (hint: output)"),
						mut("pkg/a.go:F:LITERAL:1", "LITERAL", line8, "CompileError", "1\n", "pkg/a.go:F:LITERAL:1"),
						withReason(mut("pkg/a.go:F:LITERAL:2", "LITERAL", line8, "RuntimeError", "1\n", "pkg/a.go:F:LITERAL:2"),
							"go test: signal: killed"),
						withReason(mut("pkg/a.go:F:LITERAL:3", "LITERAL", line8, "Ignored", "1\n", "pkg/a.go:F:LITERAL:3"),
							"flaky under -race"),
						mut("pkg/a.go:F:LITERAL:4", "LITERAL", line8, "Pending", "1\n", "pkg/a.go:F:LITERAL:4"),
						withReason(mut("pkg/a.go:F:LITERAL:5", "LITERAL", line8, "RuntimeError", "1\n", "pkg/a.go:F:LITERAL:5"),
							"unknown status SURPRISE"),
					},
				},
			}),
		},
		{
			name: "no results still has a files object",
			in:   htmlreport.Input{},
			want: header(map[string]any{}),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			if err := htmlreport.WriteSchemaJSON(&out, tt.in); err != nil {
				t.Fatalf("WriteSchemaJSON: %v", err)
			}
			var got map[string]any
			if err := json.Unmarshal(out.Bytes(), &got); err != nil {
				t.Fatalf("decode: %v\n%s", err, out.String())
			}
			assertSchemaRequirements(t, got)
			if !reflect.DeepEqual(got, tt.want) {
				gotJSON, _ := json.MarshalIndent(got, "", "  ")
				wantJSON, _ := json.MarshalIndent(tt.want, "", "  ")
				t.Errorf("report:\n%s\nwant:\n%s", gotJSON, wantJSON)
			}
		})
	}
}

var schemaVersionPattern = regexp.MustCompile(`^([1-2])(\.(([1-9]\d*)|0)){0,2}$`)

var schemaStatuses = map[string]bool{
	"Killed": true, "Survived": true, "NoCoverage": true, "CompileError": true,
	"RuntimeError": true, "Timeout": true, "Ignored": true, "Pending": true,
}

// assertSchemaRequirements checks the required fields, enums and bounds of mutation-testing-report-schema
// (stryker-mutator/mutation-testing-elements, packages/report-schema/src/mutation-testing-report-schema.json).
func assertSchemaRequirements(t *testing.T, doc map[string]any) {
	t.Helper()
	version, ok := doc["schemaVersion"].(string)
	if !ok || !schemaVersionPattern.MatchString(version) {
		t.Errorf("schemaVersion = %v, want a string matching %s", doc["schemaVersion"], schemaVersionPattern)
	}
	thresholds, ok := doc["thresholds"].(map[string]any)
	if !ok {
		t.Fatalf("thresholds = %v, want an object", doc["thresholds"])
	}
	for _, key := range []string{"high", "low"} {
		assertInteger(t, "thresholds."+key, thresholds[key], 0, 100)
	}
	files, ok := doc["files"].(map[string]any)
	if !ok {
		t.Fatalf("files = %v, want an object", doc["files"])
	}
	for path, f := range files {
		file := f.(map[string]any)
		for _, key := range []string{"language", "source"} {
			if _, ok := file[key].(string); !ok {
				t.Errorf("files[%s].%s = %v, want a string", path, key, file[key])
			}
		}
		mutants, ok := file["mutants"].([]any)
		if !ok {
			t.Fatalf("files[%s].mutants = %v, want an array", path, file["mutants"])
		}
		ids := map[string]bool{}
		for _, m := range mutants {
			assertSchemaMutant(t, path, m.(map[string]any), ids)
		}
	}
}

func assertSchemaMutant(t *testing.T, path string, m map[string]any, ids map[string]bool) {
	t.Helper()
	id, _ := m["id"].(string)
	if id == "" || ids[id] {
		t.Errorf("files[%s]: mutant id %v is missing or repeated", path, m["id"])
	}
	ids[id] = true
	if _, ok := m["mutatorName"].(string); !ok {
		t.Errorf("%s: mutatorName = %v, want a string", id, m["mutatorName"])
	}
	if status, _ := m["status"].(string); !schemaStatuses[status] {
		t.Errorf("%s: status = %v, not in the schema enum", id, m["status"])
	}
	location, ok := m["location"].(map[string]any)
	if !ok {
		t.Fatalf("%s: location = %v, want an object", id, m["location"])
	}
	for _, end := range []string{"start", "end"} {
		position, ok := location[end].(map[string]any)
		if !ok {
			t.Fatalf("%s: location.%s = %v, want an object", id, end, location[end])
		}
		assertInteger(t, id+" location."+end+".line", position["line"], 1, -1)
		assertInteger(t, id+" location."+end+".column", position["column"], 1, -1)
	}
}

// assertInteger fails unless v is an integral JSON number within [low, high]; high < 0 means unbounded.
func assertInteger(t *testing.T, name string, v any, low, high float64) {
	t.Helper()
	n, ok := v.(float64)
	if !ok || n != float64(int64(n)) || n < low || high >= 0 && n > high {
		t.Errorf("%s = %v, want an integer in [%v, %v]", name, v, low, high)
	}
}
