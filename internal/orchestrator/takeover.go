// Package orchestrator — brownfield takeover, the Git half (v4 Wave 2,
// Epic 6, story 6.3).
//
// Takeover is registration's brownfield sibling. Registration says "here is
// a cluster you have never seen, set it up"; takeover says "here is a
// cluster ArgoCD is already running, become its owner without disturbing
// anything". Both end with the same two v4 files in the repo, written
// through a real pull request:
//
//   - managed-clusters.yaml       — the cluster's entry in Sharko's fleet
//   - cluster-addons/<name>.yaml  — the cluster's addon assignment file
//
// The addon file is created EMPTY. A takeover deliberately turns nothing
// on: whatever is running on the cluster today keeps running exactly as it
// is, and each addon is adopted afterwards, one at a time, at whatever pace
// the operator wants.
//
// This file writes Git only. Swapping the ArgoCD cluster Secret's owner is
// a separate, single K8s write that lives in internal/argosecrets
// (TakeOverClusterSecret) — see that function's comment for why the swap
// is an in-place relabel and not a create-then-delete.

package orchestrator

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/MoranWeissman/sharko/internal/gitops"
	"github.com/MoranWeissman/sharko/internal/gitprovider"
	"github.com/MoranWeissman/sharko/internal/logging"
	"github.com/MoranWeissman/sharko/internal/models"
)

// TakeoverClusterRequest is the input for TakeoverClusterGit.
type TakeoverClusterRequest struct {
	// Name is the cluster name, kept EXACTLY as ArgoCD already has it.
	// Takeover never renames anything.
	Name string `json:"name"`
	// Region is optional, recorded on the fleet entry the same way
	// registration records it.
	Region string `json:"region,omitempty"`

	DryRun bool `json:"dry_run,omitempty"`
	// Yes is the explicit confirmation. Without it nothing is written.
	Yes       bool  `json:"yes"`
	AutoMerge *bool `json:"auto_merge,omitempty"`
	// PreserveLegacyLabels is the person's choice to keep the previous
	// owner's labels. It is saved on the tracked pull request, so the step
	// that runs after the merge does what was asked (EP3 dry run round R,
	// R5).
	PreserveLegacyLabels bool `json:"-"`
}

// TakeoverGitResult is what the Git half produced.
type TakeoverGitResult struct {
	Cluster        string        `json:"cluster"`
	Git            *GitResult    `json:"git,omitempty"`
	FilesWritten   []string      `json:"files_written,omitempty"`
	DryRun         *DryRunResult `json:"dry_run,omitempty"`
	AlreadyInFleet bool          `json:"already_in_fleet,omitempty"`
	// AlreadyWaiting is true when a take over (or adopt) pull request for
	// this cluster is already open. Git then points at that pull request
	// and no second one is opened.
	AlreadyWaiting bool `json:"already_waiting,omitempty"`
	// NothingToWrite is true when the fleet record in Git already has
	// everything a take over writes, so no pull request was opened.
	NothingToWrite bool `json:"nothing_to_write,omitempty"`
}

// ErrTakeoverNeedsV4Repo is returned when the connected repo is still in
// the v3 format. Takeover writes only v4 files; there is no v3 shape for
// it, and quietly writing the v3 registry instead would leave the operator
// with a cluster that neither format fully describes.
var ErrTakeoverNeedsV4Repo = fmt.Errorf(
	"taking over a cluster writes the v4 files (managed-clusters.yaml and cluster-addons/<name>.yaml), and this repo is still in the older format — migrate the repo first, then take the cluster over")

// TakeoverClusterGit writes the two v4 files that make a cluster part of
// Sharko's fleet, via a pull request. It is idempotent: a cluster already
// in managed-clusters.yaml is left as it is (AddClusterEntry skips
// duplicates silently), so a retry after a half-finished takeover is safe.
//
// Nothing here deletes anything, in any branch. A takeover that is
// abandoned half way leaves the repo with an extra fleet entry and an empty
// addon file — both harmless, both removable through the ordinary
// unregister flow.
//
// The two-file build below (buildTakeoverFiles) is shared with
// AdoptClusters' v4 branch (adopt_v4.go, v4-coherence-closure lane D):
// adopting an already-ArgoCD-managed cluster on a v4 repo writes the exact
// same pair of files a takeover does — the difference is what gates the
// write (the adopt door's own preflight + confirmation contract, not
// takeover's acknowledged-findings protocol) and what happens to the
// ArgoCD Secret afterward (adopt sets the v3-style adopted annotation in
// addition to the ownership swap).
func (o *Orchestrator) TakeoverClusterGit(ctx context.Context, req TakeoverClusterRequest) (*TakeoverGitResult, error) {
	if req.Name == "" {
		return nil, &ownWordsError{msg: "cluster name is required"}
	}
	// Resolve the commit path before anything else, so a name that could
	// climb out of the cluster-addons/ folder fails with a plain-English message
	// and zero side effects.
	if _, err := v4ClusterAddonsPath(req.Name); err != nil {
		return nil, err
	}
	// Fail closed: a layout probe that cannot get an answer stops the
	// takeover rather than guessing. Everything below this line writes.
	v4Repo, v4Err := o.isV4Repo(ctx)
	if v4Err != nil {
		return nil, v4Err
	}
	if !v4Repo {
		return nil, ErrTakeoverNeedsV4Repo
	}

	result := &TakeoverGitResult{Cluster: req.Name}

	// Taking over twice must not open two pull requests (episode 3 dry
	// run, design call 8). An open take over or adopt pull request for
	// this cluster is the answer. An open register pull request is
	// refused: it writes the same files (round R, R7). If the list cannot
	// be read, the take over stops rather than risk a second pull request.
	//
	// An open adopt pull request is refused: finishing it as a take over
	// (or the other way round) would do the wrong thing to the connection
	// (round S, S5).
	keep := req.PreserveLegacyLabels
	open, openOp, err := o.findOpenJoinPR(ctx, req.Name)
	if err != nil {
		return nil, err
	}
	if open != nil {
		if openOp != joinOpTakeover {
			return nil, &OtherJoinPRError{Cluster: req.Name, Kind: openOp, PRID: open.ID, PRUrl: open.URL}
		}
		result.AlreadyWaiting = true
		result.Git = &GitResult{PRUrl: open.URL, PRID: open.ID, Branch: open.SourceBranch}
		if !req.DryRun {
			// Put the waiting mark back in case the first try could not
			// (S7).
			if trackErr := o.retrackJoinPR(ctx, open, req.Name, fmt.Sprintf("Take over cluster %s", req.Name),
				&ClusterFollowUp{Finish: FinishTakeover, PreserveLegacyLabels: req.PreserveLegacyLabels}); trackErr != nil {
				return result, fmt.Errorf("%w: %v", ErrPRNotRecorded, trackErr)
			}
			if markErr := o.putJoinMark(ctx, AnnotationTakeoverPendingPR, req.Name, open.ID, open.URL, &keep); markErr != nil {
				return result, fmt.Errorf("%w: %v", ErrMarkNotWritten, markErr)
			}
			return result, nil
		}
	}

	build, err := o.buildTakeoverFiles(ctx, req.Name, req.Region, models.EntryAddedByTakeover)
	if err != nil {
		return nil, err
	}
	result.AlreadyInFleet = build.alreadyInFleet
	result.NothingToWrite = build.unchanged()

	if req.DryRun {
		result.DryRun = &DryRunResult{
			EffectiveAddons: []string{},
			FilesToWrite:    o.takeoverFilePreviews(build),
			PRTitle:         fmt.Sprintf("%s take over cluster %s", o.gitops.CommitPrefix, req.Name),
			SecretsToCreate: []string{},
		}
		return result, nil
	}

	if !req.Yes {
		return nil, &ownWordsError{msg: "confirmation required: set yes: true in request body"}
	}

	if result.NothingToWrite {
		// The fleet record already has this cluster and its addon file.
		// A pull request with no changes in it would only be noise.
		return result, nil
	}

	files := build.files()
	result.FilesWritten = []string{V4ManagedClustersPath, build.clusterPath}

	// Tracked under the adopt operation code: takeover is the operation
	// adopt grew into, and reusing the code keeps the pull request in the
	// dashboard bucket operators already look in for "a cluster joined the
	// fleet" changes.
	//
	// The follow-up names the finish kind, so the step that runs after the
	// merge swaps the owner as a take over (round R, R5), with the
	// person's own choice about the old labels.
	meta := o.prMeta(req.AutoMerge, "adopt-cluster", fmt.Sprintf("Take over cluster %s", req.Name), req.Name, "")
	meta.FollowUp = &ClusterFollowUp{Finish: FinishTakeover, PreserveLegacyLabels: req.PreserveLegacyLabels}
	// The waiting mark goes on before the pull request is tracked (S7).
	meta.BeforeTrack = func(ctx context.Context, res *GitResult) error {
		return o.putJoinMark(ctx, AnnotationTakeoverPendingPR, req.Name, res.PRID, res.PRUrl, &keep)
	}
	gitResult, err := o.commitChangesWithMeta(ctx, files, nil,
		fmt.Sprintf("take over cluster %s", req.Name), meta)
	if err != nil {
		if gitResult != nil {
			result.Git = gitResult
		}
		return result, err
	}
	result.Git = gitResult

	// No reconciler nudge here on purpose. The takeover is not finished when
	// the pull request is open — the ownership swap on the ArgoCD Secret
	// still has to happen, and the handler triggers the reconciler once,
	// after that. Firing here as well would only make the reconciler look at
	// a fleet that has not changed yet.
	return result, nil
}

// takeoverFilesBuild holds the before/after state of the two v4 files a
// takeover (or a v4 adopt) writes, so the dry-run preview and the real
// commit share one computation.
type takeoverFilesBuild struct {
	clusterPath string

	connectionsData    []byte // before — never empty; defaulted to "clusters:\n" when absent
	connectionsExists  bool
	updatedConnections []byte // after

	existingClusterAddons []byte // before — genuinely empty/absent when the file doesn't exist yet
	clusterAddonsExists   bool
	updatedClusterAddons  []byte // after

	alreadyInFleet bool
}

// unchanged reports whether both files would be written back exactly as
// they already are.
func (b *takeoverFilesBuild) unchanged() bool {
	return b.connectionsExists && b.clusterAddonsExists &&
		bytes.Equal(b.connectionsData, b.updatedConnections) &&
		bytes.Equal(b.existingClusterAddons, b.updatedClusterAddons)
}

// findOpenJoinPR returns an open take over or adopt pull request for the
// cluster and which of the two it is, or nil. Both write the same two files, so either one means the
// cluster is already on its way into the fleet.
//
// An open register pull request writes the same files too, but it is a
// different change, so it comes back as a *ClusterPRWaitingError and the
// caller refuses (EP3 dry run round R, R7). A list that cannot be read is an
// error: carrying on could open a second pull request for the same files.
func (o *Orchestrator) findOpenJoinPR(ctx context.Context, name string) (*gitprovider.PullRequest, string, error) {
	prs, err := o.git.ListPullRequests(ctx, "open")
	if err != nil {
		logging.LoggerFromContext(ctx).Warn("adopt or take over: could not list open pull requests", "cluster", name, "error", err)
		return nil, "", OpenPRsUnreadableError(name)
	}
	for _, op := range []string{"register", joinOpTakeover, joinOpAdopt} {
		pattern := fmt.Sprintf("%s %s cluster %s", o.gitops.CommitPrefix, op, name)
		for i := range prs {
			if !titleNamesCluster(prs[i].Title, pattern) &&
				!(op == joinOpAdopt && batchAdoptTitleNames(prs[i].Title, o.gitops.CommitPrefix, name)) {
				continue
			}
			found := prs[i]
			found.ID = PRNumber(found.ID, found.URL)
			if op == "register" {
				return nil, op, &ClusterPRWaitingError{Cluster: name, PRID: found.ID, PRUrl: found.URL}
			}
			return &found, op, nil
		}
	}
	return nil, "", nil
}

// The kinds of open pull request findOpenJoinPR names, as they read in a
// pull request title.
const (
	joinOpAdopt    = "adopt"
	joinOpTakeover = "take over"
)

// OtherJoinPRError means a pull request of the other kind is already open
// for the cluster: an adopt when a take over was asked for, or a take over
// when an adopt was asked for. Both write the same files but finish
// differently on the connection, so the open one must be merged or closed
// first (EP3 dry run round S, S5). Kind is "adopt" or "take over".
type OtherJoinPRError struct {
	Cluster string
	Kind    string
	PRID    int
	PRUrl   string
}

func (e *OtherJoinPRError) Error() string { return OtherJoinPRMessage(e.Kind, e.Cluster) }

// OtherJoinPRMessage is the sentence for OtherJoinPRError. Exported so
// tests pin it by exact text.
func OtherJoinPRMessage(kind, cluster string) string {
	return fmt.Sprintf("A pull request to %s %s is already open. Merge or close it first.", kind, cluster)
}

// putJoinMark puts an adopt or take over waiting mark on the cluster's
// ArgoCD connection, naming the pull request, its repository and (for a
// take over) the label choice. A mark that already names this pull request
// is left as it is. No-op without a Secret manager.
//
// A pull request with no number (0: neither the Git host nor the address
// gave one) is refused. The waiting pass skips such a mark, so nothing
// would ever finish it. The caller gets ErrMarkNotWritten: never
// auto-merged, the tracker still holds the pull request (round S join).
func (o *Orchestrator) putJoinMark(ctx context.Context, key, name string, prID int, prURL string, keepOldLabels *bool) error {
	if o.argoSecretManager == nil {
		return nil
	}
	if prID <= 0 {
		return errJoinMarkNoPRNumber
	}
	if cur, err := o.argoSecretManager.GetAnnotation(ctx, name, key); err == nil && models.PendingPRMarkNames(cur, prID) {
		return nil
	}
	m := models.PendingPRMark{
		PR:            prID,
		Repo:          models.RepoKeyFromPRURL(prURL),
		KeepOldLabels: keepOldLabels,
		At:            time.Now().UTC().Format(time.RFC3339),
	}
	return o.argoSecretManager.SetAnnotation(ctx, name, key, m.String())
}

// errJoinMarkNoPRNumber is why putJoinMark refuses a pull request with no
// number.
var errJoinMarkNoPRNumber = errors.New("the pull request has no number, so the waiting mark could not name it")

// ClusterPRWaitingError means a register pull request for the cluster is
// still open. Adopt and take over refuse, because they would write the
// same files in a second pull request.
type ClusterPRWaitingError struct {
	Cluster string
	PRID    int
	PRUrl   string
}

func (e *ClusterPRWaitingError) Error() string {
	return fmt.Sprintf("Cluster %s is already waiting in %s: %s. That pull request registers it. Merge it or close it first, then try again.",
		e.Cluster, PullRequestPhrase(e.PRID), e.PRUrl)
}

// OpenPRsUnreadableError is the answer when the open pull requests cannot be
// read before an adopt or a take over.
func OpenPRsUnreadableError(name string) error {
	return &ownWordsError{msg: fmt.Sprintf("Sharko could not read the open pull requests, so it cannot tell whether %s is already waiting in one. Nothing has changed. Try again.", name)}
}

// files returns the map ready for commitChangesWithMeta / BatchCreateFiles.
func (b *takeoverFilesBuild) files() map[string][]byte {
	return map[string][]byte{
		V4ManagedClustersPath: b.updatedConnections,
		b.clusterPath:         b.updatedClusterAddons,
	}
}

// buildTakeoverFiles computes the two v4 files that make a cluster part of
// Sharko's fleet — managed-clusters.yaml (connection record, no addon
// labels) and an empty cluster-addons/<name>.yaml (nothing turned on) —
// WITHOUT touching git. It does not check isV4Repo; callers do that first
// (this is the shared "what to write" step both TakeoverClusterGit and
// AdoptClusters' v4 branch call after their own repo-format and
// confirmation gates pass).
//
// Both reads are fail-closed rewrite bases (readFileForRewrite): the fleet
// record and the cluster's addon file are both edited and written back
// whole, so a swallowed read error would open a pull request that drops
// every OTHER cluster out of the fleet, or wipes an existing addon
// assignment. Only a genuinely absent file starts from an empty document.
//
// addedBy is the door's own mark on a NEW entry (LO-99):
// models.EntryAddedByAdopt or models.EntryAddedByTakeover. The name-clash
// check reads it later to tell a cut-off try of this same door from a
// different cluster that shares the name. An entry already in the list is
// left as it is.
func (o *Orchestrator) buildTakeoverFiles(ctx context.Context, name, region, addedBy string) (*takeoverFilesBuild, error) {
	return o.buildTakeoverFilesOver(ctx, name, region, addedBy, nil)
}

// buildTakeoverFilesOver is buildTakeoverFiles on top of a list that already
// has earlier clusters of the same batch added to it (connectionsOver, not
// yet in Git). nil reads the list from Git, as buildTakeoverFiles does.
func (o *Orchestrator) buildTakeoverFilesOver(ctx context.Context, name, region, addedBy string, connectionsOver []byte) (*takeoverFilesBuild, error) {
	clusterPath, err := v4ClusterAddonsPath(name)
	if err != nil {
		// Sharko's own check of the cluster name: its words say what is
		// wrong with the name, so an answer may show them (LO L3).
		return nil, &ownWordsError{msg: err.Error()}
	}

	connectionsData, connectionsExists, readErr := o.readFileForRewrite(ctx, V4ManagedClustersPath)
	if readErr != nil {
		return nil, readErr
	}
	if connectionsOver != nil {
		connectionsData, connectionsExists = connectionsOver, true
	}
	if !connectionsExists || len(connectionsData) == 0 {
		connectionsData = []byte("clusters:\n")
	}

	b := &takeoverFilesBuild{
		clusterPath:       clusterPath,
		connectionsData:   connectionsData,
		connectionsExists: connectionsExists,
	}

	// Is the cluster already in the fleet record? Checked before the write
	// so the result can say so honestly rather than reporting a no-op diff
	// as a fresh registration/adoption.
	if spec, loadErr := models.LoadManagedClusters(connectionsData); loadErr == nil {
		for _, c := range spec.Clusters {
			if c.Name == name {
				b.alreadyInFleet = true
				break
			}
		}
	}

	// The fleet entry carries no addon labels: in v4 those live in
	// cluster-addons/<name>.yaml, and a takeover/adopt enables nothing.
	updatedConnections, addErr := gitops.AddClusterEntry(connectionsData, gitops.ClusterEntryInput{
		Name:    name,
		Region:  region,
		AddedBy: addedBy,
	})
	if addErr != nil {
		return nil, &fileBuildError{path: V4ManagedClustersPath, cluster: name, err: fmt.Errorf("adding %q to %s: %w", name, V4ManagedClustersPath, addErr)}
	}
	// v4 naming polish item 3: managed-clusters.yaml was genuinely absent
	// before this write — headers ride creation only.
	if !connectionsExists {
		updatedConnections = append([]byte(managedClustersFileHeader), updatedConnections...)
	}
	b.updatedConnections = updatedConnections

	existingClusterAddons, clusterAddonsExists, addonsReadErr := o.readFileForRewrite(ctx, clusterPath)
	if addonsReadErr != nil {
		return nil, addonsReadErr
	}
	b.existingClusterAddons = existingClusterAddons
	b.clusterAddonsExists = clusterAddonsExists

	updatedClusterAddons := existingClusterAddons
	if !clusterAddonsExists || len(existingClusterAddons) == 0 {
		// An empty assignment file, not a missing one: it is the anchor
		// the per-addon adoption steps write into later, and having it in
		// the repo from the start makes the takeover visible in the diff.
		updatedClusterAddons, err = models.SaveClusterAddons(models.ClusterAddonsSpec{
			Cluster: name,
			Addons:  map[string]models.ClusterAddonsAddon{},
		})
		if err != nil {
			return nil, fmt.Errorf("rendering %s: %w", clusterPath, err)
		}
		// v4 naming polish item 3: this file is genuinely new — headers
		// ride creation only.
		updatedClusterAddons = append([]byte(clusterAddonsFileHeader(name)), updatedClusterAddons...)
	}
	b.updatedClusterAddons = updatedClusterAddons

	return b, nil
}

// takeoverFilePreviews renders the dry-run FilePreview pair for a
// takeoverFilesBuild — shared by TakeoverClusterGit and AdoptClusters' v4
// dry-run branch.
func (o *Orchestrator) takeoverFilePreviews(b *takeoverFilesBuild) []FilePreview {
	connAction := fileActionFromExists(b.connectionsData)
	if !b.connectionsExists {
		connAction = "create"
	}
	clusterAction := fileActionFromExists(b.existingClusterAddons)
	return []FilePreview{
		{
			Path:   V4ManagedClustersPath,
			Action: connAction,
			Diff:   o.buildFileDiff(V4ManagedClustersPath, b.connectionsData, b.updatedConnections, connAction),
		},
		{
			Path:   b.clusterPath,
			Action: clusterAction,
			Diff:   o.buildFileDiff(b.clusterPath, b.existingClusterAddons, b.updatedClusterAddons, clusterAction),
		},
	}
}

// retrackJoinPR records an open adopt or take over pull request in the PR
// tracker when it is not recorded yet. An earlier try can be cut off between
// opening the pull request and recording it (the person closed the tab); then
// the merge would never finish the job. A pull request that is already
// recorded is left alone. With no tracker this does nothing.
func (o *Orchestrator) retrackJoinPR(ctx context.Context, pr *gitprovider.PullRequest, cluster, title string, followUp *ClusterFollowUp) error {
	if o.prTracker == nil || pr == nil {
		return nil
	}
	if l, ok := o.prTracker.(PRTrackLookup); ok {
		tracked, err := l.IsTracked(ctx, pr.ID)
		if err != nil {
			return err
		}
		if tracked {
			return nil
		}
	}
	return o.prTracker.TrackPR(ctx, TrackedPR{
		PRID:       pr.ID,
		PRUrl:      pr.URL,
		PRBranch:   pr.SourceBranch,
		PRTitle:    title,
		PRBase:     o.gitops.BaseBranch,
		Cluster:    cluster,
		Operation:  "adopt-cluster",
		User:       prUser(ctx),
		Source:     "api",
		CreatedAt:  time.Now(),
		LastStatus: "open",
		FollowUp:   followUp,
	})
}

// batchAdoptTitleNames reports whether title is a batch adopt pull request
// ("<prefix> adopt clusters a, b, c") that lists name.
func batchAdoptTitleNames(title, prefix, name string) bool {
	head := prefix + " " + joinOpAdopt + " clusters "
	idx := strings.Index(title, head)
	if idx == -1 {
		return false
	}
	for _, n := range strings.Split(title[idx+len(head):], ", ") {
		if n == name {
			return true
		}
	}
	return false
}
