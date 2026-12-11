package app

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/marshallku/go-mutants/internal/htmlreport"
	"github.com/marshallku/go-mutants/internal/mutant"
	"github.com/marshallku/go-mutants/internal/patch"
	"github.com/marshallku/go-mutants/internal/report"
)

// writeReports prints run on stdout, as text or JSON lines, then writes the report files opts asks for.
func writeReports(inv invocation, opts options, run report.Run) error {
	if err := writeStdout(inv, opts, run); err != nil {
		return err
	}
	return writeReportFiles(inv, opts, run)
}

func writeStdout(inv invocation, opts options, run report.Run) error {
	if len(run.Results) == 0 {
		info := inv.stdout
		if opts.json {
			info = inv.stderr
		}
		note := ""
		if run.Discarded > 0 {
			note = fmt.Sprintf(" (%s discarded by the pre-filter)", report.Candidates(run.Discarded))
		}
		fmt.Fprintf(info, "go-mutants: nothing to mutate%s\n", note)
		return nil
	}
	if !opts.json {
		return report.WriteText(inv.stdout, run)
	}
	for _, r := range run.Results {
		if r.Status == mutant.StatusError {
			fmt.Fprintf(inv.stderr, "go-mutants: %s: %s\n", r.Mutant.ID, r.Detail)
		}
	}
	if run.Discarded > 0 {
		fmt.Fprintf(inv.stderr, "go-mutants: pre-filter discarded %s\n", report.Candidates(run.Discarded))
	}
	if len(run.FilterDisabled) > 0 {
		fmt.Fprintf(inv.stderr, "go-mutants: pre-filter disabled for: %s\n", strings.Join(run.FilterDisabled, ", "))
	}
	return report.WriteJSON(inv.stdout, run)
}

func writeReportFiles(inv invocation, opts options, run report.Run) error {
	files := []struct {
		path  string
		write func(io.Writer, htmlreport.Input) error
	}{
		{opts.reportHTML, htmlreport.WriteHTML},
		{opts.reportJSON, htmlreport.WriteSchemaJSON},
	}
	in := htmlreport.Input{Results: run.Results, Sources: map[string][]byte{}, OutputIsGap: run.OutputIsGap}
	for _, r := range run.Results {
		in.Sources[r.Mutant.File] = run.Sources[r.Mutant.Abs]
	}
	for _, f := range files {
		if f.path == "" {
			continue
		}
		var out bytes.Buffer
		if err := f.write(&out, in); err != nil {
			return err
		}
		if err := os.WriteFile(inv.path(f.path), out.Bytes(), 0o644); err != nil {
			return fmt.Errorf("write report: %w", err)
		}
	}
	return nil
}

func readPatches(inv invocation, file string, rules patch.Rules) ([]mutant.Mutant, []patch.Rejection, error) {
	f, err := os.Open(inv.path(file))
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	return patch.Load(f, rules)
}

func writeRejections(inv invocation, file string, rejections []patch.Rejection) {
	for _, r := range rejections {
		fmt.Fprintf(inv.stderr, "go-mutants: %s:%d: patch rejected: %s\n", file, r.Line, r.Reason)
	}
}
