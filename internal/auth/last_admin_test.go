package auth

// last_admin_test.go — Sharko refuses a delete, switch-off or role change
// that leaves no enabled admin, so nobody could log in to manage it. The
// check runs on the user list read for the write, in Kubernetes mode and in
// local mode. The refusal sentences are pinned word for word.

import (
	"context"
	"fmt"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const (
	wantLastAdminDelete  = `Sharko did not delete "admin": it is the only admin who can log in. Make another user an admin first, then try again.`
	wantLastAdminDisable = `Sharko did not switch off "admin": it is the only admin who can log in. Make another user an admin first, then try again.`
	wantLastAdminRole    = `Sharko did not change the role of "admin": it is the only admin who can log in. Make another user an admin first, then try again.`
)

func TestLastAdminSentences_ExactText(t *testing.T) {
	cases := map[string]string{
		fmt.Sprintf(LastAdminDeleteSentence, "admin"):  wantLastAdminDelete,
		fmt.Sprintf(LastAdminDisableSentence, "admin"): wantLastAdminDisable,
		fmt.Sprintf(LastAdminRoleSentence, "admin"):    wantLastAdminRole,
	}
	for got, want := range cases {
		if got != want {
			t.Errorf("sentence changed:\n got %q\nwant %q", got, want)
		}
	}
}

func lastAdminServer(t *testing.T, accounts string) (*rvServer, *Store) {
	t.Helper()
	srv := newRVServer(t, accounts, map[string][]byte{
		"admin.password": []byte("admin-hash"),
		"dana.password":  []byte("dana-hash"),
		"erin.password":  []byte("erin-hash"),
	})
	st := srv.store()
	if err := st.reload(); err != nil {
		t.Fatalf("reload: %v", err)
	}
	return srv, st
}

const (
	onlyAdmin = "admin:\n  enabled: true\n  role: admin\n" +
		"dana:\n  enabled: true\n  role: operator\n"
	secondAdminOn = onlyAdmin + "erin:\n  enabled: true\n  role: admin\n"
	// A switched-off admin cannot log in, so it does not count.
	secondAdminOff = onlyAdmin + "erin:\n  enabled: false\n  role: admin\n"
)

func lastAdminChanges() map[string]struct {
	run  func(st *Store) error
	want string
} {
	f := false
	return map[string]struct {
		run  func(st *Store) error
		want string
	}{
		"delete":    {func(st *Store) error { return st.DeleteUser("admin") }, wantLastAdminDelete},
		"switchoff": {func(st *Store) error { return st.UpdateUserFields("admin", &f, "") }, wantLastAdminDisable},
		"demote":    {func(st *Store) error { return st.UpdateUserFields("admin", nil, "viewer") }, wantLastAdminRole},
	}
}

func TestLastAdminK8s_Refused(t *testing.T) {
	for _, accounts := range []string{onlyAdmin, secondAdminOff} {
		for name, c := range lastAdminChanges() {
			t.Run(name, func(t *testing.T) {
				srv, st := lastAdminServer(t, accounts)
				before := srv.accounts(t)
				beforeSecret := srv.secretData(t)
				err := c.run(st)
				if err == nil {
					t.Fatal("the last admin was taken away")
				}
				if !IsLastAdminError(err) || !IsInputError(err) {
					t.Errorf("want the last-admin refusal, got %T %v", err, err)
				}
				if err.Error() != c.want {
					t.Errorf("sentence:\n got %q\nwant %q", err.Error(), c.want)
				}
				if got := srv.accounts(t); got != before {
					t.Errorf("the user list changed: %q", got)
				}
				if got := srv.secretData(t); len(got) != len(beforeSecret) {
					t.Errorf("the Secret changed: %d keys, was %d", len(got), len(beforeSecret))
				}
				if u := st.GetUser("admin"); u == nil || !u.Enabled || u.Role != "admin" {
					t.Errorf("memory changed: %+v", u)
				}
			})
		}
	}
}

func TestLastAdminK8s_AllowedWithAnotherEnabledAdmin(t *testing.T) {
	for name, c := range lastAdminChanges() {
		t.Run(name, func(t *testing.T) {
			_, st := lastAdminServer(t, secondAdminOn)
			if err := c.run(st); err != nil {
				t.Fatalf("refused although erin is an enabled admin: %v", err)
			}
		})
	}
}

func TestLastAdminK8s_OtherUsersStillChange(t *testing.T) {
	_, st := lastAdminServer(t, onlyAdmin)
	if err := st.UpdateUserFields("dana", nil, "viewer"); err != nil {
		t.Fatalf("changing a non-admin was refused: %v", err)
	}
	if err := st.DeleteUser("dana"); err != nil {
		t.Fatalf("deleting a non-admin was refused: %v", err)
	}
}

// The list read for the write is what counts, not memory: erin was
// switched off by another writer after our last read.
func TestLastAdminK8s_FreshListWins(t *testing.T) {
	srv, st := lastAdminServer(t, secondAdminOn)
	cm, err := srv.cs.CoreV1().ConfigMaps(rvNS).Get(context.Background(), rvCM, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	cm.Data["accounts"] = secondAdminOff
	if _, err := srv.cs.CoreV1().ConfigMaps(rvNS).Update(context.Background(), cm, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	for name, c := range lastAdminChanges() {
		if err := c.run(st); !IsLastAdminError(err) {
			t.Errorf("%s: memory still had erin as an admin, and the change went through: %v", name, err)
		}
	}
	if err := st.CheckNotLastAdmin("admin"); !IsLastAdminError(err) || err.Error() != wantLastAdminDelete {
		t.Errorf("CheckNotLastAdmin read memory, not the list: %v", err)
	}
}

func TestCheckNotLastAdmin(t *testing.T) {
	_, st := lastAdminServer(t, onlyAdmin)
	if err := st.CheckNotLastAdmin("admin"); err == nil || err.Error() != wantLastAdminDelete {
		t.Errorf("want the delete refusal, got %v", err)
	}
	if err := st.CheckNotLastAdmin("dana"); err != nil {
		t.Errorf("dana is not an admin: %v", err)
	}
	_, st = lastAdminServer(t, secondAdminOn)
	if err := st.CheckNotLastAdmin("admin"); err != nil {
		t.Errorf("erin is an enabled admin: %v", err)
	}
}

func localLastAdminStore(accounts map[string]*UserAccount) *Store {
	return &Store{
		mode:       ModeLocal,
		users:      accounts,
		passHash:   map[string]string{},
		userTokens: map[string]string{},
		tokens:     map[string]*APIToken{},
	}
}

func TestLastAdminLocal(t *testing.T) {
	for name, c := range lastAdminChanges() {
		t.Run(name+"/refused", func(t *testing.T) {
			st := localLastAdminStore(map[string]*UserAccount{
				"admin": {Username: "admin", Enabled: true, Role: "admin"},
				"erin":  {Username: "erin", Enabled: false, Role: "admin"},
			})
			err := c.run(st)
			if err == nil || err.Error() != c.want || !IsLastAdminError(err) {
				t.Fatalf("want %q, got %v", c.want, err)
			}
			if u := st.GetUser("admin"); u == nil || !u.Enabled || u.Role != "admin" {
				t.Errorf("the admin changed: %+v", u)
			}
			if err := st.CheckNotLastAdmin("admin"); err == nil || err.Error() != wantLastAdminDelete {
				t.Errorf("CheckNotLastAdmin: %v", err)
			}
		})
		t.Run(name+"/allowed", func(t *testing.T) {
			st := localLastAdminStore(map[string]*UserAccount{
				"admin": {Username: "admin", Enabled: true, Role: "admin"},
				"erin":  {Username: "erin", Enabled: true, Role: "admin"},
			})
			if err := c.run(st); err != nil {
				t.Fatalf("refused with a second enabled admin: %v", err)
			}
		})
	}
}
