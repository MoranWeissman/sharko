package takeover

import (
	"strings"
	"testing"

	"github.com/MoranWeissman/sharko/internal/appsets"
)

// LO-93: the adopt door runs the same checks as the take-over door, but a
// person adopting a cluster must read about adopting it. Before this the
// adopt window told them to "acknowledge this warning and approve the
// takeover".

// adoptWordsReports builds one input per finding text that used to name the
// takeover, and returns the whole report text for each.
func adoptWordsReports(action Action) map[string]Report {
	withAction := func(in Inputs) Inputs { in.Action = action; return in }

	notFound := withAction(Inputs{Cluster: "prod-eu"})

	unclaimed := withAction(cleanInputs())
	unclaimed.Applications = []string{"prod-eu-datadog"}
	// An ApplicationSet Sharko could not parse counts as one that picks
	// this cluster and deletes on the way out: a warning.
	unclaimed.ApplicationSets = []appsets.ApplicationSetInfo{{Name: "legacy-addons"}}

	rival := withAction(cleanInputs())
	rival.ManagedBy = "terraform"

	hard := withAction(cleanInputs())
	hard.ForeignOwnerFound = true
	hard.ForeignOwnerConfidence = "hard"
	hard.ForeignOwnerAppName = "cluster-secrets"

	cannotRead := withAction(cleanInputs())
	cannotRead.RegisteredClustersError = "the Git host did not answer"

	already := withAction(cleanInputs())
	already.ManagedBy = "sharko"
	already.AlreadyTakenOver = true
	already.RegisteredClusters = []string{"prod-eu"}

	return map[string]Report{
		"not found":    Preflight(notFound),
		"unclaimed":    Preflight(unclaimed),
		"rival":        Preflight(rival),
		"hard owner":   Preflight(hard),
		"cannot read":  Preflight(cannotRead),
		"already done": Preflight(already),
	}
}

func reportText(r Report) string {
	parts := []string{r.Summary}
	for _, f := range r.Findings {
		parts = append(parts, f.Title, f.Detail, f.WhatItMeans, f.WhatToDo)
	}
	return strings.Join(parts, "\n")
}

func TestPreflight_Adopt_NeverSpeaksOfATakeover(t *testing.T) {
	for name, r := range adoptWordsReports(ActionAdopt) {
		text := strings.ToLower(reportText(r))
		for _, banned := range []string{"takeover", "take over", "taking over", "taken over"} {
			if strings.Contains(text, banned) {
				t.Errorf("%s: the adopt report says %q:\n%s", name, banned, reportText(r))
			}
		}
	}
}

func TestPreflight_Adopt_ExactSentences(t *testing.T) {
	reports := adoptWordsReports(ActionAdopt)

	unclaimed := findingByID(t, reports["unclaimed"], FindingSecretOwner)
	if want := "Check for yourself that nothing else manages this cluster's connection — Terraform, a script, another team's tooling. When you are sure, acknowledge this warning and adopt the cluster."; unclaimed.WhatToDo != want {
		t.Errorf("unclaimed what-to-do:\n got: %q\nwant: %q", unclaimed.WhatToDo, want)
	}
	if want := "prod-eu can be adopted, but there are 2 things to read and agree to first."; reports["unclaimed"].Summary != want {
		t.Errorf("unclaimed summary:\n got: %q\nwant: %q", reports["unclaimed"].Summary, want)
	}
	apps := findingByID(t, reports["unclaimed"], FindingApplications)
	if want := "This is the full list of what would be affected if this cluster ever stopped matching the ApplicationSets that created them. The adopt itself does not touch any of them."; apps.WhatItMeans != want {
		t.Errorf("applications what-it-means:\n got: %q\nwant: %q", apps.WhatItMeans, want)
	}
	if want := "Read the list and make sure you recognise everything on it. If something here is business-critical, adopt it during a quiet window."; apps.WhatToDo != want {
		t.Errorf("applications what-to-do:\n got: %q\nwant: %q", apps.WhatToDo, want)
	}
	sets := findingByID(t, reports["unclaimed"], FindingAppSetSafety)
	if !strings.HasPrefix(sets.WhatItMeans, "Adopting does not change any labels by itself, so nothing is deleted today.") {
		t.Errorf("appset what-it-means: %q", sets.WhatItMeans)
	}

	notFound := findingByID(t, reports["not found"], FindingSecretOwner)
	if want := "There is nothing to adopt. Adopting means becoming the owner of a connection that already exists — this cluster does not have one."; notFound.WhatItMeans != want {
		t.Errorf("not-found what-it-means:\n got: %q\nwant: %q", notFound.WhatItMeans, want)
	}
	if want := "If this cluster is new to ArgoCD, register it with Sharko instead of adopting it. If you expected it to be here, check you have the cluster name exactly right."; notFound.WhatToDo != want {
		t.Errorf("not-found what-to-do:\n got: %q\nwant: %q", notFound.WhatToDo, want)
	}
	if want := "prod-eu is not ready to adopt yet: 1 thing to fix first."; reports["not found"].Summary != want {
		t.Errorf("not-found summary:\n got: %q\nwant: %q", reports["not found"].Summary, want)
	}

	rival := findingByID(t, reports["rival"], FindingSecretOwner)
	if !strings.HasSuffix(rival.WhatToDo, "— and you adopt the cluster from there.") {
		t.Errorf("rival what-to-do: %q", rival.WhatToDo)
	}
	if !strings.HasSuffix(rival.WhatItMeans, "— and that undoes the adopt.") {
		t.Errorf("rival what-it-means: %q", rival.WhatItMeans)
	}

	if want := "prod-eu is ready to adopt — every check came back clean."; reports["already done"].Summary != want {
		t.Errorf("already-done summary:\n got: %q\nwant: %q", reports["already done"].Summary, want)
	}
}

// The take-over door keeps its own words: the zero Action is take over.
func TestPreflight_TakeOver_KeepsItsWords(t *testing.T) {
	reports := adoptWordsReports(ActionTakeOver)
	unclaimed := findingByID(t, reports["unclaimed"], FindingSecretOwner)
	if !strings.HasSuffix(unclaimed.WhatToDo, "When you are sure, acknowledge this warning and approve the takeover.") {
		t.Errorf("take-over what-to-do: %q", unclaimed.WhatToDo)
	}
	if want := "prod-eu can be taken over, but there are 2 things to read and agree to first."; reports["unclaimed"].Summary != want {
		t.Errorf("take-over summary:\n got: %q\nwant: %q", reports["unclaimed"].Summary, want)
	}
}
