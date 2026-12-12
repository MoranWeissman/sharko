//go:build e2e && install

package install

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/MoranWeissman/sharko/internal/credsafe"
)

func clusterValuesPath(cluster string) string {
	return "values/clusters/" + cluster + "/" + ksm + ".yaml"
}

const globalValuesPath = "values/global/" + ksm + ".yaml"

// Step 11 of TestInstallChangeAddons: the Gitea webhook to ArgoCD, the way
// operator/gitea-provider.md ("A webhook from Gitea to ArgoCD") describes it.
// Without it a hand edit waits for ArgoCD's 3-minute poll, which would cost
// this test about 10 minutes. This is setup, so it may retry.
func (s *suite) stepWebhook() {
	s.retrySetup(2, "Gitea webhook to ArgoCD", s.giteaMakeWebhook)
	s.d().hookOK = true
}

// Step 12: change values the documented way (user-guide/values-editing.md,
// "Changing values: edit the file in Git"). Each edit is a commit on main
// through the Gitea API, as a user's push.
func (s *suite) stepValuesInGit() {
	t := s.t
	tag := s.d().runTag

	// 1. Check the file first, as the docs' step 3 says: write the change in a
	//    clone and run `sharko validate-config values/` there. It passes.
	file1 := clusterValuesPath("spoke1")
	clone := s.giteaClone("values-1")
	cur := readIfThere(filepath.Join(clone, file1))
	override := withTrailingNewline(cur) + "replicas: 2\n"
	must(t, os.MkdirAll(filepath.Dir(filepath.Join(clone, file1)), 0o755))
	must(t, os.WriteFile(filepath.Join(clone, file1), []byte(override), 0o644))
	s.sharkoAsSays(nil, clone, time.Minute, "", s.docCmd("values-validate-config", ""))

	// 2. A per-cluster override for spoke1, pushed. The first edit of the test
	//    proves the webhook: ArgoCD must see the commit within 60 s.
	sha := s.giteaPush(file1, override, "Set replicas to 2 on spoke1 ("+tag+")")
	pushed := time.Now()
	for {
		a, _, err := s.argoAppDetail(ksm + "-spoke1")
		if err == nil && a.atCommit(sha) {
			break
		}
		if time.Since(pushed) > 60*time.Second {
			t.Fatalf("The Gitea webhook from operator/gitea-provider.md did not reach ArgoCD within 60 s. Commit %s is in Git, but the application %s-spoke1 has not seen it (section: \"A webhook from Gitea to ArgoCD\"). Last read: %v (err %v)",
				short(sha), ksm, a, err)
		}
		time.Sleep(2 * time.Second)
	}
	s.waitAppsAtCommit(4*time.Minute, sha, "", ksm+"-spoke1")
	s.waitKsm(4*time.Minute, s.spoke1, ksmWant{Chart: ksmA, Replicas: 2})
	dep2, err := s.ksmDeploy(s.spoke2)
	must(t, err)
	if dep2.Replicas != 1 {
		t.Fatalf("an override for one cluster touches only that cluster: spoke2 should still have 1 replica, but %s has %d", dep2.Name, dep2.Replicas)
	}

	// 3. A global change: the generated `podAnnotations: {}` line becomes a
	//    real annotation. It reaches pods on both spokes, and spoke1 keeps its
	//    override from step 2.
	global := s.giteaFileText(globalValuesPath)
	lineRe := regexp.MustCompile(`(?m)^podAnnotations:[ \t]*\{\}[ \t]*$`)
	if !lineRe.MatchString(global) {
		t.Fatalf("%s in Git has no line `podAnnotations: {}` at the start of a line, but the chart's own values.yaml has one and Sharko copies it. Read the file and edit the line that is there.\n%s", globalValuesPath, tail(global, 600))
	}
	global = lineRe.ReplaceAllLiteralString(global, "podAnnotations:\n  sharko-install-check: \""+tag+"\"")
	sha = s.giteaPush(globalValuesPath, global, "Add the pod annotation sharko-install-check ("+tag+")")
	s.waitAppsAtCommit(4*time.Minute, sha, "", ksm+"-spoke1", ksm+"-spoke2")
	s.waitKsm(4*time.Minute, s.spoke1, ksmWant{Chart: ksmA, Replicas: 2, Annotation: tag})
	s.waitKsm(4*time.Minute, s.spoke2, ksmWant{Chart: ksmA, Replicas: 1, Annotation: tag})

	// 4. The wrong shape, caught before a push: in a clone only, wrap the
	//    per-cluster file under `kube-state-metrics:`. validate-config fails
	//    with the docs' sentences. Nothing is pushed.
	head := s.giteaHead()
	clone = s.giteaClone("values-4")
	path := filepath.Join(clone, file1)
	good := readIfThere(path)
	var wrapped strings.Builder
	wrapped.WriteString(ksm + ":\n")
	for _, l := range strings.Split(strings.TrimRight(good, "\n"), "\n") {
		if strings.TrimSpace(l) == "" {
			wrapped.WriteString("\n")
		} else {
			wrapped.WriteString("  " + l + "\n")
		}
	}
	must(t, os.WriteFile(path, []byte(wrapped.String()), 0o644))
	s.sharkoAsRefused(nil, clone, time.Minute, s.docCmd("values-validate-config", ""),
		fmt.Sprintf("none of the settings in this file take effect: they are all inside a block named %q", ksm+":"),
		fmt.Sprintf("Move the settings out of the %q block so they start at the left edge of the file.", ksm+":"))
	must(t, os.WriteFile(path, []byte(good), 0o644))
	s.sharkoAsSays(nil, clone, time.Minute, "", s.docCmd("values-validate-config", ""))
	s.requireHeadUnchanged(head, "validate-config only reads the clone, nothing should be pushed")

	// 5. Broken YAML pushed (the docs promise what happens): ArgoCD reports a
	//    comparison error, the add-on's pods keep running as they were, and
	//    Sharko says so in one sentence of its own, without the repo address.
	file2 := clusterValuesPath("spoke2")
	hadFile2, _, _, _ := s.giteaGet(file2)
	orig2 := ""
	if hadFile2 {
		orig2 = s.giteaFileText(file2)
	}
	s.snapUIDs()
	sha = s.giteaPush(file2, "replicas: [1, 2\nthis is: not: valid: yaml: at all\n", "Break the values file of spoke2 on purpose ("+tag+")")
	s.waitFor(4*time.Minute, "ArgoCD shows a ComparisonError on "+ksm+"-spoke2", func() string {
		a, found, err := s.argoAppDetail(ksm + "-spoke2")
		if err != nil || !found {
			return fmt.Sprintf("read failed (found=%v): %v", found, err)
		}
		if _, ok := a.Conditions["ComparisonError"]; !ok {
			return "no ComparisonError yet: " + a.String()
		}
		return ""
	})
	s.requireSameUIDs(s.spoke2, "ArgoCD could not read the values file")
	s.requireKsm(s.spoke2, ksmWant{Chart: ksmA, Replicas: 1, Annotation: tag}, "a values file that cannot be read must keep the add-on's pods running as they were")
	s.waitFor(3*time.Minute, "Sharko shows "+ksm+" on spoke2 in error with its own sentence", func() string {
		return s.brokenAddonProblem(ksm + "-spoke2")
	})
	// Put the file back as it was.
	if hadFile2 {
		sha = s.giteaPush(file2, orig2, "Put the values file of spoke2 back ("+tag+")")
	} else {
		sha = s.giteaRemove(file2, "Remove the values file of spoke2 again ("+tag+")")
	}
	s.waitAppsAtCommit(4*time.Minute, sha, "", ksm+"-spoke2")
	s.waitKsm(3*time.Minute, s.spoke2, ksmWant{Chart: ksmA, Replicas: 1, Annotation: tag})
}

// brokenAddonProblem reads the add-on page's answer and says what is wrong
// with it, or "" when the deployment of the named application is shown as
// failing, with Sharko's own sentence and no repository address.
func (s *suite) brokenAddonProblem(app string) string {
	var body []byte
	st, b, err := s.api.do("GET", "/api/v1/addons/"+ksm, nil)
	body = b
	if err != nil || st != 200 {
		return fmt.Sprintf("GET /api/v1/addons/%s answered %d (err %v)", ksm, st, err)
	}
	var doc any
	if err := json.Unmarshal(body, &doc); err != nil {
		return "the answer is not JSON: " + err.Error()
	}
	obj := findObject(doc, "application_name", app)
	if obj == nil {
		return "the answer has no deployment for " + app
	}
	raw, _ := json.Marshal(obj)
	if strings.Contains(string(raw), "gitea.gitea.svc") {
		s.t.Fatalf("Sharko repeated the repository address in the add-on page: %s", s.redact(string(raw)))
	}
	if obj["status"] == "healthy" {
		return fmt.Sprintf("the page still shows %s as healthy: %s", app, raw)
	}
	if obj["reason"] != credsafe.ArgocdReasonComparison {
		return fmt.Sprintf("the page shows no reason, or another one: %s", raw)
	}
	return ""
}

// findObject walks decoded JSON and returns the first object that has key == value.
func findObject(v any, key, value string) map[string]any {
	switch x := v.(type) {
	case map[string]any:
		if s, ok := x[key].(string); ok && s == value {
			return x
		}
		for _, c := range x {
			if o := findObject(c, key, value); o != nil {
				return o
			}
		}
	case []any:
		for _, c := range x {
			if o := findObject(c, key, value); o != nil {
				return o
			}
		}
	}
	return nil
}

func readIfThere(p string) string {
	b, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	return string(b)
}

func withTrailingNewline(s string) string {
	if s == "" || strings.HasSuffix(s, "\n") {
		return s
	}
	return s + "\n"
}
