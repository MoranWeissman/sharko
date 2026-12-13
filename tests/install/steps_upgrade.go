//go:build e2e && install

package install

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/MoranWeissman/sharko/internal/authz"
	"github.com/MoranWeissman/sharko/internal/orchestrator"
	"github.com/MoranWeissman/sharko/tests/install/docsteps"
)

// refusalFor is the 403 sentence the server gives a person whose role is too
// low for an action. The role the action needs is read from the same table the
// server uses (internal/authz), so the sentence cannot drift from it.
func refusalFor(action string, have authz.Role) string {
	return fmt.Sprintf("action '%s' requires role '%s', you have '%s'", action, authz.ActionRequirements[action], have)
}

func (s *suite) catalogRepoURL(addon string) string {
	s.t.Helper()
	var f struct {
		Addons map[string]struct {
			RepoURL string `yaml:"repoURL"`
		} `yaml:"addons"`
	}
	if err := yaml.Unmarshal([]byte(s.giteaFileText("catalog.yaml")), &f); err != nil {
		s.t.Fatalf("catalog.yaml in Git is not valid YAML: %v", err)
	}
	return f.Addons[addon].RepoURL
}

var tokenLineRe = regexp.MustCompile(`(?m)^\s*Token:\s+(\S+)\s*$`)

// Step 13 of TestInstallChangeAddons: upgrade and downgrade, run by the
// operator's API key. That proves an operator key does real work and not only
// reads. Each upgrade opens a pull request that auto-merges.
func (s *suite) stepUpgradeDowngrade() {
	t := s.t
	tag := s.d().runTag

	// The people: an operator who makes a key, and a viewer.
	ops, opsTemp := s.makeUser("ops1", "operator")
	s.firstLogin(ops, opsTemp)
	s.changePassword(ops, opsTemp)
	view, viewTemp := s.makeUser("view1", "viewer")
	s.firstLogin(view, viewTemp)
	s.changePassword(view, viewTemp)
	out := s.sharkoAsSays(ops, "", time.Minute, "", s.docCmd("cli-token-create", "", "name", "ops-key", "role", "operator", "days", "30"),
		"Token created:", "  Name:    ops-key", "  Role:    operator")
	m := tokenLineRe.FindStringSubmatch(out)
	if m == nil {
		t.Fatalf("`sharko token create` printed no Token: line:\n%s", s.redact(out))
	}
	opsKey := s.newCLIUser("ops-key", "operator")
	s.writeKeyConfig(opsKey, m[1])
	// The key works.
	s.sharkoAsSays(opsKey, "", time.Minute, "", s.docCmd("cli-list-clusters", ""), "spoke1", "spoke2")

	upgrade := func(pick, version, cluster string) docsteps.Bound {
		kv := []string{"addon", ksm, "version", version}
		if cluster != "" {
			kv = append(kv, "cluster", cluster)
		}
		return s.docCmd("cli-upgrade-addon", pick, kv...)
	}

	// 1. A version that does not exist. Nothing changes.
	head := s.giteaHead()
	prs := len(s.giteaPRs())
	repoURL := s.catalogRepoURL(ksm)
	if repoURL == "" {
		t.Fatalf("catalog.yaml in Git has no repoURL for %s", ksm)
	}
	s.sharkoAsRefused(opsKey, "", 3*time.Minute, upgrade("all", "99.0.0", ""), orchestrator.ChartVersionNotFoundMessage(ksm, "99.0.0", repoURL))
	s.requireHeadUnchanged(head, "a version that does not exist must change nothing")
	s.requirePRCount(prs, "a version that does not exist must open no pull request")

	// 2. A viewer is refused with the server's 403 sentence.
	s.sharkoAsRefused(view, "", 3*time.Minute, upgrade("all", ksmB, ""), refusalFor("addon.update-catalog", authz.RoleViewer))
	s.requireHeadUnchanged(head, "a viewer's upgrade must change nothing")
	s.requirePRCount(prs, "a viewer's upgrade must open no pull request")

	// 3. --dry-run for spoke2 prints the files it would change and writes nothing.
	s.sharkoAsSays(opsKey, "", 3*time.Minute, "", upgrade("dry-run", ksmC, "spoke2"),
		fmt.Sprintf("Dry-run: previewing upgrade of %s to %s on cluster spoke2...", ksm, ksmC), "cluster-addons/spoke2.yaml")
	s.requireHeadUnchanged(head, "--dry-run must change nothing")
	s.requirePRCount(prs, "--dry-run must open no pull request")

	// 4. One cluster up. The catalog and spoke1 stay.
	s.snapUIDs()
	s.sharkoAsSays(opsKey, "", 5*time.Minute, "", upgrade("cluster", ksmC, "spoke2"),
		fmt.Sprintf("Upgrading addon %s to %s on cluster spoke2... done", ksm, ksmC))
	s.mergedPRWithTitle(fmt.Sprintf("upgrade addon %s to %s on clusters spoke2", ksm, ksmC))
	head = s.giteaHead()
	if v := s.catalogVersion(ksm); v != ksmA {
		t.Fatalf("an upgrade for one cluster must leave catalog.yaml alone. It says %s for %s, wanted %s", v, ksm, ksmA)
	}
	if pin, _ := s.clusterPin("spoke2", ksm); pin != ksmC {
		t.Fatalf("cluster-addons/spoke2.yaml should pin %s at %s, but the pin is %q", ksm, ksmC, pin)
	}
	s.waitAppsAtCommit(5*time.Minute, head, ksmC, ksm+"-spoke2")
	s.waitKsm(5*time.Minute, s.spoke2, ksmWant{Chart: ksmC, Replicas: 1, Annotation: tag})
	s.requireKsm(s.spoke1, ksmWant{Chart: ksmA, Replicas: 2, Annotation: tag}, "spoke1 must not move when only spoke2 is upgraded")
	s.requireSameUIDs(s.spoke1, "an upgrade of spoke2 must not touch spoke1")

	// 5. All clusters up, with spoke2 already newer: spoke2 is left, and the
	//    CLI names it. A setting the user changed stays.
	b := upgrade("all", ksmB, "")
	s.sharkoAsSays(opsKey, "", 5*time.Minute, "", b,
		fmt.Sprintf("Upgrading addon %s to %s on all clusters... done", ksm, ksmB),
		"Warning: "+orchestrator.ClustersKeptAheadWarning(ksm, ksmB, []string{"spoke2 (" + ksmC + ")"}))
	s.mergedPRWithTitle(fmt.Sprintf("upgrade addon %s to %s on all clusters", ksm, ksmB))
	head = s.giteaHead()
	if v := s.catalogVersion(ksm); v != ksmB {
		t.Fatalf("after an upgrade for all clusters catalog.yaml should say %s for %s, but it says %s", ksmB, ksm, v)
	}
	s.waitAppsAtCommit(5*time.Minute, head, ksmB, ksm+"-spoke1")
	s.waitKsm(5*time.Minute, s.spoke1, ksmWant{Chart: ksmB, Replicas: 2, Annotation: tag}) // "A setting you changed stays"
	if g := s.giteaFileText(globalValuesPath); !strings.Contains(g, "sharko-install-check: \""+tag+"\"") {
		t.Fatalf("%s lost the user's annotation line after the upgrade:\n%s", globalValuesPath, tail(g, 800))
	}
	s.requireKsm(s.spoke2, ksmWant{Chart: ksmC, Replicas: 1, Annotation: tag}, "spoke2 was newer than the target and must stay on "+ksmC+". The CLI said: "+ksmB)
	if pin, _ := s.clusterPin("spoke2", ksm); pin != ksmC {
		t.Fatalf("spoke2 was left as it is, so its pin should still be %s, but it is %q", ksmC, pin)
	}

	// 6. One cluster down. Going down needs --allow-downgrade, because the
	//    suite has no terminal to type DOWNGRADE in.
	s.sharkoAsSays(opsKey, "", 5*time.Minute, "", upgrade("down-cluster", ksmA, "spoke2"),
		fmt.Sprintf("Upgrading addon %s to %s on cluster spoke2... done", ksm, ksmA))
	s.mergedPRWithTitle(fmt.Sprintf("downgrade addon %s to %s on clusters spoke2", ksm, ksmA))
	head = s.giteaHead()
	s.waitAppsAtCommit(5*time.Minute, head, ksmA, ksm+"-spoke2")
	s.waitKsm(5*time.Minute, s.spoke2, ksmWant{Chart: ksmA, Replicas: 1, Annotation: tag})

	// 7. All clusters down. A cluster that had its own version goes back to
	//    following the catalog, so spoke2 has no pin left.
	s.sharkoAsSays(opsKey, "", 5*time.Minute, "", upgrade("down-all", ksmA, ""),
		fmt.Sprintf("Upgrading addon %s to %s on all clusters... done", ksm, ksmA))
	s.mergedPRWithTitle(fmt.Sprintf("downgrade addon %s to %s on all clusters", ksm, ksmA))
	head = s.giteaHead()
	if v := s.catalogVersion(ksm); v != ksmA {
		t.Fatalf("after a downgrade for all clusters catalog.yaml should say %s for %s, but it says %s", ksmA, ksm, v)
	}
	if pin, listed := s.clusterPin("spoke2", ksm); pin != "" {
		t.Fatalf("cluster-addons/spoke2.yaml should have no version pin for %s after an upgrade for all clusters (listed=%v), but it pins %s", ksm, listed, pin)
	}
	s.waitAppsAtCommit(5*time.Minute, head, ksmA, ksm+"-spoke1", ksm+"-spoke2")
	s.waitKsm(5*time.Minute, s.spoke1, ksmWant{Chart: ksmA, Replicas: 2, Annotation: tag})
	s.waitKsm(5*time.Minute, s.spoke2, ksmWant{Chart: ksmA, Replicas: 1, Annotation: tag})

	// 8. Clear the override (delete the file, as the docs say). spoke1 is back to 1 replica.
	sha := s.giteaRemove(clusterValuesPath("spoke1"), "Remove the override of spoke1 ("+tag+")")
	s.waitAppsAtCommit(4*time.Minute, sha, ksmA, ksm+"-spoke1")
	s.waitKsm(4*time.Minute, s.spoke1, ksmWant{Chart: ksmA, Replicas: 1, Annotation: tag})
}

// Step 14 of TestInstallChangeAddons: turn off and remove, nothing left.
func (s *suite) stepChangeAddonsEnd() {
	s.stepKsmOffAndGone("spoke1", "spoke2")
}
