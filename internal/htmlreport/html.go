package htmlreport

import (
	_ "embed"
	"fmt"
	"html/template"
	"io"
	"slices"
	"strings"

	"github.com/marshallku/go-mutants/internal/mutant"
)

//go:embed report.html.tmpl
var pageSource string

var pageTemplate = template.Must(template.New("report").Parse(pageSource))

// severity lists the statuses from the one that most needs a reader's attention to the one that least does.
var severity = []mutant.Status{
	mutant.StatusLived,
	mutant.StatusNotCovered,
	mutant.StatusError,
	mutant.StatusPending,
	mutant.StatusTimedOut,
	mutant.StatusKilled,
	mutant.StatusNotViable,
	mutant.StatusSkipped,
}

const otherStatusClass = "s-other"

type pageView struct {
	Total    int
	Counts   []statusCount
	Sections []sectionView
	Files    []fileView
}

type statusCount struct {
	Status string
	N      int
}

type sectionView struct {
	ID, Title, Note string
	Mutants         []mutantView
}

type fileView struct {
	Anchor, Path string
	Survivors    int
	Lines        []lineView
	Mutants      []mutantView
}

type lineView struct {
	Anchor string
	N      int
	Text   string
	Status string
	Class  string
	Count  int
	Target string
}

type mutantView struct {
	Anchor, LineAnchor     string
	ID, Kind, Status, Hint string
	Class, Location        string
	Detail, Why            string
	Failure                string
	Tests                  []string
	Diff                   []diffLine
}

type diffLine struct {
	Class, Text string
}

// WriteHTML writes in as one HTML page that loads nothing from outside itself: per-status counts, the
// survivors grouped by what they mean, then every file's source with its mutants and their diffs. It fails
// when a mutated file has no source or a mutant's edits do not fit its source.
func WriteHTML(w io.Writer, in Input) error {
	view, err := newPageView(in)
	if err != nil {
		return err
	}
	if err := pageTemplate.Execute(w, view); err != nil {
		return fmt.Errorf("htmlreport: %w", err)
	}
	return nil
}

func newPageView(in Input) (pageView, error) {
	results := sortedResults(in.Results)
	view := pageView{Total: len(results), Counts: countStatuses(results)}
	views := make(map[string]mutantView, len(results))
	for i, group := range byFile(results) {
		file, err := newFileView(fmt.Sprintf("f%d", i+1), group, in, len(views))
		if err != nil {
			return pageView{}, err
		}
		for j, m := range file.Mutants {
			views[group[j].Mutant.ID] = m
		}
		view.Files = append(view.Files, file)
	}
	view.Sections = survivorSections(results, views, in.OutputIsGap)
	return view, nil
}

func survivorSections(results []mutant.Result, views map[string]mutantView, outputIsGap bool) []sectionView {
	candidates := []struct {
		section sectionView
		class   mutant.Class
	}{
		{sectionView{ID: "gaps", Title: "Gaps", Note: "Survived, or never run because no test executes the code."}, mutant.ClassGap},
		{sectionView{ID: "output", Title: "Output not verified", Note: "Only changes what is printed or logged: survived, or never run because no test executes the code."}, mutant.ClassOutput},
		{sectionView{ID: "errors", Title: "Could not be judged", Note: "The run failed before a verdict."}, mutant.ClassUnjudged},
	}
	var sections []sectionView
	for _, c := range candidates {
		for _, r := range results {
			if r.Class(outputIsGap) == c.class {
				c.section.Mutants = append(c.section.Mutants, views[r.Mutant.ID])
			}
		}
		if len(c.section.Mutants) > 0 {
			sections = append(sections, c.section)
		}
	}
	return sections
}

func countStatuses(results []mutant.Result) []statusCount {
	counts := map[mutant.Status]int{}
	for _, r := range results {
		counts[r.Status]++
	}
	statuses := make([]mutant.Status, 0, len(counts))
	for s := range counts {
		statuses = append(statuses, s)
	}
	slices.SortFunc(statuses, compareSeverity)
	out := make([]statusCount, 0, len(statuses))
	for _, s := range statuses {
		out = append(out, statusCount{Status: string(s), N: counts[s]})
	}
	return out
}

func rank(s mutant.Status) int {
	if i := slices.Index(severity, s); i >= 0 {
		return i
	}
	return len(severity)
}

func compareSeverity(a, b mutant.Status) int {
	if d := rank(a) - rank(b); d != 0 {
		return d
	}
	return strings.Compare(string(a), string(b))
}

func statusClass(s mutant.Status) string {
	if !slices.Contains(severity, s) {
		return otherStatusClass
	}
	return "s-" + strings.ReplaceAll(strings.ToLower(string(s)), "_", "-")
}

func newFileView(anchor string, results []mutant.Result, in Input, firstIndex int) (fileView, error) {
	path := results[0].Mutant.File
	src, err := sourceOf(in.Sources, path)
	if err != nil {
		return fileView{}, err
	}
	file := fileView{Anchor: anchor, Path: path, Lines: sourceLines(anchor, src)}
	for i, r := range results {
		m, err := newMutantView(fmt.Sprintf("m%d", firstIndex+i+1), anchor, src, r)
		if err != nil {
			return fileView{}, err
		}
		file.Mutants = append(file.Mutants, m)
		switch r.Class(in.OutputIsGap) {
		case mutant.ClassGap, mutant.ClassOutput:
			file.Survivors++
		}
		markLine(file.Lines, r, m.Anchor)
	}
	return file, nil
}

func sourceLines(anchor string, src []byte) []lineView {
	text := strings.TrimSuffix(string(src), "\n")
	var lines []lineView
	for i, line := range strings.Split(text, "\n") {
		lines = append(lines, lineView{Anchor: lineAnchor(anchor, i+1), N: i + 1, Text: line})
	}
	return lines
}

func lineAnchor(fileAnchor string, line int) string {
	return fmt.Sprintf("%s-L%d", fileAnchor, line)
}

func markLine(lines []lineView, r mutant.Result, target string) {
	if r.Mutant.Line < 1 || r.Mutant.Line > len(lines) {
		return
	}
	l := &lines[r.Mutant.Line-1]
	l.Count++
	if l.Status != "" && compareSeverity(mutant.Status(l.Status), r.Status) <= 0 {
		return
	}
	l.Status, l.Class, l.Target = string(r.Status), statusClass(r.Status), target
}

func newMutantView(anchor, fileAnchor string, src []byte, r mutant.Result) (mutantView, error) {
	diff, err := mutant.Diff(src, r.Mutant.Edits)
	if err != nil {
		return mutantView{}, fmt.Errorf("htmlreport: mutant %s: %w", r.Mutant.ID, err)
	}
	return mutantView{
		Anchor:     anchor,
		LineAnchor: lineAnchor(fileAnchor, r.Mutant.Line),
		ID:         r.Mutant.ID,
		Kind:       string(r.Mutant.Kind),
		Status:     string(r.Status),
		Hint:       string(r.Mutant.Hint),
		Class:      statusClass(r.Status),
		Location:   fmt.Sprintf("%s:%d", r.Mutant.File, r.Mutant.Line),
		Detail:     r.Detail,
		Why:        r.Mutant.Why,
		Failure:    r.Failure,
		Tests:      r.Tests,
		Diff:       diffLines(diff),
	}, nil
}

func diffLines(diff string) []diffLine {
	var lines []diffLine
	for line := range strings.Lines(diff) {
		lines = append(lines, diffLine{Class: diffClass(line), Text: line})
	}
	return lines
}

func diffClass(line string) string {
	switch {
	case strings.HasPrefix(line, "@@"):
		return "d-hunk"
	case strings.HasPrefix(line, "-"):
		return "d-del"
	case strings.HasPrefix(line, "+"):
		return "d-add"
	default:
		return "d-note"
	}
}
