package development

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// The job has ended and its files are here, so an error is final: the check
// has no verdict and only a new one can give it.
func collect(job string, code int, r *Result) (err error) {
	defer func() {
		if err != nil {
			err = fmt.Errorf("%w: %w", errPoolExit, err)
		}
	}()
	out := filepath.Join(job, "out")
	for path, want := range map[string]string{filepath.Join(job, "exit"): strconv.Itoa(code), filepath.Join(out, "check.exit"): strconv.Itoa(code), filepath.Join(out, "inputs.sha256"): r.Inputs} {
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if strings.TrimSpace(string(data)) != strings.TrimSpace(want) {
			return fmt.Errorf("mismatched receipt: %s", path)
		}
	}
	env, err := os.ReadFile(filepath.Join(out, "environment"))
	if err != nil {
		return err
	}
	r.Environment = strings.TrimSpace(string(env))
	if !strings.HasPrefix(r.Environment, filepath.Base(job)+"\n") {
		return errors.New("wrong worker receipt")
	}
	phaseBytes, err := os.ReadFile(filepath.Join(out, "phase"))
	if err != nil {
		return err
	}
	phase := strings.TrimSpace(string(phaseBytes))
	if phase != "build" && phase != "vet" && phase != "test" {
		return errors.New("unknown check phase")
	}
	log, err := os.ReadFile(filepath.Join(out, phase+".log"))
	if err != nil {
		return err
	}
	return summarize(phase, code, string(log), r)
}

// A command exit alone (missing compiler, full disk, killed tool) is
// inconclusive. Require a diagnostic from the failing phase or a named test.
var sourceDiagnostic = regexp.MustCompile(`(?m)^.*\.go:[0-9]+(:[0-9]+)?: .+$`)
var packageDiagnostic = regexp.MustCompile(`^(panic: .+|exit status [1-9][0-9]*)$`)

// Even a named failure is inconclusive when the worker reports a storage
// error. Preserve the full diagnostic in the phase log for investigation.
var storageDiagnostic = regexp.MustCompile(`(?i): (no space left on device|disk quota exceeded)\b`)

func summarize(phase string, code int, log string, r *Result) error {
	r.LastLines = lastLines(log, 20)
	if code != 0 && storageDiagnostic.MatchString(log) {
		return fmt.Errorf("%s: storage error reported; inspect worker log", phase)
	}
	if code != 0 && phase != "test" {
		if diagnostic := sourceDiagnostic.FindString(log); diagnostic != "" {
			r.Outcome = "fail"
			r.Failures = []string{phase + ": " + diagnostic}
			return nil
		}
	}
	if phase != "test" {
		return fmt.Errorf("%s did not complete with a source diagnostic", phase)
	}
	decoder := json.NewDecoder(strings.NewReader(log))
	packages := 0
	// Go interleaves packages. Keep an unnamed diagnostic only until its
	// own package fails, and never count it as a named test. After exit 0
	// there is none to keep: what is left has started and never finished.
	pending := make(map[string]string)
	type printed struct{ pack, text string }
	var output []printed
	failed := map[string]bool{}
	for {
		var e struct{ Action, Package, Test, Output, OutputType string }
		if err := decoder.Decode(&e); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return err
		}
		if e.Output != "" {
			output = append(output, printed{e.Package, e.Output})
		}
		if e.Action == "fail" {
			failed[e.Package] = true
		}
		if e.Action == "build-output" && code != 0 {
			if d := sourceDiagnostic.FindString(e.Output); d != "" {
				r.Failures = append(r.Failures, "test compile: "+d)
			}
		}
		if e.Test == "" {
			switch e.Action {
			case "start":
				if e.Package != "" {
					pending[e.Package] = ""
				}
			case "output":
				prior, active := pending[e.Package]
				if !active || code == 0 {
					continue
				}
				line := strings.TrimSuffix(e.Output, "\n")
				switch {
				case strings.HasPrefix(line, "signal: "), strings.HasPrefix(line, "fork/exec "), strings.HasPrefix(line, "*** Test "):
					delete(pending, e.Package)
				case packageDiagnostic.MatchString(line):
					pending[e.Package] = line
				case prior == "" && e.OutputType == "frame" && strings.HasPrefix(line, "FAIL\t"+e.Package+"\t"):
					// Go omits the exit status if TestMain wrote output.
					pending[e.Package] = "package test failed"
				}
			case "pass", "skip":
				delete(pending, e.Package)
				packages++ // Skipped is one without tests, which a new project begins with.
			case "fail":
				if code == 0 {
					return errors.New("package failed despite successful test exit")
				}
				if d := pending[e.Package]; d != "" {
					r.Failures = append(r.Failures, e.Package+": "+d)
				}
				delete(pending, e.Package)
			}
			continue
		}
		switch e.Action {
		case "pass":
			r.Passed++
		case "fail":
			delete(pending, e.Package)
			r.Failed++
			r.Failures = append(r.Failures, e.Package+"."+e.Test)
		}
	}
	// After a failure only what the failed packages printed is of interest.
	// What the compiler said belongs to no package.
	var text strings.Builder
	for _, p := range output {
		if p.pack == "" || len(failed) == 0 || failed[p.pack] {
			text.WriteString(p.text)
		}
	}
	r.LastLines = lastLines(text.String(), 20)
	switch {
	case code == 0 && packages > 0 && r.Failed == 0 && len(pending) == 0:
		r.Outcome = "pass"
	case code == 1 && len(r.Failures) > 0:
		r.Outcome = "fail"
	default:
		return errors.New("no conclusive Go test result")
	}
	return nil
}
