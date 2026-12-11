package main

// reset_admin_account_test.go — reset-admin also puts "admin" back in the
// user list as a switched-on admin. A login needs that, so before this fix
// the printed password never worked once the admin had been deleted,
// switched off or demoted. A real auth.Store on the same fake cluster proves
// the new password logs in, and every other user is kept.

import (
	"context"
	"strings"
	"testing"

	"github.com/MoranWeissman/sharko/internal/auth"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

const resetAdminOtherUsers = "dana:\n  enabled: false\n  role: operator\n" +
	"erin:\n  enabled: true\n  role: viewer\n"

func usersCM(accounts string) *corev1.ConfigMap {
	return &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: testSecretName + "-users", Namespace: testNS},
		Data:       map[string]string{"accounts": accounts},
	}
}

func TestAdminRestoredSentence_ExactText(t *testing.T) {
	want := "The admin account was missing, switched off or not an admin. It is back as an admin that can log in."
	if auth.AdminRestoredSentence != want {
		t.Errorf("got %q, want %q", auth.AdminRestoredSentence, want)
	}
}

func TestRunResetAdmin_RestoresTheAdminAccount(t *testing.T) {
	t.Setenv(envWriteInitialAdminSecret, "false")
	cases := map[string]struct {
		cm          *corev1.ConfigMap
		wantRestore bool
		keepOthers  bool
	}{
		"admin deleted":      {usersCM(resetAdminOtherUsers), true, true},
		"admin switched off": {usersCM("admin:\n  enabled: false\n  role: admin\n" + resetAdminOtherUsers), true, true},
		"admin demoted":      {usersCM("admin:\n  enabled: true\n  role: viewer\n" + resetAdminOtherUsers), true, true},
		"user list missing":  {nil, true, false},
		"admin already fine": {usersCM("admin:\n  enabled: true\n  role: admin\n" + resetAdminOtherUsers), false, true},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			cs := fake.NewSimpleClientset(newSharkoSecret())
			if c.cm != nil {
				if _, err := cs.CoreV1().ConfigMaps(testNS).Create(context.Background(), c.cm, metav1.CreateOptions{}); err != nil {
					t.Fatal(err)
				}
			}
			result, err := runResetAdmin(context.Background(), cs, testNS, testSecretName)
			if err != nil {
				t.Fatalf("runResetAdmin: %v", err)
			}
			if result.RestoredAdminAccount != c.wantRestore {
				t.Errorf("RestoredAdminAccount = %v, want %v", result.RestoredAdminAccount, c.wantRestore)
			}

			st := auth.NewStore()
			st.SetClientForTest(cs, testNS, testSecretName)
			if !st.ValidateCredentials("admin", result.NewPassword) {
				t.Fatal("the password reset-admin printed does not log in")
			}
			if u := st.GetUser("admin"); u == nil || !u.Enabled || u.Role != "admin" {
				t.Errorf("admin is not an enabled admin: %+v", u)
			}
			if c.keepOthers {
				dana, erin := st.GetUser("dana"), st.GetUser("erin")
				if dana == nil || dana.Enabled || dana.Role != "operator" {
					t.Errorf("dana changed: %+v", dana)
				}
				if erin == nil || !erin.Enabled || erin.Role != "viewer" {
					t.Errorf("erin changed: %+v", erin)
				}
			}
		})
	}
}

// A user list that cannot be read is never written over, and the password
// is not changed either: the reset stops before anything changes.
func TestRunResetAdmin_BrokenUserListStopsBeforeAnyChange(t *testing.T) {
	t.Setenv(envWriteInitialAdminSecret, "false")
	broken := "  : : not yaml ["
	cs := fake.NewSimpleClientset(newSharkoSecret(), usersCM(broken))
	_, err := runResetAdmin(context.Background(), cs, testNS, testSecretName)
	if err == nil || !strings.HasPrefix(err.Error(), "could not put the admin account back in the user list: ") {
		t.Fatalf("want the user list error, got %v", err)
	}
	cm, _ := cs.CoreV1().ConfigMaps(testNS).Get(context.Background(), testSecretName+"-users", metav1.GetOptions{})
	if cm.Data["accounts"] != broken {
		t.Errorf("the broken user list was written over: %q", cm.Data["accounts"])
	}
	sec, _ := cs.CoreV1().Secrets(testNS).Get(context.Background(), testSecretName, metav1.GetOptions{})
	if string(sec.Data["admin.password"]) != "$2a$10$staleHashFromBefore" {
		t.Error("the password was changed although the reset stopped")
	}
}

func TestResetDefaultSecretName(t *testing.T) {
	cases := []struct{ auth, chart, want string }{
		{"", "", "sharko-auth"},
		{"", "my-rel", "my-rel-auth"},
		{"my-rel-auth", "my-rel", "my-rel-auth"},
		{"custom-store", "", "custom-store"},
	}
	for _, c := range cases {
		t.Setenv("SHARKO_AUTH_SECRET_NAME", c.auth)
		t.Setenv("SHARKO_SECRET_NAME", c.chart)
		if got := resetDefaultSecretName(); got != c.want {
			t.Errorf("auth=%q chart=%q: got %q, want %q", c.auth, c.chart, got, c.want)
		}
	}
}
