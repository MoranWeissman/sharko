package install

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

// This file has no build tag, so its tests run in every `go test ./...`.

type pwStep struct {
	Title string   `json:"title"`
	Error *pwError `json:"error"`
	Steps []pwStep `json:"steps"`
}

type pwError struct {
	Message string `json:"message"`
}

type pwResult struct {
	Status string   `json:"status"`
	Error  *pwError `json:"error"`
	Steps  []pwStep `json:"steps"`
}

type pwSuite struct {
	Specs []struct {
		Title string `json:"title"`
		Tests []struct {
			Results []pwResult `json:"results"`
		} `json:"tests"`
	} `json:"specs"`
	Suites []pwSuite `json:"suites"`
}

type pwReport struct {
	Suites []pwSuite `json:"suites"`
	Errors []pwError `json:"errors"`
}

func deepestFailedStep(steps []pwStep) (string, string) {
	for _, st := range steps {
		if st.Error == nil {
			continue
		}
		if t, m := deepestFailedStep(st.Steps); t != "" {
			return t, m
		}
		return st.Title, st.Error.Message
	}
	return "", ""
}

func walkSuites(ss []pwSuite, fn func(r pwResult)) {
	for _, s := range ss {
		for _, sp := range s.Specs {
			for _, tc := range sp.Tests {
				for _, r := range tc.Results {
					fn(r)
				}
			}
		}
		walkSuites(s.Suites, fn)
	}
}

// ReadWizardReport reads Playwright's JSON report. When the test passed it
// returns ok=true. When it failed it returns the title of the wizard step that
// broke (W1 .. W9) and Playwright's own error text, so the Go log says what
// broke without opening the trace. A report with no result at all is an error:
// it means the browser test never ran.
func ReadWizardReport(data []byte) (ok bool, failedStep, message string, err error) {
	var r pwReport
	if err := json.Unmarshal(data, &r); err != nil {
		return false, "", "", fmt.Errorf("the Playwright report is not JSON: %v", err)
	}
	results := 0
	walkSuites(r.Suites, func(res pwResult) {
		results++
		if res.Status == "passed" || failedStep != "" || message != "" {
			return // a passed result, or the first failure is already taken
		}
		failedStep, message = deepestFailedStep(res.Steps)
		if message == "" && res.Error != nil {
			message = res.Error.Message
		}
		if message == "" {
			message = "the test ended with status " + res.Status
		}
	})
	if results == 0 {
		msg := "the report has no test result"
		if len(r.Errors) > 0 {
			msg += ": " + r.Errors[0].Message
		}
		return false, "", "", fmt.Errorf("%s. The browser test did not run", msg)
	}
	return failedStep == "" && message == "", failedStep, message, nil
}

// CleanTraceZip rewrites a Playwright trace with every text entry run through
// redact, and replaces the file. A trace keeps every request and the page as
// it was, so it holds what was typed into the wizard. On any error the zip is
// left as it was and the caller must delete it.
func CleanTraceZip(path string, redact func(string) string) error {
	zr, err := zip.OpenReader(path)
	if err != nil {
		return err
	}
	defer zr.Close()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			return err
		}
		data, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			return err
		}
		if utf8.Valid(data) && !bytes.Contains(data, []byte{0}) {
			data = []byte(redact(string(data)))
		}
		w, err := zw.Create(f.Name)
		if err != nil {
			return err
		}
		if _, err := w.Write(data); err != nil {
			return err
		}
	}
	if err := zw.Close(); err != nil {
		return err
	}
	tmp := path + ".clean"
	if err := os.WriteFile(tmp, buf.Bytes(), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// CleanWizardOutput cleans every trace under dir. A trace that cannot be
// cleaned is deleted, so that only the screenshots stay. Plain text files
// (the report, the log) are redacted in place. It returns the names of the
// traces it had to delete.
func CleanWizardOutput(dir string, redact func(string) string) (deleted []string, err error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	err = filepath.Walk(dir, func(p string, info os.FileInfo, werr error) error {
		if werr != nil || info.IsDir() || !info.Mode().IsRegular() {
			return nil // a link is never followed
		}
		rel, rerr := filepath.Rel(dir, p)
		if rerr != nil {
			return nil
		}
		switch {
		case strings.HasSuffix(p, ".zip"):
			if cerr := CleanTraceZip(p, redact); cerr != nil {
				_ = root.Remove(rel)
				_ = root.Remove(rel + ".clean")
				deleted = append(deleted, p)
			}
		case strings.HasSuffix(p, ".json") || strings.HasSuffix(p, ".txt") || strings.HasSuffix(p, ".log") || strings.HasSuffix(p, ".md"):
			if b, rerr := root.ReadFile(rel); rerr == nil {
				_ = root.WriteFile(rel, []byte(redact(string(b))), info.Mode().Perm())
			}
		}
		return nil
	})
	return deleted, err
}
