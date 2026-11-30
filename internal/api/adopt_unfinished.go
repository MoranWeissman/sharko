package api

// adopt_unfinished.go — say on the cluster page when an adopt was cut off
// half way (LO-110).
//
// An adopt that was cut off after its pull request merged leaves the
// cluster in Git, but its ArgoCD connection never became Sharko's. Running
// adopt again finishes it, with no new pull request; before this nothing on
// the cluster page said so, and the page had no adopt button for a cluster
// already in Git. The service marks such a cluster (AdoptUnfinished); this
// takes the mark off again while Sharko is still finishing an adopt pull
// request for it itself.

import (
	"context"
	"log/slog"

	"github.com/MoranWeissman/sharko/internal/models"
	"github.com/MoranWeissman/sharko/internal/prtracker"
)

// settleAdoptUnfinished takes the AdoptUnfinished mark off every cluster
// that has an adopt or take over pull request Sharko is still working on:
// one that is open, or merged and not finished yet. That is Sharko's own
// work in progress, not a cut-off adopt. A finish Sharko gave up on keeps
// the mark: nothing will finish it now but another adopt.
//
// When the tracked pull requests cannot be read the mark comes off too:
// the page must not offer to finish what Sharko may be finishing itself.
func (s *Server) settleAdoptUnfinished(ctx context.Context, clusters ...*models.Cluster) {
	marked := false
	for _, c := range clusters {
		if c.AdoptUnfinished {
			marked = true
			break
		}
	}
	if !marked || s.prTracker == nil {
		return
	}
	prs, err := s.prTracker.ListPRsFiltered(ctx, "", "", "", "", []string{prtracker.OpAdoptCluster})
	if err != nil {
		slog.Warn("could not read the tracked pull requests, so no cluster is shown as an adopt that did not finish", "error", err)
		for _, c := range clusters {
			c.AdoptUnfinished = false
		}
		return
	}
	busy := make(map[string]bool, len(prs))
	for _, pr := range prs {
		busy[pr.Cluster] = true
	}
	for _, c := range clusters {
		if busy[c.Name] {
			c.AdoptUnfinished = false
		}
	}
}
