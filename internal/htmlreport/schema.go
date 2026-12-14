package htmlreport

import (
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/marshallku/go-mutants/internal/mutant"
)

const (
	schemaVersion = "2"
	frameworkName = "go-mutants"
	sourceLang    = "go"
	// The schema requires thresholds; go-mutants never computes or shows a score against them.
	thresholdHigh = 80
	thresholdLow  = 60
)

const statusFallback = "RuntimeError"

var schemaStatuses = map[mutant.Status]string{
	mutant.StatusKilled:     "Killed",
	mutant.StatusLived:      "Survived",
	mutant.StatusNotCovered: "NoCoverage",
	mutant.StatusTimedOut:   "Timeout",
	mutant.StatusNotViable:  "CompileError",
	mutant.StatusError:      "RuntimeError",
	mutant.StatusSkipped:    "Ignored",
	mutant.StatusPending:    "Pending",
}

type schemaReport struct {
	SchemaVersion string                 `json:"schemaVersion"`
	Thresholds    schemaThresholds       `json:"thresholds"`
	Framework     schemaFramework        `json:"framework"`
	Files         map[string]*schemaFile `json:"files"`
}

type schemaThresholds struct {
	High int `json:"high"`
	Low  int `json:"low"`
}

type schemaFramework struct {
	Name string `json:"name"`
}

type schemaFile struct {
	Language string         `json:"language"`
	Source   string         `json:"source"`
	Mutants  []schemaMutant `json:"mutants"`
}

type schemaMutant struct {
	ID           string         `json:"id"`
	MutatorName  string         `json:"mutatorName"`
	Location     schemaLocation `json:"location"`
	Status       string         `json:"status"`
	StatusReason string         `json:"statusReason,omitempty"`
	KilledBy     []string       `json:"killedBy,omitempty"`
	Description  string         `json:"description"`
	Replacement  string         `json:"replacement"`
}

type schemaLocation struct {
	Start schemaPosition `json:"start"`
	End   schemaPosition `json:"end"`
}

type schemaPosition struct {
	Line   int `json:"line"`
	Column int `json:"column"`
}

// WriteSchemaJSON writes in as one mutation-testing-report-schema (version 2) document, with files keyed by
// module-relative path and mutants ordered by line and ID. It fails when a mutated file has no source or a
// mutant's edits do not fit its source.
func WriteSchemaJSON(w io.Writer, in Input) error {
	report := schemaReport{
		SchemaVersion: schemaVersion,
		Thresholds:    schemaThresholds{High: thresholdHigh, Low: thresholdLow},
		Framework:     schemaFramework{Name: frameworkName},
		Files:         map[string]*schemaFile{},
	}
	for _, group := range byFile(sortedResults(in.Results)) {
		file, err := schemaFileOf(in.Sources, group)
		if err != nil {
			return err
		}
		report.Files[group[0].Mutant.File] = file
	}
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	return enc.Encode(report)
}

func schemaFileOf(sources map[string][]byte, results []mutant.Result) (*schemaFile, error) {
	src, err := sourceOf(sources, results[0].Mutant.File)
	if err != nil {
		return nil, err
	}
	lines := newLineIndex(src)
	file := &schemaFile{Language: sourceLang, Source: string(src), Mutants: make([]schemaMutant, 0, len(results))}
	for _, r := range results {
		m, err := schemaMutantOf(src, lines, r)
		if err != nil {
			return nil, err
		}
		file.Mutants = append(file.Mutants, m)
	}
	return file, nil
}

func schemaMutantOf(src []byte, lines lineIndex, r mutant.Result) (schemaMutant, error) {
	edit, err := locatingEdit(src, lines, r.Mutant)
	if err != nil {
		return schemaMutant{}, err
	}
	status, reason := schemaStatus(r)
	return schemaMutant{
		ID:          r.Mutant.ID,
		MutatorName: string(r.Mutant.Kind),
		Location: schemaLocation{
			Start: lines.position(src, edit.Start),
			End:   lines.position(src, edit.End),
		},
		Status:       status,
		StatusReason: reason,
		KilledBy:     r.KilledBy,
		Description:  description(r.Mutant),
		Replacement:  edit.New,
	}, nil
}

// locatingEdit returns the edit that starts on the mutant's line, which a repair edit earlier in the file may
// precede, or else the first edit in file order.
func locatingEdit(src []byte, lines lineIndex, m mutant.Mutant) (mutant.Edit, error) {
	sorted, err := mutant.Sorted(m.Edits, len(src))
	if err != nil {
		return mutant.Edit{}, fmt.Errorf("htmlreport: mutant %s: %w", m.ID, err)
	}
	if len(sorted) == 0 {
		return mutant.Edit{}, fmt.Errorf("htmlreport: mutant %s has no edits", m.ID)
	}
	for _, e := range sorted {
		if lines.line(e.Start) == m.Line {
			return e, nil
		}
	}
	return sorted[0], nil
}

func schemaStatus(r mutant.Result) (status, reason string) {
	status, ok := schemaStatuses[r.Status]
	if ok {
		return status, joinReason(r.Detail, r.Failure)
	}
	reason = "unknown status " + string(r.Status)
	if r.Detail != "" {
		reason += ": " + r.Detail
	}
	return statusFallback, reason
}

func joinReason(detail, failure string) string {
	if detail == "" || failure == "" {
		return detail + failure
	}
	return detail + "\n" + failure
}

func description(m mutant.Mutant) string {
	if m.Hint == "" {
		return m.ID
	}
	return fmt.Sprintf("%s (hint: %s)", m.ID, m.Hint)
}

// lineIndex holds the byte offset at which each line starts.
type lineIndex []int

func newLineIndex(src []byte) lineIndex {
	starts := lineIndex{0}
	for i, b := range src {
		if b == '\n' {
			starts = append(starts, i+1)
		}
	}
	return starts
}

func (ix lineIndex) line(offset int) int {
	return sort.Search(len(ix), func(i int) bool { return ix[i] > offset })
}

// position counts columns in UTF-16 code units because mutation-testing-elements indexes JavaScript strings.
func (ix lineIndex) position(src []byte, offset int) schemaPosition {
	line := ix.line(offset)
	column := 1
	for rest := src[ix[line-1]:offset]; len(rest) > 0; {
		r, size := utf8.DecodeRune(rest)
		column += utf16.RuneLen(r)
		rest = rest[size:]
	}
	return schemaPosition{Line: line, Column: column}
}
