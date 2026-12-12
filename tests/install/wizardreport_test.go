package install

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const reportPassed = `{"suites":[{"specs":[{"title":"x","tests":[{"results":[{"status":"passed","steps":[{"title":"W1 log in"}]}]}]}]}]}`

const reportFailed = `{"suites":[{"suites":[{"specs":[{"title":"x","tests":[{"results":[{"status":"failed",
 "error":{"message":"whole test error"},
 "steps":[{"title":"W1 log in"},{"title":"W7 retry","error":{"message":"outer"},"steps":[{"title":"expect visible","error":{"message":"Repository set up successfully. not found"}}]}]}]}]}]}]}]}`

func TestReadWizardReport(t *testing.T) {
	ok, step, msg, err := ReadWizardReport([]byte(reportPassed))
	if err != nil || !ok || step != "" || msg != "" {
		t.Fatalf("passed report: %v %q %q %v", ok, step, msg, err)
	}
	ok, step, msg, err = ReadWizardReport([]byte(reportFailed))
	if err != nil || ok || step != "expect visible" || !strings.Contains(msg, "Repository set up successfully. not found") {
		t.Fatalf("failed report: %v %q %q %v", ok, step, msg, err)
	}
	if _, _, _, err := ReadWizardReport([]byte(`{"suites":[],"errors":[{"message":"no browser"}]}`)); err == nil || !strings.Contains(err.Error(), "no browser") {
		t.Fatalf("an empty report must be an error that carries the reason, got %v", err)
	}
	if _, _, _, err := ReadWizardReport([]byte("not json")); err == nil {
		t.Fatal("not JSON must be an error")
	}
}

func makeZip(t *testing.T, path string, files map[string][]byte) {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for n, b := range files {
		w, _ := zw.Create(n)
		_, _ = w.Write(b)
	}
	_ = zw.Close()
	if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
}

func zipText(t *testing.T, path string) map[string][]byte {
	t.Helper()
	zr, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	out := map[string][]byte{}
	for _, f := range zr.File {
		rc, _ := f.Open()
		var b bytes.Buffer
		_, _ = b.ReadFrom(rc)
		_ = rc.Close()
		out[f.Name] = b.Bytes()
	}
	return out
}

func TestCleanTraceZipRemovesSecretsAndKeepsImages(t *testing.T) {
	const secret = "Secret-Pw-123456"
	dir := t.TempDir()
	p := filepath.Join(dir, "trace.zip")
	png := []byte{0x89, 'P', 'N', 'G', 0, 1, 2, 0xff, 0xfe}
	makeZip(t, p, map[string][]byte{
		"0-trace.trace":   []byte(`{"type":"fill","value":"` + secret + `"}`),
		"0-trace.network": []byte(`POST /login {"password":"` + secret + `"}`),
		"resources/a.png": png,
	})
	redact := func(s string) string { return strings.ReplaceAll(s, secret, "[hidden]") }
	if err := CleanTraceZip(p, redact); err != nil {
		t.Fatal(err)
	}
	got := zipText(t, p)
	for n, b := range got {
		if bytes.Contains(b, []byte(secret)) {
			t.Errorf("%s still holds the secret", n)
		}
	}
	if !bytes.Equal(got["resources/a.png"], png) {
		t.Error("an image entry must be kept byte for byte")
	}
	if !strings.Contains(string(got["0-trace.trace"]), "[hidden]") {
		t.Error("the secret must be replaced by [hidden]")
	}
}

func TestCleanWizardOutputDeletesATraceItCannotClean(t *testing.T) {
	dir := t.TempDir()
	bad := filepath.Join(dir, "artifacts", "bad", "trace.zip")
	_ = os.MkdirAll(filepath.Dir(bad), 0o755)
	_ = os.WriteFile(bad, []byte("this is not a zip, and it may hold a password"), 0o600)
	shot := filepath.Join(dir, "screenshots", "w1.png")
	_ = os.MkdirAll(filepath.Dir(shot), 0o755)
	_ = os.WriteFile(shot, []byte{1, 2, 3}, 0o600)
	rep := filepath.Join(dir, "report.json")
	_ = os.WriteFile(rep, []byte(`{"m":"pw=Secret-Pw-123456"}`), 0o600)
	deleted, err := CleanWizardOutput(dir, func(s string) string { return strings.ReplaceAll(s, "Secret-Pw-123456", "[hidden]") })
	if err != nil || len(deleted) != 1 {
		t.Fatalf("deleted=%v err=%v", deleted, err)
	}
	if _, err := os.Stat(bad); err == nil {
		t.Error("the trace that cannot be cleaned must be deleted")
	}
	if _, err := os.Stat(shot); err != nil {
		t.Error("the screenshots stay")
	}
	if b, _ := os.ReadFile(rep); strings.Contains(string(b), "Secret-Pw") {
		t.Error("the report must be redacted")
	}
}
