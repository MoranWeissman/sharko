package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"path"
	"strconv"

	"github.com/MoranWeissman/sharko/internal/config"
	"github.com/MoranWeissman/sharko/internal/gitops"
	"github.com/MoranWeissman/sharko/internal/logging"
	"github.com/MoranWeissman/sharko/internal/models"
)

// ErrClusterNotAdopted is in the chain of the error UnadoptCluster returns
// for a cluster Sharko did not adopt. The API picks its 409 by it, not by
// the error's words.
var ErrClusterNotAdopted = errors.New("cluster was not adopted by Sharko")

// UnadoptCluster reverses a cluster adoption:
//  1. Check that the cluster has the adopted annotation (error if not).
//  2. Create PR to remove the cluster from Sharko's records (step 4 below).
//  3. ONLY ONCE THAT PR IS MERGED (EP3-DRYRUN-FIXES call 9): remove the
//     managed-by label, the adopted annotation and the take-over marks
//     from the ArgoCD secret (keep secret), then delete Sharko-created
//     addon secrets from the remote cluster. If the PR merged at once this
//     runs now; else the PR tracker's merge hook runs it later.
//
// Steps 1 and 3 are layout-agnostic and run unchanged on any repo. Step 4
// diverges: a v3 repo removes the entry from
// configuration/managed-clusters.yaml and deletes the combined per-cluster
// values file (unchanged v3 behaviour, below); a v4 repo removes the entry
// from managed-clusters.yaml and deletes cluster-addons/<name>.yaml plus
// every Helm values file under values/clusters/<name>/ (unadopt_v4.go,
// v4-coherence-closure lane D) — writing the v3 file on a v4 repo would
// leave a rival registry behind (ErrV4RepoUnsupported).
func (o *Orchestrator) UnadoptCluster(ctx context.Context, name string, req UnadoptClusterRequest) (*UnadoptClusterResult, error) {
	log := logging.LoggerFromContext(ctx)
	if name == "" {
		return nil, &ownWordsError{msg: "cluster name is required"}
	}
	// Fail closed: everything from here can write, and answering "not v4"
	// wrongly recreates configuration/managed-clusters.yaml on a v4 repo —
	// the second-registry hijack v4_guard.go describes. Same stance as
	// AdoptClusters' and RegisterCluster's v4 probes.
	v4Repo, v4ProbeErr := o.isV4Repo(ctx)
	if v4ProbeErr != nil {
		return nil, fmt.Errorf("Sharko stopped before un-adopting a cluster: %w", v4ProbeErr)
	}

	result := &UnadoptClusterResult{Name: name}

	// Step 1: Check adopted annotation. Recognise both older key spellings
	// too (V2-cleanup-59, V2-cleanup-60.5 L10): a cluster adopted before
	// either rename carries only an older annotation and must stay
	// unadoptable.
	if o.argoSecretManager != nil {
		// A failed read is marked as a failed read of the connection, so
		// the answer names that step whatever kind of error it was (a
		// Kubernetes status, a refused connection, a client timeout, or two
		// connections with the same name). The text is the one it always
		// had, and Unwrap keeps the Kubernetes NotFound reachable for the
		// handler's 404.
		adopted, err := o.argoSecretManager.GetAnnotation(ctx, name, AnnotationAdopted)
		if err != nil {
			return nil, &connectionReadFailed{err: fmt.Errorf("checking adopted annotation for cluster %q: %w", name, err)}
		}
		if adopted != "true" {
			doubledPrefix, doubledPrefixErr := o.argoSecretManager.GetAnnotation(ctx, name, AnnotationAdoptedDoubledPrefixLegacy)
			if doubledPrefixErr != nil {
				return nil, &connectionReadFailed{err: fmt.Errorf("checking adopted annotation for cluster %q: %w", name, doubledPrefixErr)}
			}
			if doubledPrefix != "true" {
				legacy, legacyErr := o.argoSecretManager.GetAnnotation(ctx, name, AnnotationAdoptedLegacy)
				if legacyErr != nil {
					return nil, &connectionReadFailed{err: fmt.Errorf("checking adopted annotation for cluster %q: %w", name, legacyErr)}
				}
				if legacy != "true" {
					msg := fmt.Sprintf("cluster %q was not adopted by Sharko, so there is nothing to give back. Use remove-cluster instead", name)
					return nil, &stepError{sentence: msg, text: msg, err: ErrClusterNotAdopted}
				}
			}
		}
	}

	// ─── v4: compute what the Git write removes, layout-specific ──────────
	var v4Plan *unadoptV4Plan

	// ─── v3: compute what the Git write removes, layout-specific ──────────
	var valuesPath, clusterAddonsPath string
	var clusterAddonsData, updatedClusterAddons []byte
	var v3ValuesExists bool

	if v4Repo {
		var planErr error
		v4Plan, planErr = o.buildUnadoptV4Plan(ctx, name)
		if planErr != nil {
			return nil, planErr
		}
	} else {
		valuesPath = path.Join(o.paths.ClusterValues, name+".yaml")
		clusterAddonsPath = o.paths.ManagedClusters
		if clusterAddonsPath == "" {
			clusterAddonsPath = "configuration/managed-clusters.yaml"
		}

		// Generate file content (shared between dry-run and real path). A
		// failed read is an error, never "the cluster is gone from Git":
		// that answer makes un-adopt change the connection at once with no
		// pull request (EP3 dry run round S, S6). Only a missing file, or a
		// list without the cluster, means nothing is left to remove.
		data, exists, readErr := o.readFileForRewrite(ctx, clusterAddonsPath)
		if readErr != nil {
			return nil, fmt.Errorf("Sharko stopped before un-adopting cluster %s: %w", name, readErr)
		}
		if exists && len(data) > 0 {
			clusterAddonsData = data
			spec, parseErr := models.LoadManagedClusters(data)
			if parseErr != nil {
				return nil, fmt.Errorf("Sharko stopped before un-adopting cluster %s: could not read the cluster list in %s: %w", name, clusterAddonsPath, parseErr)
			}
			for _, c := range spec.Clusters {
				if c.Name != name {
					continue
				}
				var removeErr error
				updatedClusterAddons, removeErr = gitops.RemoveClusterEntry(data, name)
				if removeErr != nil {
					return nil, fmt.Errorf("Sharko stopped before un-adopting cluster %s: could not take it out of %s: %w", name, clusterAddonsPath, removeErr)
				}
				break
			}
		}
		_, valuesExists, valuesErr := o.readFileForRewrite(ctx, valuesPath)
		if valuesErr != nil {
			return nil, fmt.Errorf("Sharko stopped before un-adopting cluster %s: %w", name, valuesErr)
		}
		v3ValuesExists = valuesExists
	}

	// Dry-run exit point.
	if req.DryRun {
		var filePreviews []FilePreview
		if v4Repo {
			filePreviews = o.unadoptV4FilePreviews(ctx, v4Plan)
		} else {
			oldValues, _ := o.readFileIfExists(ctx, valuesPath)
			filePreviews = append(filePreviews, FilePreview{
				Path:   valuesPath,
				Action: "delete",
				Diff:   o.buildFileDiff(valuesPath, oldValues, nil, "delete"),
			})
			if updatedClusterAddons != nil {
				filePreviews = append(filePreviews, FilePreview{
					Path:   clusterAddonsPath,
					Action: "update",
					Diff:   o.buildFileDiff(clusterAddonsPath, clusterAddonsData, updatedClusterAddons, "update"),
				})
			}
		}

		prTitle := fmt.Sprintf("%s unadopt cluster %s", o.gitops.CommitPrefix, name)
		result.Status = "success"
		result.DryRun = &DryRunResult{
			FilesToWrite: filePreviews,
			PRTitle:      prTitle,
		}
		return result, nil
	}

	// Where the cluster's credentials live, read NOW from the pre-mutation
	// registry bytes: the PR below removes the cluster's entry, and the
	// addon secrets on the cluster are removed only after it merges
	// (V2-cleanup-55.1 secretPath override, EP3-DRYRUN-FIXES call 9).
	var registryData []byte
	if v4Repo {
		registryData = v4Plan.managedClustersData
	} else {
		registryData = clusterAddonsData
	}
	credLookupKey, credsSource, credRoleARN := config.ResolveCredentialRoutingFromData(registryData, name)
	followUp := ClusterFollowUp{
		KeepConnection:    true,
		CredentialKey:     credLookupKey,
		CredentialsSource: credsSource,
		CredentialRoleARN: credRoleARN,
	}

	// Step 4: Create PR removing the cluster from Sharko's records. Reuse
	// whichever layout-specific plan was computed above.
	var files map[string][]byte
	var deletePaths []string

	if v4Repo {
		if v4Plan.updatedManagedClusters != nil {
			files = map[string][]byte{V4ManagedClustersPath: v4Plan.updatedManagedClusters}
		}
		deletePaths = v4Plan.deletePaths
	} else {
		if updatedClusterAddons != nil {
			files = map[string][]byte{clusterAddonsPath: updatedClusterAddons}
		}
		if v3ValuesExists {
			deletePaths = append(deletePaths, valuesPath)
		}
	}

	// Nothing left in Git: an earlier un-adopt's pull request already
	// merged, and only its ArgoCD side is left (it failed then). Do that
	// now instead of opening an empty pull request (EP3 dry run round R,
	// R13).
	if len(files) == 0 && len(deletePaths) == 0 {
		if err := o.finishUnadopt(ctx, name, followUp); err != nil {
			unadoptMarksNotRemoved(ctx, result, name, err)
			// This call opened no pull request, so the message must not
			// say one was merged.
			result.Message = UnadoptNothingInGitMarksNotRemovedMessage(name, err)
			return result, nil
		}
		result.Status = "success"
		result.Message = UnadoptNothingInGitMessage(name)
		return result, nil
	}

	// The connection gets a keep mark BEFORE the pull request opens (EP3
	// dry run round S, S6). It names the pull request once there is one.
	// If the tracker loses the pull request, the waiting-marks pass tracks
	// it again from this mark, so the un-adopt still finishes; and while
	// the mark is on, nothing deletes the connection.
	markedKeep, markErr := o.markKeptConnectionFor(ctx, name, followUp, models.PendingMarkOpUnadopt)
	if markErr != nil {
		LogAnswerFailure(ctx, "unadopt_keep_mark", name, markErr)
		result.Status = "failed"
		result.Error = keepMarkError(markErr)
		result.Message = UnadoptKeepMarkFailedMessage(name)
		var other *OtherRemovalWaitingError
		if errors.As(markErr, &other) {
			result.Message = other.Error()
			result.Code = UnadoptCodeOtherRemovalWaiting
		}
		return result, nil
	}

	meta := o.prMeta(req.AutoMerge, "unadopt-cluster", fmt.Sprintf("Unadopt cluster %s", name), name, "")
	fu := followUp
	meta.FollowUp = &fu
	gitResult, gitErr := o.commitChangesWithMeta(ctx, files, deletePaths, fmt.Sprintf("unadopt cluster %s", name), meta)
	if markedKeep {
		if gitResult == nil {
			// No pull request: take the mark back off.
			o.removeMarkIfValue(ctx, name, AnnotationRemoveKeepPendingPR, pendingMarkValue)
		} else if setErr := o.argoSecretManager.SetAnnotation(ctx, name, AnnotationRemoveKeepPendingPR, keepMarkValue(models.PendingMarkOpUnadopt, gitResult.PRID, gitResult.PRUrl)); setErr != nil {
			// The "pending" mark still protects the connection, and the
			// waiting-marks pass settles it later.
			log.Warn("could not write the pull request number on the un-adopt keep mark; the mark stays on as it is",
				"cluster", name, "pr_id", gitResult.PRID, "error", setErr)
		}
	}
	if gitErr != nil {
		LogAnswerFailure(ctx, "unadopt_git", name, gitErr)
	}
	if gitErr != nil && gitResult != nil && errors.Is(gitErr, ErrPRNotRecorded) {
		result.Status = "partial"
		result.Error = GitErrorSentence(gitErr)
		result.Message = PRNotRecordedMessage("un-adopt", gitResult.PRUrl)
		result.Git = gitResult
		return result, nil
	}
	if gitErr != nil {
		if gitResult != nil {
			result.Status = "partial"
			result.Error = GitErrorSentence(gitErr)
			result.Message = fmt.Sprintf("PR created but merge failed: %s. Nothing on the cluster's ArgoCD connection was changed — Sharko finishes the un-adopt after the PR is merged.", gitResult.PRUrl)
			result.Git = gitResult
			return result, nil
		}
		result.Status = "failed"
		result.Error = GitErrorSentence(gitErr)
		result.Message = UnadoptGitFailedMessage
		return result, nil
	}

	result.Git = gitResult

	// NOTHING CHANGES ON THE CONNECTION BEFORE THE PR IS MERGED
	// (EP3-DRYRUN-FIXES call 9, same rule as call 1). While the PR waits,
	// the Secret keeps its label and its adopted mark — the orphan sweep
	// never deletes an adopted Secret, so it is safe. The PR tracker's
	// merge hook runs FinishUnadoptAfterMerge once a person merges it.
	if !gitResult.Merged {
		result.Status = "success"
		result.Message = UnadoptWaitingForMergeMessage(name, gitResult.PRUrl)
		return result, nil
	}

	followUp.PRID = gitResult.PRID
	if err := o.finishUnadopt(ctx, name, followUp); err != nil {
		unadoptMarksNotRemoved(ctx, result, name, err)
		return result, nil
	}
	result.Status = "success"
	return result, nil
}

// unadoptMarksNotRemoved fills in the answer when the Git side of an
// un-adopt is done but the marks could not come off the cluster's ArgoCD
// connection (MF-LAST 3). Before, the message and the error field carried
// Kubernetes' own words, which quote the Secret, the namespace and whatever
// the API server said. Now both say which kind of failure it was, read from
// the error's type (connectionWriteError, the PRE-CL-4 rule), and the error
// itself goes to the server log, on a line that carries the request id.
func unadoptMarksNotRemoved(ctx context.Context, result *UnadoptClusterResult, name string, err error) {
	logging.LoggerFromContext(ctx).Warn("un-adopt: Git is done, but Sharko could not take its marks off the cluster's ArgoCD connection",
		"cluster", name, "error", err)
	result.Status = "partial"
	result.Error = connectionWriteError(err)
	result.Message = UnadoptMarksNotRemovedMessage(name, err)
}

// UnadoptMarksNotRemovedMessage is the answer when the pull request side of
// an un-adopt is done but Sharko could not take its marks off the cluster's
// ArgoCD connection. The second sentence is picked from the error's type,
// never from its words. Exported so tests pin it by exact text.
func UnadoptMarksNotRemovedMessage(name string, err error) string {
	return fmt.Sprintf("The pull request was merged, but Sharko could not take its marks off the ArgoCD cluster Secret for %s. %s", name, connectionWriteError(err))
}

// UnadoptNothingInGitMarksNotRemovedMessage is the answer when the cluster
// is already gone from Git, so this un-adopt opened no pull request, and
// Sharko could not take its marks off the cluster's ArgoCD connection. The
// second half is picked from the error's type, never from its words.
// Exported so tests pin it by exact text.
func UnadoptNothingInGitMarksNotRemovedMessage(name string, err error) string {
	return fmt.Sprintf("Cluster %s was already gone from Git, so no pull request was needed, but Sharko could not take its marks off the ArgoCD cluster Secret for %s. %s", name, name, connectionWriteError(err))
}

// UnadoptKeepMarkFailedMessage is the answer when Sharko could not put the
// keep mark on the connection before the un-adopt pull request. Exported
// so tests pin it by exact text.
func UnadoptKeepMarkFailedMessage(name string) string {
	return fmt.Sprintf("Sharko did not un-adopt cluster %s. Before it opens the pull request, it puts a mark on the cluster's ArgoCD connection so Sharko can finish the un-adopt after the merge, and that step failed. Nothing has changed. Try again.", name)
}

// UnadoptGitFailedMessage is the message when the un-adopt pull request
// could not be opened. Nothing was changed anywhere at that point.
const UnadoptGitFailedMessage = "Git commit failed during unadoption — nothing was changed on the cluster's ArgoCD connection"

// UnadoptNothingInGitMessage is the answer when the cluster is already gone
// from Git, so un-adopt only had its ArgoCD side left to do. Exported so
// tests pin it by exact text.
func UnadoptNothingInGitMessage(name string) string {
	return fmt.Sprintf("Cluster %s was already gone from Git, so no pull request was needed. Sharko took its marks off the ArgoCD cluster Secret.", name)
}

// UnadoptWaitingForMergeMessage is the message an un-adopt answers with
// while its pull request waits to be merged. Exported so tests pin it by
// exact text.
func UnadoptWaitingForMergeMessage(name, prURL string) string {
	return fmt.Sprintf("Pull request opened, waiting for merge: %s. Nothing has changed on cluster %s yet — Sharko takes its marks off the ArgoCD cluster Secret after the pull request is merged.", prURL, name)
}

// FinishUnadoptAfterMerge does the ArgoCD side of an un-adopt whose pull
// request was merged after UnadoptCluster returned. The PR tracker's merge
// hook calls it (internal/api). The caller must have checked that the
// cluster is not back in Git. Safe to run twice.
func (o *Orchestrator) FinishUnadoptAfterMerge(ctx context.Context, name string, followUp ClusterFollowUp) error {
	return o.finishUnadopt(ctx, name, followUp)
}

// finishUnadopt is the after-merge half of an un-adopt: take Sharko's
// label, the adopted mark and the take-over marks off the ArgoCD cluster
// Secret (the Secret itself stays), then remove the addon secrets Sharko
// put on the cluster (best-effort).
func (o *Orchestrator) finishUnadopt(ctx context.Context, name string, followUp ClusterFollowUp) error {
	log := logging.LoggerFromContext(ctx)
	if o.argoSecretManager != nil {
		if err := o.argoSecretManager.Unadopt(ctx, name); err != nil {
			return fmt.Errorf("removing managed-by label from ArgoCD secret for cluster %q: %w", name, err)
		}
		log.Info("ArgoCD secret unadopted — labels removed", "cluster", name)
		// This pull request's keep mark comes off last. Left on, it would
		// make the waiting-marks pass track the merged pull request again
		// and again (EP3 dry run round S, S6). A mark of another pull
		// request stays. A failure is an error, so the tracker tries again.
		if followUp.PRID > 0 {
			if remover, ok := o.argoSecretManager.(annotationValueRemover); ok {
				if _, err := remover.RemoveAnnotationIfValue(ctx, name, AnnotationRemoveKeepPendingPR, strconv.Itoa(followUp.PRID)); err != nil {
					return fmt.Errorf("taking the un-adopt keep mark off the ArgoCD secret for cluster %q: %w", name, err)
				}
			}
		}
	}

	if o.credProvider != nil || o.credsRouter != nil {
		creds, credErr := o.followUpCredentials(name, followUp)
		if credErr == nil && creds != nil {
			o.deleteAllAddonSecrets(ctx, name, creds.Raw) // best-effort
		} else {
			log.Warn("could not fetch credentials for remote secret cleanup", "cluster", name, "error", credErr)
		}
	}
	return nil
}
