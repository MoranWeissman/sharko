package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// LO-110: a take over cut off after its pull request merged leaves the
// cluster in the list while its ArgoCD connection is not Sharko's, the same
// as a cut-off adopt. Running take over again finishes it, so list-clusters
// names that command, not adopt.
//
// LO-99: an adopt or take over cut off in an older version has no mark that
// says so, and running it again is refused as a name clash. list-clusters
// says the way out: remove-cluster --cleanup=git, then adopt again.

const (
	lo110TakenLine = "The take over of taken did not finish. To finish it, run: sharko takeover taken"
	lo99OldLine    = "Sharko does not own the ArgoCD connection of old. If an adopt or take over of it was cut off in an older version of Sharko, run: sharko remove-cluster old --cleanup=git --yes. Once that pull request is merged, run: sharko adopt old"
)

func TestUnfinishedLines_Words_LO99_LO110(t *testing.T) {
	if got := takeoverUnfinishedLine("taken"); got != lo110TakenLine {
		t.Errorf("take over line:\n%s\nwant:\n%s", got, lo110TakenLine)
	}
	if got := connectionNotOwnedLine("old"); got != lo99OldLine {
		t.Errorf("older adopt line:\n%s\nwant:\n%s", got, lo99OldLine)
	}
}

func TestListClusters_SaysWhatDidNotFinishAndHowToFinishIt_LO99_LO110(t *testing.T) {
	startCLITestServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"clusters": []map[string]any{
			{"name": "half", "connection_status": "Successful", "adopt_unfinished": true},
			{"name": "taken", "connection_status": "Successful", "takeover_unfinished": true},
			{"name": "old", "connection_status": "Successful", "connection_not_owned": true},
			{"name": "done", "connection_status": "Successful"},
		}})
	})
	out, err := captureStdoutT(t, func() error { return listClustersCmd.RunE(listClustersCmd, nil) })
	if err != nil {
		t.Fatalf("unexpected error: %v\n%s", err, out)
	}
	want := "\n\n" + lo110HalfLine + "\n" + lo110TakenLine + "\n" + lo99OldLine + "\n"
	if !strings.HasSuffix(out, want) {
		t.Errorf("output does not end with the three lines after one blank line:\n%s", out)
	}
	for _, banned := range []string{
		// A take over is finished by take over; adopt would finish it the
		// other way, as an adopt.
		"To finish it, run: sharko adopt taken",
		"The adopt of taken",
		// An older cut-off adopt cannot be run again: the name check
		// refuses it.
		"To finish it, run: sharko adopt old",
		"The adopt of old",
		"of done",
	} {
		if strings.Contains(out, banned) {
			t.Errorf("output says %q:\n%s", banned, out)
		}
	}
}
