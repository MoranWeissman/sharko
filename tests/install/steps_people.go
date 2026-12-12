//go:build e2e && install

package install

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/MoranWeissman/sharko/internal/authz"
)

// Sentences the server and the CLI print that no package outside cmd/sharko
// can import. They are copied word for word, and s3words_test.go (no build
// tag, runs in every `go test ./...`) fails when the source or the docs say
// something else, so a change is looked at on purpose.
const (
	mustChangePasswordSentence = "You must pick a new password before Sharko does anything else for you. Log in to the Sharko web page to change it, or run: sharko user passwd"
	userTempPasswordShareLine  = "Share the temporary password with the user. They must pick a new password when they log in."
	expiresInDaysRefusal       = "expires_in_days must be between 1 and 365 — leave it out to get the default of 90 days"
	lastAdminRoleSentence      = `Sharko did not change the role of "admin": it is the only admin who can log in. Make another user an admin first, then try again.`
	lastAdminDeleteSentence    = `Sharko did not delete "admin": it is the only admin who can log in. Make another user an admin first, then try again.`
	tokenCeilingFormat         = "you cannot create a %s token — a token can carry at most your own role, and yours is %s"
)

var (
	tempPassRe = regexp.MustCompile(`(?m)^\s*Temp password:\s+(\S+)\s*$`)
	expiresRe  = regexp.MustCompile(`(?m)^\s*Expires:\s+(\S+)\s*$`)
)

// makeUser makes a user the way an admin does, with the CLI, and returns the
// person with the temporary password. The password is hidden before the
// output reaches any file.
func (s *suite) makeUser(name, role string) (*cliUser, string) {
	s.t.Helper()
	u := s.newCLIUser(name, role)
	out := s.sharkoAsSays(nil, "", time.Minute, "", s.docCmd("cli-user-create", "", "user", name, "role", role),
		"User created:", "  Username:       "+name, "  Role:           "+role, userTempPasswordShareLine)
	m := tempPassRe.FindStringSubmatch(out)
	if m == nil {
		s.t.Fatalf("`sharko user create %s` printed no temporary password:\n%s", name, s.redact(out))
	}
	s.hide(m[1])
	return u, m[1]
}

// firstLogin is the person's first login with the temporary password. Sharko
// says they must pick a new password.
func (s *suite) firstLogin(u *cliUser, temp string) {
	s.t.Helper()
	s.sharkoAsSays(u, "", time.Minute, "", s.docCmd("cli-login", "user", "username", u.name, "password", temp),
		"Logged in as "+u.name+".", loginMustChangeLine)
}

// changePassword is `sharko user passwd`, typed on stdin like a person would.
func (s *suite) changePassword(u *cliUser, current string) {
	s.t.Helper()
	u.pass = "Pw-" + randHex(10)
	s.hide(u.pass)
	s.sharkoAsSays(u, "", time.Minute, current+"\n"+u.pass+"\n"+u.pass+"\n", s.docCmd("cli-user-passwd", ""), userPasswdDoneLine)
}

type loginAnswer struct {
	Token              string `json:"token"`
	MustChangePassword bool   `json:"must_change_password"`
}

// apiLoginAs logs in through the API (a second session of the same person).
func (s *suite) apiLoginAs(user, pass string) (int, loginAnswer) {
	s.t.Helper()
	c := &apiClient{s: s, base: s.sharkoPF.URL(), auth: "Bearer"}
	st, b, err := c.do("POST", "/api/v1/auth/login", map[string]string{"username": user, "password": pass})
	if err != nil {
		s.t.Fatalf("Sharko is not reachable: %v", err)
	}
	var a loginAnswer
	_ = json.Unmarshal(b, &a)
	if a.Token != "" {
		s.hide(a.Token)
	}
	return st, a
}

// apiWith is a client that calls Sharko with this token (a session or a key).
func (s *suite) apiWith(token string) *apiClient {
	return &apiClient{s: s, base: s.sharkoPF.URL(), token: token, auth: "Bearer"}
}

// userRows reads `sharko user list` as the admin and returns one line per user:
// "name role enabled".
func (s *suite) userRows() []string {
	s.t.Helper()
	out := s.sharkoAsSays(nil, "", time.Minute, "", s.docCmd("cli-user-passwd", "list"), "USERNAME", "ROLE", "ENABLED")
	var rows []string
	for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
		f := strings.Fields(l)
		if len(f) == 3 && f[0] != "USERNAME" {
			rows = append(rows, strings.Join(f, " "))
		}
	}
	sort.Strings(rows)
	return rows
}

// tokenRows reads `sharko token list` as the admin and returns one line per
// key: "name role status created expires" (not "last used", which changes).
// The raw output must never hold any key value.
func (s *suite) tokenRows() []string {
	s.t.Helper()
	r := s.sharkoAs(nil, "", time.Minute, "", s.docCmd("cli-token-list", ""))
	if r.Err != nil {
		s.t.Fatalf("`sharko token list` failed: %v\n%s", r.Err, s.redact(r.Out))
	}
	for i, v := range s.secrets {
		if strings.Contains(r.Out, v) {
			s.t.Fatalf("`sharko token list` printed a key or password (hidden secret number %d of this run). It must never print one", i)
		}
	}
	var rows []string
	for _, l := range strings.Split(strings.TrimSpace(r.Out), "\n") {
		f := strings.Fields(l)
		if len(f) >= 5 && f[0] != "NAME" {
			rows = append(rows, strings.Join(f[:5], " "))
		}
	}
	sort.Strings(rows)
	return rows
}

func hasRow(rows []string, prefix string) bool {
	for _, r := range rows {
		if strings.HasPrefix(r, prefix) {
			return true
		}
	}
	return false
}

// makeKey makes an API key with the CLI as the given person (nil = admin) and
// returns it with its config folder written the docs way.
func (s *suite) makeKey(by *cliUser, name, role, days string) (*cliUser, string, string) {
	s.t.Helper()
	out := s.sharkoAsSays(by, "", time.Minute, "", s.docCmd("cli-token-create", "", "name", name, "role", role, "days", days),
		"Token created:", "  Name:    "+name, "  Role:    "+role, "WARNING: This token will not be shown again. Store it securely.")
	m := tokenLineRe.FindStringSubmatch(out)
	if m == nil {
		s.t.Fatalf("`sharko token create` printed no Token: line:\n%s", s.redact(out))
	}
	k := s.newCLIUser(name, role)
	s.writeKeyConfig(k, m[1])
	e := expiresRe.FindStringSubmatch(out)
	expires := ""
	if e != nil {
		expires = e[1]
	}
	return k, m[1], expires
}

// Step 11 of TestInstallClustersAndPeople: users, roles, API keys.
func (s *suite) stepPeople() {
	t := s.t

	// 1. Three users, each with a temporary password.
	ops, opsT := s.makeUser("ops1", "operator")
	view, viewT := s.makeUser("view1", "viewer")
	nochange, ncT := s.makeUser("nochange1", "viewer")
	nochange.pass = ncT

	// 2. Each logs in. Sharko says they must pick a new password, and until
	//    they do a call answers 403 with the code and the sentence.
	s.firstLogin(ops, opsT)
	s.firstLogin(view, viewT)
	s.firstLogin(nochange, ncT)
	st, a := s.apiLoginAs("ops1", opsT)
	if st != 200 || !a.MustChangePassword {
		t.Fatalf("logging in as ops1 with the temporary password should answer 200 with must_change_password, got %d %+v", st, a)
	}
	code, body, err := s.apiWith(a.Token).do("GET", "/api/v1/clusters", nil)
	if err != nil || code != 403 {
		t.Fatalf("before the password change a call should answer 403, got %d (err %v)", code, err)
	}
	var refused struct{ Code, Error string }
	_ = json.Unmarshal(body, &refused)
	if refused.Code != "must_change_password" || refused.Error != mustChangePasswordSentence {
		t.Fatalf("the 403 before a password change should carry code must_change_password and the sentence %q, got: %s", mustChangePasswordSentence, s.redact(tail(string(body), 500)))
	}
	s.changePassword(ops, opsT)
	s.changePassword(view, viewT)

	// 3. What each role can do (the table in operator/security.md).
	head := s.giteaHead()
	s.sharkoAsSays(view, "", time.Minute, "", s.docCmd("cli-list-clusters", ""), "spoke1", "spoke2")
	s.sharkoAsRefused(view, "", 3*time.Minute, s.docCmd("cli-enable-addon-plain", "", "cluster", "spoke1", "addon", ksm),
		refusalFor("addon.enable", authz.RoleViewer))
	s.requireHeadUnchanged(head, "a viewer's enable-addon must change nothing in Git")
	s.sharkoAsSays(ops, "", 2*time.Minute, "", s.docCmd("cli-test-cluster", "", "cluster", "spoke1"), "Reachable: yes")
	s.sharkoAsRefused(ops, "", 3*time.Minute, s.docCmd("cli-remove-cluster", "all", "cluster", "spoke2"),
		refusalFor("cluster.remove", authz.RoleOperator))
	s.requireHeadUnchanged(head, "an operator's remove-cluster must change nothing in Git")
	if rows, raw := s.listClusters(); rows["spoke2"].Name == "" {
		t.Fatalf("spoke2 is gone from list-clusters after an operator's refused remove-cluster:\n%s", raw)
	}
	s.sharkoAsRefused(ops, "", time.Minute, s.docCmd("cli-token-create", "", "name", "ops-admin", "role", "admin", "days", "30"),
		fmt.Sprintf(tokenCeilingFormat, "admin", "operator"))

	// 4. API keys.
	ci, ciKey, expires := s.makeKey(nil, "ci-op", "operator", "30")
	exp, perr := time.Parse(time.RFC3339, expires)
	if perr != nil || exp.Before(time.Now().Add(29*24*time.Hour)) || exp.After(time.Now().Add(31*24*time.Hour)) {
		t.Fatalf("the key ci-op was made for 30 days, but it says it expires %q (parse error: %v)", expires, perr)
	}
	s.sharkoAsSays(ci, "", time.Minute, "", s.docCmd("cli-list-clusters", ""), "spoke1", "spoke2")
	for _, days := range []string{"366", "-1"} {
		s.sharkoAsRefused(nil, "", time.Minute, s.docCmd("cli-token-create", "", "name", "too-long", "role", "operator", "days", days), expiresInDaysRefusal)
	}
	rows := s.tokenRows()
	if !hasRow(rows, "ci-op operator active ") {
		t.Fatalf("`sharko token list` should show ci-op, operator, active. Rows: %v", rows)
	}
	if hasRow(rows, "too-long") || hasRow(rows, "ops-admin") {
		t.Fatalf("a key that was refused is in the list: %v", rows)
	}
	throw, throwKey, _ := s.makeKey(nil, "throwaway", "viewer", "30")
	s.sharkoAsSays(throw, "", time.Minute, "", s.docCmd("cli-list-clusters", ""), "spoke1")
	s.sharkoAsSays(nil, "", time.Minute, "", s.docCmd("cli-token-revoke", "", "name", "throwaway"), `Token "throwaway" revoked.`)
	if code, _, err := s.apiWith(throwKey).do("GET", "/api/v1/clusters", nil); err != nil || code != 401 {
		t.Fatalf("a revoked key should answer 401, got %d (err %v)", code, err)
	}
	s.sharkoAsRefused(throw, "", time.Minute, s.docCmd("cli-list-clusters", ""))
	// A viewer cannot make a key: creating keys is an operator action
	// (operator/security.md). The same refusal is how a viewer learns it.
	s.sharkoAsRefused(view, "", time.Minute, s.docCmd("cli-token-create", "", "name", "view-key", "role", "viewer", "days", "30"),
		refusalFor("token.create", authz.RoleViewer))
	// ops1 makes a key instead, to check later that it stops with its owner.
	opsKey, viewKeyVal, _ := s.makeKey(ops, "view-key", "viewer", "30")
	if code, _, err := s.apiWith(viewKeyVal).do("GET", "/api/v1/clusters", nil); err != nil || code != 200 {
		t.Fatalf("ops1's key should work, got %d (err %v)", code, err)
	}
	_ = opsKey

	// 5. A user who is switched off: login and the user's own key are refused.
	s.sharkoAsSays(nil, "", time.Minute, "", s.docCmd("cli-user-update", "enabled", "user", "view1", "enabled", "false"),
		"User updated:", "  Enabled:   false")
	s.sharkoAsRefused(view, "", time.Minute, s.docCmd("cli-login", "user", "username", "view1", "password", view.pass))
	if st, _ := s.apiLoginAs("view1", view.pass); st == 200 {
		t.Fatalf("a switched-off user logged in through the API")
	}
	s.sharkoAsSays(nil, "", time.Minute, "", s.docCmd("cli-user-update", "enabled", "user", "ops1", "enabled", "false"),
		"User updated:", "  Enabled:   false")
	if code, _, err := s.apiWith(viewKeyVal).do("GET", "/api/v1/clusters", nil); err != nil || (code != 401 && code != 403) {
		t.Fatalf("the key of a switched-off user should be refused (401 or 403), got %d (err %v)", code, err)
	}
	s.sharkoAsSays(nil, "", time.Minute, "", s.docCmd("cli-user-update", "enabled", "user", "ops1", "enabled", "true"),
		"User updated:", "  Enabled:   true")
	s.sharkoAsSays(nil, "", time.Minute, "", s.docCmd("cli-user-update", "enabled", "user", "view1", "enabled", "true"),
		"User updated:", "  Enabled:   true")
	out := s.sharkoAsSays(view, "", time.Minute, "", s.docCmd("cli-login", "user", "username", "view1", "password", view.pass), "Logged in as view1.")
	if strings.Contains(out, loginMustChangeLine) {
		t.Fatalf("view1 already picked a password, but login asks for a new one again")
	}

	// 6. The last admin cannot be demoted or deleted (the fix in #47).
	s.sharkoAsRefused(nil, "", time.Minute, s.docCmd("cli-user-update", "role", "user", "admin", "role", "operator"), "HTTP 409", lastAdminRoleSentence)
	s.sharkoAsRefused(nil, "", time.Minute, s.docCmd("cli-user-delete", "", "user", "admin"), "HTTP 409", lastAdminDeleteSentence)
	if st, _ := s.apiLoginAs("admin", s.adminPass); st != 200 {
		t.Fatalf("admin could not log in after the refused change, status %d", st)
	}
	if rows := s.userRows(); !hasRow(rows, "admin admin true") {
		t.Fatalf("`sharko user list` should still show `admin admin true`, rows: %v", rows)
	}
	d := s.d()
	d.users["ci-op"], d.users["throwaway"] = ci, throw
	d.keyVals = map[string]string{"ci-op": ciKey, "throwaway": throwKey, "view-key": viewKeyVal}
}
