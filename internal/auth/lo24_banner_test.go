package auth

// lo24_banner_test.go — the start-up block that shows the first admin
// password must say what happens to it (LO-24). Sharko asks for a new
// password at the first login and then deletes sharko-initial-admin-secret,
// so the old "Retrieve later via" line was only true until the first change.

import (
	"context"
	"io"
	"os"
	"strings"
	"testing"
)

// captureStdout runs fn with os.Stdout sent to a pipe, and returns what fn
// printed. No test in this package runs in parallel, so swapping os.Stdout
// is safe here.
func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	prev := os.Stdout
	os.Stdout = w
	done := make(chan string)
	go func() {
		b, _ := io.ReadAll(r)
		done <- string(b)
	}()
	func() {
		defer func() { os.Stdout = prev }()
		fn()
	}()
	_ = w.Close()
	out := <-done
	_ = r.Close()
	return out
}

const (
	wantNewPasswordLine = "Sharko asks for a new password at the first login.\n"
	wantSecretLine      = "Until then, the password is also in the Secret sharko-initial-admin-secret: kubectl -n " + testBootstrapNS + " get secret sharko-initial-admin-secret -o jsonpath='{.data.password}' | base64 -d\n"
	oldRetrieveLine     = "Retrieve later via"
)

func TestBootstrapBlockSaysThePasswordIsOnlyForTheFirstLogin(t *testing.T) {
	for _, tc := range []struct {
		name       string
		writeEnv   string
		wantSecret bool
	}{
		{name: "Secret kept", writeEnv: "", wantSecret: true},
		{name: "Secret turned off", writeEnv: "false", wantSecret: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(EnvBootstrapAdminPassword, "")
			t.Setenv(EnvWriteInitialAdminSecret, tc.writeEnv)
			s := newBootstrapStore(t, map[string][]byte{
				"admin.password":        []byte("$2a$10$fakebcrypt"),
				"admin.initialPassword": []byte("synthetic-banner-pw-01"),
			})
			_, restore := captureSlog(t)
			defer restore()

			out := captureStdout(t, s.MaybeLogBootstrapCredential)
			checkFirstPasswordBlock(t, out, "=== BOOTSTRAP ADMIN CREDENTIAL ===\n", "=== END BOOTSTRAP ADMIN CREDENTIAL ===\n", tc.wantSecret)
		})
	}
}

func TestInitialAdminBlockSaysThePasswordIsOnlyForTheFirstLogin(t *testing.T) {
	for _, tc := range []struct {
		name       string
		writeEnv   string
		wantSecret bool
	}{
		{name: "Secret kept", writeEnv: "", wantSecret: true},
		{name: "Secret turned off", writeEnv: "false", wantSecret: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(EnvBootstrapAdminPassword, "")
			t.Setenv(EnvWriteInitialAdminSecret, tc.writeEnv)
			s := newEmptyK8sStore(t)
			buf, restore := captureSlog(t)
			defer restore()

			var created bool
			var err error
			out := captureStdout(t, func() { created, err = s.EnsureInitialAdmin(context.Background()) })
			if err != nil || !created {
				t.Fatalf("EnsureInitialAdmin = %v, %v", created, err)
			}
			checkFirstPasswordBlock(t, out, "=== INITIAL ADMIN CREDENTIAL (GENERATED) ===\n", "=== END INITIAL ADMIN CREDENTIAL ===\n", tc.wantSecret)

			const wantLog = "no users were configured, so Sharko created an admin user — the password was printed once above, and Sharko asks for a new one at the first login"
			if !strings.Contains(buf.String(), wantLog) {
				t.Errorf("the log line does not say %q:\n%s", wantLog, buf.String())
			}
			if strings.Contains(buf.String(), "is stored in the "+InitialAdminSecretName+" Secret") {
				t.Errorf("the log line still says the password stays in the Secret:\n%s", buf.String())
			}
		})
	}
}

// checkFirstPasswordBlock pins the lines inside the start-up block, in order.
func checkFirstPasswordBlock(t *testing.T, out, start, end string, wantSecret bool) {
	t.Helper()
	i, j := strings.Index(out, start), strings.Index(out, end)
	if i < 0 || j < i {
		t.Fatalf("no start-up block in stdout:\n%s", out)
	}
	block := out[i:j]
	want := wantNewPasswordLine
	if wantSecret {
		want += wantSecretLine
	}
	if !strings.HasSuffix(block, want) {
		t.Errorf("the block does not end with\n%s\ngot:\n%s", want, block)
	}
	if !wantSecret && strings.Contains(block, InitialAdminSecretName) {
		t.Errorf("the block points at %s although the install turned it off:\n%s", InitialAdminSecretName, block)
	}
	if strings.Contains(out, oldRetrieveLine) || strings.Contains(out, "kubectl -n <ns>") {
		t.Errorf("the block still has the old line:\n%s", out)
	}
}
