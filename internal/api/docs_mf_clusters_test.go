package api

// Docs sentences written by the clusters group of the must-fix round of
// NO-LEFTOVERS-2026-11-29. Each entry pins a sentence that must be in a page,
// word for word, or bans one that was false.

import (
	"strings"
	"testing"
)

// TestDocsMFClustersPins: CLUSTERS-2 / PRE-CL-5. Git is the truth for the
// plain labels on a connection Sharko manages. The pages said a label Git
// does not name "is not taken off" — every label write takes it off.
func TestDocsMFClustersPins(t *testing.T) {
	const (
		reconc = "docs/site/operator/cluster-reconciler.md"
		drift  = "docs/site/user-guide/drift-and-sync.md"
	)
	docs := map[string]string{}
	for _, rel := range []string{reconc, drift} {
		docs[rel] = flatDoc(readDocForKindPins(t, rel))
	}
	must := []struct{ doc, text string }{
		{reconc, "Git is the truth for the plain labels on a Secret Sharko manages."},
		{reconc, "A plain label that somebody put on the Secret by hand, and that Git does not name, shows as a difference."},
		{reconc, "Sharko takes it off the next time it writes this cluster's labels, also with self-heal off: when an addon is turned on or off, when a label changes in Git, or when you click **Sync addon labels**."},
		{reconc, "To keep such a label, put it in the cluster's `labels` in `managed-clusters.yaml`."},
		{reconc, "Labels kept from a take over stay."},
		{reconc, "On a Secret Sharko manages, it makes the plain labels match Git, so a plain label that Git does not name is taken off."},
		{drift, "A plain label put on the Secret by hand, which Git does not name, shows as a difference."},
		{drift, "Sharko takes it off the next time it writes the cluster's labels, also with self-heal off."},
		{drift, "To keep it, put it in Git. Labels kept from a take over stay."},
		{drift, "A plain label that Git does not name is taken off, unless a take over kept it."},
		{drift, "It makes the plain labels and the addon labels match Git."},
	}
	for _, m := range must {
		if !strings.Contains(docs[m.doc], m.text) {
			t.Errorf("%s must say, word for word: %q", m.doc, m.text)
		}
	}
	banned := []struct{ doc, text string }{
		{reconc, "A label that Git does not name is not taken off."},
		{reconc, "It only writes Sharko's own addon label keys."},
		{drift, "a label that Git does not name is not taken off"},
		{drift, "Sync does NOT touch annotations or non-addon labels."},
		{drift, "It only reconciles the addon label keys Sharko owns."},
	}
	for _, b := range banned {
		if strings.Contains(docs[b.doc], b.text) {
			t.Errorf("%s still says %q — every label write takes such a label off", b.doc, b.text)
		}
	}
}
