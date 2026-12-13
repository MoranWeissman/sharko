//go:build e2e && install

package install

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The kind clusters' pod logs are copied after saveDiagnostics. They hold the
// first admin password Sharko prints. cleanFolder must hide it, also when the
// run failed before it ever read that password.
func TestCleanFolderHidesBootstrapPassword(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "kind-export", "0.log")
	if err := os.MkdirAll(filepath.Dir(log), 0o755); err != nil {
		t.Fatal(err)
	}
	const pw = "Zq8xLm2PqRtWv9Ab"
	body := "2026-12-12T17:30:11Z stdout F === BOOTSTRAP ADMIN CREDENTIAL ===\n" +
		"2026-12-12T17:30:11Z stdout F username: admin\n" +
		"2026-12-12T17:30:11Z stdout F password: " + pw + "\n" +
		"2026-12-12T17:30:11Z stdout F This is the only time this credential will be shown.\n"
	if err := os.WriteFile(log, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(dir, "notes.txt")
	if err := os.WriteFile(other, []byte("password: keepme-12345\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := &suite{}
	s.cleanFolder(dir)
	got, _ := os.ReadFile(log)
	if strings.Contains(string(got), pw) || !strings.Contains(string(got), "password: [hidden]") || !strings.Contains(string(got), "username: admin") {
		t.Fatalf("the bootstrap password is still in the log, or the log was damaged:\n%s", got)
	}
	if o, _ := os.ReadFile(other); !strings.Contains(string(o), "keepme-12345") {
		t.Fatalf("a password line outside the bootstrap block was changed:\n%s", o)
	}
}
