package api

// adopt_unfinished.go — say on the cluster page when an adopt or a take
// over was cut off half way (LO-110, LO-99).
//
// An adopt or take over that was cut off after its pull request merged
// leaves the cluster in Git, but its ArgoCD connection never became
// Sharko's. Running the same thing again finishes it, with no new pull
// request; before this nothing on the cluster page said so. The service
// marks such a cluster (AdoptUnfinished, TakeoverUnfinished, and
// ConnectionNotOwned for one cut off in an older version); this takes the
// marks off again while Sharko is still finishing an adopt or take over
// pull request for it itself.

import (
	"context"
	"log/slog"

	"github.com/MoranWeissman/sharko/internal/models"
	"github.com/MoranWeissman/sharko/internal/prtracker"
)

// settleAdoptUnfinished takes the unfinished marks off every cluster that
// has an adopt or take over pull request Sharko is still working on: one
// that is open, or merged and not finished yet. That is Sharko's own work
// in progress, not a cut-off adopt or take over. A finish Sharko gave up on
// keeps the marks: nothing will finish it now but running it again.
//
// When the tracked pull requests cannot be read the marks come off too:
// the page must not offer to finish what Sharko may be finishing itself.
func (s *Server) settleAdoptUnfinished(ctx context.Context, clusters ...*models.Cluster) {
	marked := false
	for _, c := range clusters {
		if hasUnfinishedMark(c) {
			marked = true
			break
		}
	}
	if !marked || s.prTracker == nil {
		return
	}
	prs, err := s.prTracker.ListPRsFiltered(ctx, "", "", "", "", []string{prtracker.OpAdoptCluster})
	if err != nil {
		slog.Warn("could not read the tracked pull requests, so no cluster is shown as an adopt or take over that did not finish", "error", err)
		for _, c := range clusters {
			clearUnfinishedMarks(c)
		}
		return
	}
	busy := make(map[string]bool, len(prs))
	for _, pr := range prs {
		busy[pr.Cluster] = true
	}
	for _, c := range clusters {
		if busy[c.Name] {
			clearUnfinishedMarks(c)
		}
	}
}

func hasUnfinishedMark(c *models.Cluster) bool {
	return c.AdoptUnfinished || c.TakeoverUnfinished || c.ConnectionNotOwned
}

func clearUnfinishedMarks(c *models.Cluster) {
	c.AdoptUnfinished = false
	c.TakeoverUnfinished = false
	c.ConnectionNotOwned = false
}
