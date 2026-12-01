package api

// PRE-AUTH-1: `sharko reset-admin` writes the admin's new password into the
// auth Secret without going through the server. The server never noticed,
// so every login the admin already had went on working for up to 24 hours,
// including one made by whoever knew the old password. The server now reads
// the Secret again every so often and logs that user out everywhere.

import (
	"context"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/MoranWeissman/sharko/internal/auth"
	"github.com/MoranWeissman/sharko/internal/logging"
)

// preauth1ResetAdminOutside does what `sharko reset-admin` does to the auth
// Secret: a new hash and the "must pick a new password" mark.
func preauth1ResetAdminOutside(t *testing.T, cs *fake.Clientset, newPassword string) {
	t.Helper()
	ctx := context.Background()
	sec, err := cs.CoreV1().Secrets(lo24SecretNS).Get(ctx, "sharko", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("reading the auth Secret: %v", err)
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(newPassword), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	sec.Data["admin.password"] = hash
	sec.Data[auth.MustChangePasswordKey("admin")] = []byte("true")
	if _, err := cs.CoreV1().Secrets(lo24SecretNS).Update(ctx, sec, metav1.UpdateOptions{}); err != nil {
		t.Fatalf("writing the auth Secret: %v", err)
	}
}

func preauth1FastWatch(t *testing.T) {
	t.Helper()
	old := outsidePasswordCheckEvery
	outsidePasswordCheckEvery = 20 * time.Millisecond
	t.Cleanup(func() { outsidePasswordCheckEvery = old })
}

func TestPREAUTH1_ResetAdminLogsTheAdminOutEverywhere(t *testing.T) {
	const want = "a password was changed outside Sharko (for example by sharko reset-admin), so Sharko logged that user out everywhere"
	if OutsidePasswordChangeLog != want {
		t.Fatalf("the log line is %q, want %q", OutsidePasswordChangeLog, want)
	}

	srv, h, cs, first := lo24FirstStartServer(t)
	lo24ChangeFirstPassword(t, h, first)
	tokA, _ := lo24Login(t, h, "admin", "my-own-new-password")
	tokB, _ := lo24Login(t, h, "admin", "my-own-new-password")
	preauth1FastWatch(t)

	// The watcher ends the logins first and writes the log line after, on
	// its own goroutine. So the test waits for both. It used to stop
	// waiting the moment the logins ended and read the log before the
	// line was written, which failed now and then when the machine was busy.
	sink := &logSink{}
	prev := slog.Default()
	t.Cleanup(func() { slog.SetDefault(prev) })
	slog.SetDefault(slog.New(logging.NewHandler(sink, slog.LevelDebug)))
	ctx, cancel := context.WithCancel(context.Background())
	srv.WatchOutsidePasswordChanges(ctx)
	preauth1ResetAdminOutside(t, cs, "reset-admin-made-password")
	deadline := time.Now().Add(5 * time.Second)
	for (isValidSession(tokA) || isValidSession(tokB) || !strings.Contains(sink.String(), want)) && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	logs := sink.String()
	if isValidSession(tokA) || isValidSession(tokB) {
		t.Fatal("after sharko reset-admin the admin's old logins still work")
	}
	// Three logins: the one that changed the first password, and A and B.
	// Other tests may have left admin logins behind, so at least three.
	m := regexp.MustCompile(`"logins_ended":(\d+)`).FindStringSubmatch(logs)
	if !strings.Contains(logs, want) || m == nil {
		t.Fatalf("the log does not say the admin was logged out everywhere:\n%s", logs)
	}
	if n, _ := strconv.Atoi(m[1]); n < 3 {
		t.Errorf("the log says %d logins ended, want at least 3", n)
	}
	if strings.Contains(logs, "reset-admin-made-password") {
		t.Error("the log carries the new password")
	}

	// The old login is refused by the API too, and the new password works.
	if rw := walkCCall(t, h, tokA, http.MethodGet, "/api/v1/users/me", nil); rw.Code != http.StatusUnauthorized {
		t.Errorf("GET /users/me with the old login: %d, want 401", rw.Code)
	}
	if _, mustChange := lo24Login(t, h, "admin", "reset-admin-made-password"); !mustChange {
		t.Error("after reset-admin the admin is not asked for a new password")
	}
}

func TestPREAUTH1_OwnPasswordChangeKeepsThatLogin(t *testing.T) {
	// The other half of the pair: a change made through the server is not
	// an outside change, so the login that made it stays.
	srv, h, _, first := lo24FirstStartServer(t)
	token, _ := lo24Login(t, h, "admin", first)
	preauth1FastWatch(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	srv.WatchOutsidePasswordChanges(ctx)

	rw := walkCCall(t, h, token, http.MethodPost, "/api/v1/auth/update-password",
		map[string]string{"current_password": first, "new_password": "my-own-new-password"})
	if rw.Code != http.StatusOK {
		t.Fatalf("update-password: %d %s", rw.Code, rw.Body.String())
	}
	time.Sleep(200 * time.Millisecond) // ten reads of the Secret
	if !isValidSession(token) {
		t.Fatal("the admin changed their own password and the watch logged that login out")
	}
}
