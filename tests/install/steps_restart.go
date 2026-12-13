//go:build e2e && install

package install

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/MoranWeissman/sharko/tests/e2e/harness"
)

// survival is what Sharko holds that must come through a restart (and, in the
// upgrade story S4, through `helm upgrade` and `helm rollback`): who the users
// are, the API keys, the connection, the clusters, the add-on pods, and Git.
type survival struct {
	users, tokens []string
	connect       string
	clusters      []string
	head          string
	uids          map[string][]string
}

func (s *suite) connectListText() string {
	return s.sharkoAsSays(nil, "", time.Minute, "", s.docCmd("cli-connect-list", ""), "NAME", "main")
}

func (s *suite) clusterRows() []string {
	rows, _ := s.listClusters()
	var out []string
	for _, r := range rows {
		out = append(out, fmt.Sprintf("%s|%s|%d", r.Name, r.Status, r.Addons))
	}
	sort.Strings(out)
	return out
}

// takeSnapshot reads everything checkSurvived compares. It needs a logged-in
// admin and a repo with kube-state-metrics on both spokes.
func (s *suite) takeSnapshot() survival {
	s.t.Helper()
	sv := survival{
		users:    s.userRows(),
		tokens:   s.tokenRows(),
		connect:  strings.TrimSpace(s.connectListText()),
		clusters: s.clusterRows(),
		head:     s.giteaHead(),
		uids:     map[string][]string{},
	}
	for _, c := range []harness.KindCluster{s.spoke1, s.spoke2} {
		sv.uids[c.Name] = s.ksmUIDs(c)
	}
	return sv
}

// checkSurvived compares what Sharko holds now with an earlier snapshot. It is
// kept in one function so that S4 can call it after `helm upgrade` and after
// `helm rollback`. Call it with the admin logged in again.
func (s *suite) checkSurvived(before survival) {
	t := s.t
	t.Helper()
	same := func(what string, a, b []string) {
		if strings.Join(a, "\n") != strings.Join(b, "\n") {
			t.Fatalf("%s are not the same after the restart.\nbefore:\n  %s\nnow:\n  %s", what, strings.Join(a, "\n  "), strings.Join(b, "\n  "))
		}
	}
	same("The users", before.users, s.userRows())
	same("The API keys", before.tokens, s.tokenRows())
	if now := strings.TrimSpace(s.connectListText()); now != before.connect {
		t.Fatalf("The connection list is not the same after the restart.\nbefore:\n%s\nnow:\n%s", before.connect, now)
	}
	same("The clusters", before.clusters, s.clusterRows())
	s.waitAppsGood(2*time.Minute, ksm+"-spoke1", ksm+"-spoke2")
	for _, c := range []harness.KindCluster{s.spoke1, s.spoke2} {
		now := s.ksmUIDs(c)
		if strings.Join(now, ",") != strings.Join(before.uids[c.Name], ",") {
			t.Fatalf("The %s pods on %s were restarted by the Sharko restart, but they must not be.\nbefore: %v\nnow:    %v", ksm, c.Name, before.uids[c.Name], now)
		}
	}
	s.requireHeadUnchanged(before.head, "a Sharko restart must not write to Git")
}

var (
	connectGitOK    = regexp.MustCompile(`(?m)^\s*Git:\s+ok`)
	connectArgocdOK = regexp.MustCompile(`(?m)^\s*ArgoCD:\s+ok`)
)

// Step 12 of TestInstallClustersAndPeople: restart Sharko and check that
// nothing was lost. The pod is deleted the way a node drain would delete it.
func (s *suite) stepRestart() {
	t := s.t
	d := s.d()
	before := s.takeSnapshot()
	oldSession := s.api.token
	pods, err := s.sharkoPods()
	must(t, err)
	if len(pods) != 1 {
		t.Fatalf("expected one Sharko pod before the restart, found %d", len(pods))
	}
	oldPod := pods[0].Name

	s.kubectlOK(s.hub, "delete", "pod", "-n", sharkoNS, "-l", "app.kubernetes.io/name=sharko,app.kubernetes.io/instance=sharko")
	var newPod string
	s.waitFor(2*time.Minute, "a new Sharko pod is Ready", func() string {
		ps, err := s.sharkoPods()
		if err != nil {
			return err.Error()
		}
		for _, p := range ps {
			if p.Name != oldPod && p.Phase == "Running" && p.Ready {
				newPod = p.Name
				return ""
			}
		}
		return fmt.Sprintf("pods: %+v", ps)
	})
	s.waitFor(2*time.Minute, "GET /api/v1/health says healthy with the same version", func() string {
		var h struct{ Status, Version string }
		s.api.token = ""
		code, b, err := s.api.do("GET", "/api/v1/health", nil)
		if err != nil || code != 200 {
			return fmt.Sprintf("status %d err %v", code, err)
		}
		if e := jsonInto(b, &h); e != nil {
			return e.Error()
		}
		if h.Status != "healthy" || h.Version != s.version {
			return fmt.Sprintf("status %q version %q, wanted healthy %q", h.Status, h.Version, s.version)
		}
		return ""
	})
	ready := time.Now()

	// A pod restart signs everyone out (operator/security.md).
	if code, _, err := s.apiWith(oldSession).do("GET", "/api/v1/clusters", nil); err != nil || code != 401 {
		t.Fatalf("the session from before the restart should answer 401, got %d (err %v)", code, err)
	}
	s.sharkoAsRefused(nil, "", time.Minute, s.docCmd("cli-list-clusters", ""))
	// The same password as before works again, and Sharko does not ask for a new one.
	out := s.sharkoAsSays(nil, "", time.Minute, "", s.docCmd("cli-login", "", "password", s.adminPass), "Logged in as admin.")
	if strings.Contains(out, loginMustChangeLine) {
		t.Fatalf("admin picked a password in step 8, but after the restart login asks for a new one")
	}
	s.loginAPI(s.adminPass)
	// The first generated password stays dead, and its Secret has not come back.
	if st, _ := s.apiLoginAs("admin", s.oldPass); st != 401 {
		t.Fatalf("the first generated password should answer 401 after the restart, got %d", st)
	}
	if r := s.kubectl(s.hub, "get", "secret", "sharko-initial-admin-secret", "-n", sharkoNS, "-o", "name"); r.Err == nil || !strings.Contains(r.Out, "NotFound") {
		t.Fatalf("sharko-initial-admin-secret should stay deleted, but kubectl said: %v %s", r.Err, tail(r.Out, 200))
	}

	// Keys, users and the user who never changed the password.
	s.sharkoAsSays(d.users["ci-op"], "", time.Minute, "", s.docCmd("cli-list-clusters", ""), "spoke1", "spoke2")
	if code, _, err := s.apiWith(d.keyVals["throwaway"]).do("GET", "/api/v1/clusters", nil); err != nil || code != 401 {
		t.Fatalf("the revoked key throwaway should still answer 401, got %d (err %v)", code, err)
	}
	if st, _ := s.apiLoginAs("view1", d.users["view1"].pass); st != 200 {
		t.Fatalf("view1 could not log in after the restart, status %d", st)
	}
	st, a := s.apiLoginAs("nochange1", d.users["nochange1"].pass)
	if st != 200 || !a.MustChangePassword {
		t.Fatalf("nochange1 never changed the password, so login should still say it must: %d %+v", st, a)
	}
	code, body, err := s.apiWith(a.Token).do("GET", "/api/v1/clusters", nil)
	if err != nil || code != 403 || !strings.Contains(string(body), "must_change_password") {
		t.Fatalf("Sharko remembers across a restart that nochange1 must pick a password: want 403 with must_change_password, got %d %s", code, tail(string(body), 300))
	}

	// The connection still works: both parts say ok (the two lines of #47).
	cl := s.connectListText()
	if !regexp.MustCompile(`(?m)^main\s.*\bactive\b`).MatchString(cl) {
		t.Fatalf("`sharko connect list` should show main as active:\n%s", cl)
	}
	ct := s.sharkoAs(nil, "", time.Minute, "", s.docCmd("cli-connect-test", ""))
	if ct.Err != nil || !connectGitOK.MatchString(ct.Out) || !connectArgocdOK.MatchString(ct.Out) {
		t.Fatalf("`sharko connect test` should say ok for Git and for ArgoCD:\n%s (err %v)", s.redact(ct.Out), ct.Err)
	}
	s.waitFor(2*time.Minute, "list-clusters shows both clusters Successful with ADDONS 1", func() string {
		rows, raw := s.listClusters()
		for _, n := range []string{"spoke1", "spoke2"} {
			if rows[n].Status != "Successful" || rows[n].Addons != 1 {
				return fmt.Sprintf("%s: %+v\n%s", n, rows[n], raw)
			}
		}
		return ""
	})

	// A restart must not write to Git: look again a minute after Sharko was Ready.
	if wait := time.Minute - time.Since(ready); wait > 0 {
		time.Sleep(wait)
	}
	s.checkSurvived(before)
	t.Logf("Sharko pod %s was replaced by %s and nothing was lost", oldPod, newPod)
}
