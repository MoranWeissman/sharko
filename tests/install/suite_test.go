//go:build e2e && install

package install

import (
	"testing"
	"time"
)

// TestInstallAndUse is the whole story of a new user, in order. A step that
// fails stops the test: every later step needs the one before it.
func TestInstallAndUse(t *testing.T) {
	s, o := newSuite(t, suiteOpts{Spokes: 2, NameCode: "def"})
	x := s.v.GitWaitExtra
	steps := append(s.coreSteps(),
		stepDef{10, "Add 3 catalog add-ons (2 and the quickstart one)", 4*time.Minute + x, s.stepCatalog},
		stepDef{11, "Turn the add-ons on", 10*time.Minute + 2*x, s.stepEnable},
		stepDef{12, "Turn off and remove, nothing left", 12*time.Minute + 2*x, s.stepRemove},
	)
	// A variant adds its own last step. The default adds the user check of
	// "Check your install" (docs/site/getting-started/check-your-install.md),
	// so the page is tested in every release, not only in the gitops-ns leg.
	if s.v.isDefault() {
		steps = append(steps, stepDef{13, "Check your install, the docs way", 12 * time.Minute, s.userCheck})
	} else {
		steps = append(steps, stepDef{13, "Variant checks (" + s.v.Name + ")", s.variantStepLimit(), s.stepVariantChecks})
	}
	runSteps(s, o, steps)
}

// TestInstallChangeAddons carries on from two registered clusters: change an
// add-on's values by editing files in Git, then move it up and down between
// versions. It has its own three kind clusters, so a failure here never spoils
// another test.
func TestInstallChangeAddons(t *testing.T) {
	s, o := newSuite(t, suiteOpts{Spokes: 2, NameCode: "def", DefaultOnly: "the S3 steps edit files in the Gitea repo and are not namespace or version specific; one run of them in the default variant is enough"})
	steps := append(s.coreSteps(),
		stepDef{10, "kube-state-metrics on both clusters", 8 * time.Minute, s.stepKsmBoth},
		stepDef{11, "Gitea webhook to ArgoCD, the docs way", time.Minute, s.stepWebhook},
		stepDef{12, "Change values by editing files in Git", 7 * time.Minute, s.stepValuesInGit},
		stepDef{13, "Upgrade and downgrade", 8 * time.Minute, s.stepUpgradeDowngrade},
		stepDef{14, "Turn off and remove, nothing left", 6 * time.Minute, s.stepChangeAddonsEnd},
	)
	runSteps(s, o, steps)
}

// TestInstallClustersAndPeople carries on from two registered clusters: users,
// roles and API keys, a restart of Sharko, removing a cluster, and adopting a
// cluster that ArgoCD already has.
func TestInstallClustersAndPeople(t *testing.T) {
	s, o := newSuite(t, suiteOpts{Spokes: 2, NameCode: "def", DefaultOnly: "the people, restart, remove-cluster and adopt steps are not namespace or version specific, and the restart step costs time; one run of them in the default variant is enough"})
	steps := append(s.coreSteps(),
		stepDef{10, "kube-state-metrics on both clusters", 8 * time.Minute, s.stepKsmBoth},
		stepDef{11, "Users, roles and API keys", 4 * time.Minute, s.stepPeople},
		stepDef{12, "Restart Sharko, nothing is lost", 4 * time.Minute, s.stepRestart},
		stepDef{13, "Remove a cluster", 5 * time.Minute, s.stepRemoveCluster},
		stepDef{14, "Adopt a cluster ArgoCD already has", 6 * time.Minute, s.stepAdopt},
		stepDef{15, "Turn off and remove, nothing left", 6 * time.Minute, s.stepPeopleEnd},
	)
	runSteps(s, o, steps)
}
