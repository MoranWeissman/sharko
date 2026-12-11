// Package orchestrator — adopting an already-ArgoCD-managed cluster on a v4
// repo (v4-coherence-closure, lane D).
//
// v3's AdoptClusters writes configuration/managed-clusters.yaml — on a v4
// repo that would create a rival registry file and orphan every
// v4-registered cluster (see ErrV4RepoUnsupported). This file is the v4
// replacement: the Git write is the same two files TakeoverClusterGit
// writes (buildTakeoverFiles, takeover.go), gated by the same takeover
// preflight the brownfield-takeover door runs — a cluster that is not
// Ready fails outright, one that is Ready-but-warned proceeds and carries
// the warnings back on the per-cluster result, each with an id. Like the
// takeover door, a real adopt goes ahead only when every warning id is in
// the request's acknowledged_findings (see adopt_findings.go).
package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/MoranWeissman/sharko/internal/gitprovider"
	"github.com/MoranWeissman/sharko/internal/logging"
	"github.com/MoranWeissman/sharko/internal/models"
	"github.com/MoranWeissman/sharko/internal/takeover"
)

// v4RegisteredClusterNames reads managed-clusters.yaml and returns the
// cluster names in it, for the takeover preflight's name-collision check.
//
// A fleet record that is not there yet is an ordinary answer: no names, no
// error. Anything else — an unreadable file, a file that does not parse —
// comes back as an error, and the caller's preflight then reports "could
// not check" rather than "the name is free" (same reasoning as
// internal/api's registeredClusterNames, which this mirrors for the
// orchestrator side of the adopt door).
func (o *Orchestrator) v4RegisteredClusterNames(ctx context.Context) ([]string, error) {
	names, _, _, err := o.v4RegisteredAndJoinedClusters(ctx)
	return names, err
}

// v4RegisteredAndJoinedClusters is v4RegisteredClusterNames plus the names of
// the entries an adopt or take over wrote (see models.ManagedClustersSpec.
// JoinedNames), and the names of the entries that look like an older adopt
// or take over (models.ManagedClustersSpec.OlderJoinShapedNames, CLUSTERS-4).
func (o *Orchestrator) v4RegisteredAndJoinedClusters(ctx context.Context) (names, joined, olderShaped []string, err error) {
	data, err := o.git.GetFileContent(ctx, V4ManagedClustersPath, o.gitops.BaseBranch)
	if err != nil {
		if errors.Is(err, gitprovider.ErrFileNotFound) {
			return nil, nil, nil, nil
		}
		return nil, nil, nil, &ClusterListError{Path: V4ManagedClustersPath, Branch: o.gitops.BaseBranch, Err: fmt.Errorf("could not read Sharko's own list of clusters from %s: %w", V4ManagedClustersPath, err)}
	}
	if len(data) == 0 {
		return nil, nil, nil, nil
	}
	spec, err := models.LoadManagedClusters(data)
	if err != nil {
		return nil, nil, nil, &ClusterListError{Path: V4ManagedClustersPath, Branch: o.gitops.BaseBranch, Parse: true, Err: fmt.Errorf("could not make sense of Sharko's own list of clusters in %s: %w", V4ManagedClustersPath, err)}
	}
	out := make([]string, 0, len(spec.Clusters))
	for _, c := range spec.Clusters {
		out = append(out, c.Name)
	}
	return out, spec.JoinedNames(), spec.OlderJoinShapedNames(), nil
}

// gatherAdoptPreflightInputs assembles the takeover.Inputs snapshot for one
// cluster in AdoptClusters' v4 branch — the same four facts
// takeover.Preflight needs, gathered from what the orchestrator has direct
// access to rather than the API layer's connSvc/argocd.Service wiring
// (internal/api/clusters_takeover.go's gatherPreflightInputs is the
// handler-side twin; this is the orchestrator-side equivalent, duplicated
// rather than shared because the two layers reach their facts through
// different plumbing).
//
// Every source degrades in the direction that makes a person look rather
// than assume: a failure to read the ApplicationSets is reported as
// "Sharko could not check", never as "all clear".
func (o *Orchestrator) gatherAdoptPreflightInputs(ctx context.Context, clusterName, serverURL string) (takeover.Inputs, error) {
	in := takeover.Inputs{Cluster: clusterName, Action: takeover.ActionAdopt}

	// (a) who owns the existing cluster Secret. Adopting on a v4 repo
	// requires the same in-cluster install the brownfield-takeover door
	// requires — without it there is no way to answer "is this cluster
	// ready", so the cluster fails rather than being adopted blind.
	if o.argoSecretManager == nil {
		return in, &ownWordsError{msg: fmt.Sprintf(
			"Sharko is not connected to the cluster it runs in, so it cannot check whether %q is ready to adopt — adopting on this repo needs an in-cluster install",
			clusterName)}
	}
	detail, err := o.argoSecretManager.GetClusterSecretDetail(ctx, clusterName)
	if err != nil {
		return in, &connectionReadFailed{err: err}
	}
	in.SecretFound = detail.Found
	in.Server = detail.Server
	in.SecretLabels = detail.Labels
	in.SecretAnnotations = detail.Annotations
	in.ManagedBy = detail.ManagedBy
	in.ForeignOwnerAppName = detail.ForeignOwnerAppName
	in.ForeignOwnerConfidence = detail.ForeignOwnerConfidence
	in.ForeignOwnerFound = detail.ForeignOwnerFound
	in.AlreadyTakenOver = detail.ManagedBy == "sharko"

	// (b) the ApplicationSets and how they behave on deletion.
	// The error is a short clause in plain words for the kind of failure,
	// never Kubernetes' own words (LO L3).
	if o.appSets == nil {
		in.ApplicationSetsError = ApplicationSetsNoReaderClause
	} else if list, listErr := o.appSets.List(ctx); listErr != nil {
		LogAnswerFailure(ctx, "read_applicationsets", clusterName, listErr)
		in.ApplicationSetsError = ApplicationSetsErrorClause(listErr)
	} else {
		in.ApplicationSets = list
	}

	// (c) the Applications pointed at this cluster. Matched the same way
	// argocd.Service.GetClusterApplications does (destination server, then
	// destination name, then the "-<cluster>" app-name suffix) — replicated
	// here rather than reused because that helper takes the concrete
	// *argocd.Client the orchestrator's ArgocdClient interface deliberately
	// does not expose. Best-effort: a listing failure leaves Applications
	// empty rather than failing the whole preflight, same as the API-layer
	// twin.
	if apps, appsErr := o.argocd.ListApplications(ctx); appsErr == nil {
		for _, app := range apps {
			if app.DestinationServer == serverURL || app.DestinationName == clusterName || strings.HasSuffix(app.Name, "-"+clusterName) {
				in.Applications = append(in.Applications, app.Name)
			}
		}
	}

	// (d) a name clash with a cluster Sharko already has.
	names, joined, olderShaped, namesErr := o.v4RegisteredAndJoinedClusters(ctx)
	if namesErr != nil {
		LogAnswerFailure(ctx, "read_cluster_list", clusterName, namesErr)
		in.RegisteredClustersError = ClusterListErrorClause(namesErr)
	}
	in.RegisteredClusters = names
	in.JoinedClusters = joined
	in.OlderJoinShapedClusters = olderShaped

	return in, nil
}

// adoptSingleClusterV4 is the v4-repo counterpart to adoptSingleCluster:
// runs the takeover preflight, then (dry-run) previews or (real) writes the
// same two v4 files a takeover writes, then swaps ArgoCD Secret ownership
// and stamps the v3-style adopted annotation — gated on the adoption PR
// having actually merged, exactly as adoptSingleCluster gates its Ensure +
// SetAnnotation calls today.
func (o *Orchestrator) adoptSingleClusterV4(ctx context.Context, name, serverURL string, req AdoptClustersRequest) AdoptClusterResult {
	cr, ready := o.prepareAdoptV4(ctx, name, serverURL, req)
	if ready == nil {
		return cr
	}
	return o.commitAdoptV4Single(ctx, ready, req)
}

// adoptV4Ready is a cluster that passed every check and has a pull request
// still to write.
type adoptV4Ready struct {
	name  string
	cr    AdoptClusterResult
	build *takeoverFilesBuild
}

// prepareAdoptV4 runs every check of a v4 adopt. When it returns a nil
// ready, the cluster's answer is final (failed, already done, dry run, an
// open pull request found). Otherwise the caller writes the pull request.
func (o *Orchestrator) prepareAdoptV4(ctx context.Context, name, serverURL string, req AdoptClustersRequest) (AdoptClusterResult, *adoptV4Ready) {
	log := logging.LoggerFromContext(ctx)
	cr := AdoptClusterResult{Name: name}

	in, err := o.gatherAdoptPreflightInputs(ctx, name, serverURL)
	if err != nil {
		LogAnswerFailure(ctx, "adopt_check", name, err)
		cr.Status = "failed"
		cr.Error = adoptCheckError(err)
		cr.Blockers = []AdoptBlocker{{ID: AdoptBlockerCannotCheck, Message: cr.Error}}
		return cr, nil
	}
	// A cluster Sharko already adopted or took over, with its entry in the
	// list: there is nothing left to do. Say so, open nothing. (Before this a
	// dry run said "would adopt" and a real run opened a pull request with no
	// changed files in it: walk 9 finding 2, walk 8 L04.)
	if in.AlreadyTakenOver && stringIn(in.RegisteredClusters, name) {
		cr.Status = "success"
		cr.AlreadyDone = true
		cr.Merged = true
		cr.Message = AdoptAlreadyDoneMessage(name)
		return cr, nil
	}
	report := takeover.Preflight(in)
	// Warnings are listed even when something also blocks, so a person sees
	// everything there is to read in one go.
	cr.Warnings = adoptWarningsFromReport(report)
	if !report.Ready {
		cr.Status = "failed"
		cr.Error = report.Summary
		cr.Blockers = adoptBlockersFromReport(report)
		return cr, nil
	}

	// A warning can show up between the check AdoptClusters ran first and
	// this one (a new ApplicationSet, say). It still has to be read.
	if !req.DryRun {
		if missing := missingAcknowledgements(cr.Warnings, req.AcknowledgedFindings); len(missing) > 0 {
			cr.Status = "failed"
			cr.UnacknowledgedFindings = missing
			cr.Error = unacknowledgedAdoptWarningsMessage(missing)
			return cr, nil
		}
	}

	build, err := o.buildTakeoverFiles(ctx, name, "", models.EntryAddedByAdopt)
	if err != nil {
		LogAnswerFailure(ctx, "adopt_build_files", name, err)
		cr.Status = "failed"
		cr.Error = takeoverFilesError(err)
		return cr, nil
	}

	// The list already has everything an adopt writes: an earlier try was cut
	// off after its pull request merged and before Sharko started managing
	// the connection. A new pull request would have no changes in it, so finish
	// what is left instead: start managing the ArgoCD connection.
	if build.unchanged() && !in.AlreadyTakenOver {
		if req.DryRun {
			cr.Status = "success"
			cr.Message = AdoptFinishesEarlierTryMessage(name)
			cr.DryRun = &DryRunResult{
				EffectiveAddons: []string{},
				FilesToWrite:    o.takeoverFilePreviews(build),
				PRTitle:         "",
				SecretsToCreate: []string{},
			}
			return cr, nil
		}
		if o.argoSecretManager == nil {
			cr.Status = "failed"
			cr.Error = AdoptFinishesEarlierTryMessage(name)
			return cr, nil
		}
		if res := o.finishAdoptOwnership(ctx, name, cr); res != nil {
			return *res, nil
		}
		cr.Status = "success"
		cr.Merged = true
		cr.Message = AdoptFinishedEarlierTryMessage(name)
		return cr, nil
	}

	if req.DryRun {
		cr.Status = "success"
		cr.DryRun = &DryRunResult{
			EffectiveAddons: []string{},
			FilesToWrite:    o.takeoverFilePreviews(build),
			PRTitle:         fmt.Sprintf("%s adopt cluster %s", o.gitops.CommitPrefix, name),
			SecretsToCreate: []string{},
		}
		return cr, nil
	}

	// Idempotency (mirrors adoptSingleCluster / RegisterCluster): a previous
	// attempt may have left an open adopt PR for this cluster. An open take
	// over PR writes the same files, so it counts too. An open register PR
	// is refused, and a list that cannot be read stops the adopt (EP3 dry
	// run round R, R7).
	existingPR, existingOp, existingPRErr := o.findOpenJoinPR(ctx, name)
	if existingPRErr != nil {
		cr.Status = "failed"
		cr.Error = existingPRErr.Error()
		cr.Message = existingPRErr.Error()
		return cr, nil
	}
	if existingPR != nil {
		if existingOp != joinOpAdopt {
			// An open take over pull request would finish as a take over,
			// not as this adopt (EP3 dry run round S, S5).
			other := &OtherJoinPRError{Cluster: name, Kind: existingOp, PRID: existingPR.ID, PRUrl: existingPR.URL}
			cr.Status = "failed"
			cr.Error = other.Error()
			cr.Message = other.Error()
			cr.OtherPR = other
			return cr, nil
		}
		log.Info("Found existing open PR for v4 cluster adoption — skipping",
			"cluster", name, "pr", existingPR.URL)
		cr.Git = &GitResult{PRUrl: existingPR.URL, PRID: existingPR.ID, Branch: existingPR.SourceBranch}
		// Record the pull request again if the first try was cut off before
		// it could (walk 9, finding 1): without the record the merge never
		// finishes the adopt.
		if trackErr := o.retrackJoinPR(ctx, existingPR, name, fmt.Sprintf("Adopt cluster %s", name), &ClusterFollowUp{Finish: FinishAdopt}); trackErr != nil {
			log.Warn("could not record the open adopt pull request again",
				"cluster", name, "pr", existingPR.ID, "error", trackErr)
			cr.Status = "partial"
			cr.Error = ErrPRNotRecorded.Error()
			cr.Message = PRNotRecordedMessage("adopt", existingPR.URL)
			return cr, nil
		}
		// Put the waiting mark back in case the first try could not (S7).
		if markErr := o.putJoinMark(ctx, AnnotationAdoptPendingPR, name, existingPR.ID, existingPR.URL, nil); markErr != nil {
			log.Warn("could not put the adopt waiting mark back on the cluster's ArgoCD connection",
				"cluster", name, "pr", existingPR.ID, "error", markErr)
			cr.Status = "partial"
			cr.Error = connectionWriteError(markErr)
			cr.Message = MarkNotWrittenMessage("adopt", name, existingPR.URL)
			return cr, nil
		}
		cr.Status = "success"
		cr.Message = adoptAlreadyWaitingMessage(name, existingPR.ID, existingPR.URL)
		return cr, nil
	}

	return cr, &adoptV4Ready{name: name, cr: cr, build: build}
}

// commitAdoptV4Single writes the pull request for one cluster.
func (o *Orchestrator) commitAdoptV4Single(ctx context.Context, ready *adoptV4Ready, req AdoptClustersRequest) AdoptClusterResult {
	name, cr, build := ready.name, ready.cr, ready.build
	files := build.files()
	meta := o.prMeta(req.AutoMerge, "adopt-cluster", fmt.Sprintf("Adopt cluster %s", name), name, "")
	// The finish kind is saved on the tracked pull request, so the merge
	// finishes the adopt even when the waiting mark is not on the Secret
	// (round R, R4).
	meta.FollowUp = &ClusterFollowUp{Finish: FinishAdopt}
	// The waiting mark goes on before the pull request is tracked (S7).
	meta.BeforeTrack = func(ctx context.Context, res *GitResult) error {
		return o.putJoinMark(ctx, AnnotationAdoptPendingPR, name, res.PRID, res.PRUrl, nil)
	}
	gitResult, gitErr := o.commitChangesWithMeta(ctx, files, nil, fmt.Sprintf("adopt cluster %s", name), meta)
	if gitErr != nil {
		switch {
		case errors.Is(gitErr, ErrPRNotRecorded) && gitResult != nil:
			cr.Status = "partial"
			cr.Error = joinBookkeepingError(gitErr)
			cr.Message = PRNotRecordedMessage("adopt", gitResult.PRUrl)
			cr.Git = gitResult
		case errors.Is(gitErr, ErrMarkNotWritten) && gitResult != nil:
			cr.Status = "partial"
			cr.Error = joinBookkeepingError(gitErr)
			cr.Message = MarkNotWrittenMessage("adopt", name, gitResult.PRUrl)
			cr.Git = gitResult
		case gitResult != nil:
			LogAnswerFailure(ctx, "adopt_git", name, gitErr)
			cr.Status = "partial"
			cr.Error = GitErrorSentence(gitErr)
			cr.Message = fmt.Sprintf("PR created but merge failed for cluster %s: %s", name, gitResult.PRUrl)
			cr.Git = gitResult
		default:
			LogAnswerFailure(ctx, "adopt_git", name, gitErr)
			cr.Status = "failed"
			cr.Error = GitErrorSentence(gitErr)
			cr.Message = "Git commit failed during adoption"
		}
		return cr
	}
	cr.Git = gitResult

	// The ownership swap and the adopted annotation both wait for the PR to
	// merge — same gate adoptSingleCluster uses for Ensure + SetAnnotation.
	// Swapping ArgoCD's Secret ownership before the fleet record (the
	// source of truth) has actually landed would let a merge failure leave
	// Sharko owning a connection its own records don't yet know about.
	if o.argoSecretManager != nil && gitResult.Merged {
		if res := o.finishAdoptOwnership(ctx, name, cr); res != nil {
			return *res
		}
	}

	if !gitResult.Merged {
		// Nothing about the connection changes until the merge. The
		// waiting mark went on before the pull request was tracked, and
		// the tracked pull request finishes the adopt.
		cr.Status = "success"
		cr.Message = adoptWaitingForMergeMessage(gitResult.PRID, gitResult.PRUrl)
		return cr
	}
	cr.Status = "success"
	cr.Merged = o.argoSecretManager != nil
	return cr
}

// adoptAlreadyWaitingMessage is what an adopt says when a pull request
// that brings the cluster in is already open.
func adoptAlreadyWaitingMessage(name string, prID int, prURL string) string {
	return fmt.Sprintf(
		"Adopting %s is already waiting in %s: %s. Sharko did not open a second one. Merge it to finish.",
		name, PullRequestPhrase(prID), prURL)
}

// adoptWaitingForMergeMessage is what an adopt says while its pull request
// waits to be merged.
func adoptWaitingForMergeMessage(prID int, prURL string) string {
	return fmt.Sprintf(
		"%s is open: %s. When it is merged, Sharko takes ownership of the ArgoCD connection and marks it adopted. If it is closed without merging, Sharko changes nothing on the connection.",
		capitalizeFirst(PullRequestPhrase(prID)), prURL)
}

// finishAdoptOwnership makes Sharko manage the ArgoCD connection and marks it adopted:
// the part of an adopt that comes after the pull request has merged. nil
// means it worked; otherwise the cluster's result, already filled in as a
// partial one, comes back.
func (o *Orchestrator) finishAdoptOwnership(ctx context.Context, name string, cr AdoptClusterResult) *AdoptClusterResult {
	log := logging.LoggerFromContext(ctx)
	// No take-over time: an adopt is not a take over, and it writes its own
	// adopted-at mark below (LO-99).
	swap, swapErr := o.argoSecretManager.TakeOverClusterSecret(
		ctx, name, true, "", takeover.IsLegacyLabelKey)
	if swapErr != nil {
		log.Error("failed to take ownership of the ArgoCD cluster secret during v4 adoption",
			"cluster", name, "error", swapErr)
		cr.Status = "partial"
		cr.Error = connectionWriteError(swapErr)
		cr.Message = "Adoption PR merged but Sharko could not take ownership of the ArgoCD connection. Nothing was deleted; fix the problem and adopt again — it is safe to repeat."
		return &cr
	}
	if !swap.Found {
		cr.Status = "partial"
		cr.Message = fmt.Sprintf(
			"Adoption PR merged, but %s's ArgoCD connection disappeared between the check and the swap. Check the cluster still exists in ArgoCD, then adopt again.", name)
		return &cr
	}
	if annotErr := o.argoSecretManager.SetAnnotation(ctx, name, AnnotationAdopted, "true"); annotErr != nil {
		log.Error("failed to set adopted annotation on ArgoCD secret — reconciler will retry",
			"cluster", name, "error", annotErr)
		cr.Status = "partial"
		cr.Error = connectionWriteError(annotErr)
		cr.Message = AdoptMarkFailedMessage
		return &cr
	}
	// Only a record of when; nothing reads it to decide anything, so a
	// failure here does not undo a finished adopt.
	if atErr := o.argoSecretManager.SetAnnotation(ctx, name, AnnotationAdoptedAt, time.Now().UTC().Format(time.RFC3339)); atErr != nil {
		log.Warn("adopted, but could not record when on the ArgoCD connection",
			"cluster", name, "error", atErr)
	}
	return nil
}

func stringIn(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// AdoptAlreadyDoneMessage is what an adopt says for a cluster Sharko has
// already adopted. Exported so tests pin it by exact text.
func AdoptAlreadyDoneMessage(name string) string {
	return fmt.Sprintf("%s is already adopted. Nothing to do, and no pull request was opened.", name)
}

// AdoptFinishesEarlierTryMessage is what a dry run says when an earlier
// adopt was cut off after its pull request merged. Adopt words only: an
// adopt does not "take over" anything (UI-7).
func AdoptFinishesEarlierTryMessage(name string) string {
	return fmt.Sprintf("Sharko already has %s in its list, from an earlier adopt that did not finish. Adopting it again makes Sharko start managing its ArgoCD connection. No pull request is opened.", name)
}

// AdoptFinishedEarlierTryMessage is what a real adopt says after it finished
// an earlier try that was cut off.
func AdoptFinishedEarlierTryMessage(name string) string {
	return fmt.Sprintf("Sharko already had %s in its list, from an earlier adopt that did not finish. It now manages the ArgoCD connection and has marked the cluster adopted. No pull request was needed.", name)
}

// adoptBatchTitle is the title of the one pull request a batch adopt opens.
// It names every cluster, in the form "adopt clusters a, b, c", so a retry
// can tell which clusters are already waiting (see joinTitleNames).
func adoptBatchTitle(names []string) string {
	return "adopt clusters " + strings.Join(names, ", ")
}

// adoptBatchWaitingMessage is what each cluster of a batch says while the
// one pull request waits to be merged.
func adoptBatchWaitingMessage(names []string, prID int, prURL string) string {
	return fmt.Sprintf(
		"%s is open: %s. It adopts all %d clusters together (%s). When it is merged, Sharko takes ownership of each ArgoCD connection and marks it adopted. If it is closed without merging, Sharko changes nothing on the connections.",
		capitalizeFirst(PullRequestPhrase(prID)), prURL, len(names), strings.Join(names, ", "))
}

// commitAdoptV4Batch writes ONE pull request that brings every ready cluster
// into the fleet list, and puts the waiting mark on each cluster's ArgoCD
// connection. The answers come back in the same order as ready.
//
// The list file is built by adding the clusters one after another to the
// same text, so the pull request holds all of them and no two pull requests
// ever rewrite the same line.
func (o *Orchestrator) commitAdoptV4Batch(ctx context.Context, ready []*adoptV4Ready, req AdoptClustersRequest) []AdoptClusterResult {
	names := make([]string, len(ready))
	for i, r := range ready {
		names[i] = r.name
	}
	out := make([]AdoptClusterResult, len(ready))
	failAll := func(status, errText, msg string, git *GitResult) []AdoptClusterResult {
		for i, r := range ready {
			cr := r.cr
			cr.Status, cr.Error, cr.Message, cr.Git = status, errText, msg, git
			out[i] = cr
		}
		return out
	}

	files := map[string][]byte{}
	var connections []byte
	for _, r := range ready {
		b, err := o.buildTakeoverFilesOver(ctx, r.name, "", models.EntryAddedByAdopt, connections)
		if err != nil {
			LogAnswerFailure(ctx, "adopt_build_files", r.name, err)
			return failAll("failed", takeoverFilesError(err), "", nil)
		}
		connections = b.updatedConnections
		files[V4ManagedClustersPath] = b.updatedConnections
		files[b.clusterPath] = b.updatedClusterAddons
	}

	meta := o.prMeta(req.AutoMerge, "adopt-cluster", "Adopt clusters "+strings.Join(names, ", "), names[0], "")
	meta.FollowUp = &ClusterFollowUp{Finish: FinishAdopt, AlsoClusters: names[1:]}
	meta.BeforeTrack = func(ctx context.Context, res *GitResult) error {
		var first error
		for _, n := range names {
			if err := o.putJoinMark(ctx, AnnotationAdoptPendingPR, n, res.PRID, res.PRUrl, nil); err != nil && first == nil {
				first = err
			}
		}
		return first
	}
	gitResult, gitErr := o.commitChangesWithMeta(ctx, files, nil, adoptBatchTitle(names), meta)
	if gitErr != nil {
		switch {
		case errors.Is(gitErr, ErrPRNotRecorded) && gitResult != nil:
			return failAll("partial", joinBookkeepingError(gitErr), PRNotRecordedMessage("adopt", gitResult.PRUrl), gitResult)
		case errors.Is(gitErr, ErrMarkNotWritten) && gitResult != nil:
			return failAll("partial", joinBookkeepingError(gitErr), MarkNotWrittenMessage("adopt", strings.Join(names, ", "), gitResult.PRUrl), gitResult)
		case gitResult != nil:
			LogAnswerFailure(ctx, "adopt_git", names[0], gitErr)
			return failAll("partial", GitErrorSentence(gitErr),
				fmt.Sprintf("PR created but merge failed for clusters %s: %s", strings.Join(names, ", "), gitResult.PRUrl), gitResult)
		default:
			LogAnswerFailure(ctx, "adopt_git", names[0], gitErr)
			return failAll("failed", GitErrorSentence(gitErr), "Git commit failed during adoption", nil)
		}
	}

	for i, r := range ready {
		cr := r.cr
		cr.Git = gitResult
		if o.argoSecretManager != nil && gitResult.Merged {
			if res := o.finishAdoptOwnership(ctx, r.name, cr); res != nil {
				out[i] = *res
				continue
			}
		}
		cr.Status = "success"
		if gitResult.Merged {
			cr.Merged = o.argoSecretManager != nil
		} else {
			cr.Message = adoptBatchWaitingMessage(names, gitResult.PRID, gitResult.PRUrl)
		}
		out[i] = cr
	}
	return out
}
