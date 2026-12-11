package orchestrator

import (
	"context"
	"fmt"
	"path"

	"github.com/MoranWeissman/sharko/internal/gitops"
	"github.com/MoranWeissman/sharko/internal/logging"
	"github.com/MoranWeissman/sharko/internal/models"
	"github.com/MoranWeissman/sharko/internal/verify"
)

// AnnotationAdopted is the key used to mark a cluster as adopted by Sharko.
// Writers stamp ONLY this key. Kept in lockstep with
// internal/argosecrets.AnnotationAdopted (the orchestrator cannot import
// argosecrets — dependency boundary, see internal/orchestrator/orchestrator.go).
//
// Canonical spelling as of V2-cleanup-60.5 (L10): the V2-cleanup-59 rename
// landed "sharko.sharko.dev/adopted", a historical doubled "sharko." prefix.
// Zero adopters existed while that spelling was live, so this is the one
// and only chance to correct it for free.
const AnnotationAdopted = "sharko.dev/adopted"

// AnnotationAdoptedAt records when an adopt finished, as an RFC3339 time
// (LO-99). An adopt writes this, never sharko.dev/taken-over-at: that one
// belongs to the take over. Kept in lockstep with
// internal/argosecrets.AnnotationAdoptedAt.
const AnnotationAdoptedAt = "sharko.dev/adopted-at"

// AnnotationAdoptedDoubledPrefixLegacy is the short-lived V2-cleanup-59
// canonical spelling ("sharko.sharko.dev/adopted"), superseded by
// AnnotationAdopted (L10, V2-cleanup-60.5). Only ever READ. Kept in
// lockstep with internal/argosecrets.AnnotationAdoptedDoubledPrefixLegacy.
const AnnotationAdoptedDoubledPrefixLegacy = "sharko.sharko.dev/adopted"

// AnnotationAdoptedLegacy is the pre-V2-cleanup-59 adopted key (sharko.io —
// a domain the project never owned). Only ever READ: clusters adopted before
// the group rename still carry it, and Unadopt must keep recognising them.
// Kept in lockstep with internal/argosecrets.AnnotationAdoptedLegacy.
const AnnotationAdoptedLegacy = "sharko.sharko.io/adopted"

// AnnotationAdoptPendingPR holds the number of the adopt pull request that
// is still waiting to be merged. It is the only thing an adopt puts on the
// Secret before the merge: it changes no label, so no ApplicationSet and
// no ownership check sees a difference. When the pull request merges,
// Sharko takes ownership of the connection and marks it adopted; when it is
// closed without merging, Sharko takes this mark off and changes nothing
// else. Kept in lockstep with internal/argosecrets.AnnotationAdoptPendingPR.
const AnnotationAdoptPendingPR = "sharko.dev/adopt-pending-pr"

// AnnotationRemoveKeepPendingPR is put on a connection that a removal keeps,
// before the removal's pull request opens. It holds the pull request's
// number, or "pending" for the moment before the number is known. While it
// is on the Secret, the orphan sweep and the leftovers list never touch it.
// The finish step takes it off together with Sharko's label (EP3 dry run
// round R, R1). Kept in lockstep with
// internal/argosecrets.AnnotationRemoveKeepPendingPR.
const AnnotationRemoveKeepPendingPR = "sharko.dev/remove-keep-pending-pr"

// AnnotationTakeoverPendingPR holds the number of the take over pull
// request that is still waiting to be merged. It is the only thing a take
// over puts on the Secret before the merge (R5). Kept in lockstep with
// internal/argosecrets.AnnotationTakeoverPendingPR.
const AnnotationTakeoverPendingPR = "sharko.dev/takeover-pending-pr"

// pendingMarkValue is what a waiting mark holds before Sharko knows the
// pull request's number.
const pendingMarkValue = "pending"

// AdoptClusters orchestrates the two-phase adoption of existing ArgoCD clusters.
//
// Phase 1: Per-cluster verification — Stage1 connectivity test.
// Phase 2: Per-cluster atomic adoption — create values file, add to managed-clusters.yaml, PR.
//
// If the ArgoCD secret manager is available:
//   - Rejects clusters that have a managed-by label set to something other than "sharko" (FR-4.6).
//   - Sets the adopted annotation on the ArgoCD secret after PR merge.
//
// On a v4 repo (v4-coherence-closure lane D) the above v3-shaped checks are
// replaced, per cluster, by the takeover preflight: a cluster the preflight
// blocks fails with the preflight's summary as its error; a cluster it only
// warns about proceeds, and the warnings ride along on the per-cluster
// result. See adopt_v4.go for gatherAdoptPreflightInputs /
// adoptSingleClusterV4 and takeover.go's buildTakeoverFiles for the two v4
// files the write produces — the same pair TakeoverClusterGit writes.
func (o *Orchestrator) AdoptClusters(ctx context.Context, req AdoptClustersRequest) (*AdoptClustersResult, error) {
	log := logging.LoggerFromContext(ctx)
	if len(req.Clusters) == 0 {
		return nil, &ownWordsError{msg: "at least one cluster name is required"}
	}

	// Fail closed: everything below this line can write, and getting the
	// answer wrong in the "not v4" direction recreates the v3 registry
	// (configuration/managed-clusters.yaml) on a v4 repo — the
	// second-registry hijack v4_guard.go describes. Same stance as
	// RegisterCluster's v4 probe (cluster.go:571).
	v4Repo, v4ProbeErr := o.isV4Repo(ctx)
	if v4ProbeErr != nil {
		return nil, fmt.Errorf("Sharko stopped before adopting a cluster: %w", v4ProbeErr)
	}

	result := &AdoptClustersResult{
		Results: make([]AdoptClusterResult, 0, len(req.Clusters)),
	}

	// Resolve ArgoCD cluster list once for server URL lookups.
	argoClusters, err := o.argocd.ListClusters(ctx)
	if err != nil {
		return nil, &argoListError{text: fmt.Sprintf("listing ArgoCD clusters: %v", err), err: err}
	}
	clusterServerMap := make(map[string]string, len(argoClusters))
	for _, c := range argoClusters {
		clusterServerMap[c.Name] = c.Server
	}

	// A real adopt waits until every warning has been read (call 5 of the
	// episode 3 fixes). Checked for every cluster before anything is
	// written, so a missing acknowledgement never leaves half a batch done.
	if !req.DryRun {
		if ackErr := o.checkAdoptAcknowledgements(ctx, req, clusterServerMap, v4Repo); ackErr != nil {
			return nil, ackErr
		}
	}

	// On a v4 repo the clusters that need a pull request are collected and
	// written together in ONE pull request after the loop. One pull request
	// per cluster all rewrote the same managed-clusters.yaml from the same
	// starting point, so once the first merged the others conflicted and
	// could never be merged (walk C1, finding 1).
	var readyV4 []*adoptV4Ready
	readyIndex := map[string]int{}

	for _, clusterName := range req.Clusters {
		cr := AdoptClusterResult{Name: clusterName}

		// Validate: cluster must exist in ArgoCD (it's an adoption, not a registration).
		serverURL, exists := clusterServerMap[clusterName]
		if !exists {
			cr.Status = "failed"
			cr.Error = fmt.Sprintf("cluster %q not found in ArgoCD — cannot adopt", clusterName)
			cr.Blockers = []AdoptBlocker{{ID: AdoptBlockerNotInArgoCD, Message: cr.Error}}
			result.Results = append(result.Results, cr)
			continue
		}

		if v4Repo {
			res, ready := o.prepareAdoptV4(ctx, clusterName, serverURL, req)
			if ready != nil {
				readyIndex[clusterName] = len(result.Results)
				readyV4 = append(readyV4, ready)
			}
			result.Results = append(result.Results, res)
			continue
		}

		// FR-4.6: Reject if managed-by is set to something other than "sharko".
		if o.argoSecretManager != nil {
			managedBy, labelErr := o.argoSecretManager.GetManagedByLabel(ctx, clusterName)
			if labelErr != nil {
				// Doubt = refuse (secret-ownership hardening, task #150 lane
				// A — mirrors remove.go's ownership-gate stance): a failed
				// ownership read means Sharko cannot tell whether another
				// tool owns this connection, and adopting anyway is exactly
				// the silent steal FR-4.6 exists to prevent. Fail THIS
				// cluster's adoption; the rest of the batch continues.
				log.Warn("could not read managed-by label — refusing to adopt this cluster",
					"cluster", clusterName, "error", labelErr)
				cr.Status = "failed"
				cr.Error = fmt.Sprintf(
					"could not confirm who owns cluster %q's ArgoCD connection: %v — Sharko will not adopt a connection whose owner it cannot read. Fix the read problem and try again.",
					clusterName, labelErr)
				cr.Blockers = []AdoptBlocker{{ID: AdoptBlockerOtherOwner, Message: cr.Error}}
				result.Results = append(result.Results, cr)
				continue
			}
			if managedBy != "" && managedBy != "sharko" {
				cr.Status = "failed"
				cr.Error = fmt.Sprintf("cluster %q is managed by %q, not sharko — cannot adopt", clusterName, managedBy)
				cr.Blockers = []AdoptBlocker{{ID: AdoptBlockerOtherOwner, Message: cr.Error}}
				result.Results = append(result.Results, cr)
				continue
			}
		}

		// V2-cleanup-89.5: warn (never fail) when this cluster's ArgoCD
		// cluster Secret is itself rendered by another ArgoCD Application.
		// Adoption always records connectionManagedBy: user (see
		// adoptSingleCluster below), so this is the earliest point a
		// foreign owner can be surfaced to the caller.
		//
		// A check that cannot be read stops the adopt for this cluster: a
		// warning nobody could see cannot be acknowledged (EP3 dry run round
		// R, R11).
		if warnings, warnErr := o.detectForeignOwnerWarnings(ctx, clusterName); warnErr != nil {
			log.Warn("could not check cluster secret for foreign ArgoCD ownership — not adopting this cluster",
				"cluster", clusterName, "error", warnErr)
			cr.Status = "failed"
			cr.Error = ForeignOwnerUnreadableMessage(clusterName)
			cr.Blockers = []AdoptBlocker{{ID: AdoptBlockerCannotCheck, Message: cr.Error}}
			result.Results = append(result.Results, cr)
			continue
		} else if len(warnings) > 0 {
			cr.Warnings = append(cr.Warnings, foreignOwnerAdoptWarnings(warnings)...)
		}

		// Phase 1: Verification (Stage1 connectivity test).
		//
		// Credentials are OPTIONAL for adoption, same as registration
		// (V2-cleanup-88.3 — lazy credentials): an adopted cluster already
		// has a working ArgoCD cluster Secret created out-of-band — that is
		// the whole point of Adopt, and adoptSingleCluster below records
		// connectionManagedBy: user for exactly that reason. A failed
		// credential lookup is therefore the NORMAL case, not a fatal one —
		// skip verification instead of failing the adoption. Sharko will
		// ask for credentials later if a secret-bearing addon is enabled on
		// this cluster.
		if o.credProvider != nil && o.remoteClientFn != nil {
			// Resolve the stored secretPath override (if any) — a re-adopted
			// cluster may already have a record with one (V2-cleanup-55.1).
			creds, credErr := o.fetchClusterCredentials(ctx, clusterName)
			if credErr != nil {
				log.Info("adopt: no credentials available — skipping connectivity verification",
					"cluster", clusterName, "error", credErr)
			} else if creds.Raw != nil {
				remoteClient, clientErr := o.remoteClientFn(creds.Raw)
				if clientErr != nil {
					LogAnswerFailure(ctx, "adopt_connect", clusterName, clientErr)
					cr.Status = "failed"
					cr.Error = clusterCallError(&remoteConnectError{err: clientErr})
					result.Results = append(result.Results, cr)
					continue
				}
				// A preview (dry run) only reads from the cluster; the real
				// adoption runs the full write check, which cleans up after
				// itself.
				stage1 := verify.Stage1
				if req.DryRun {
					stage1 = verify.Stage1Preview
				}
				verifyResult := stage1(ctx, remoteClient, verify.TestNamespace())
				// A 401 on an EKS cluster is told as a missing access
				// entry, not a stale token (LO-100).
				eks := verify.IsEKSServer(creds.Server)
				if eks {
					verifyResult = verifyResult.ForEKS()
				}
				cr.Verification = &verifyResult
				if !verifyResult.Success {
					// The response carries the catalog sentence for the
					// classified code; the cluster's own words go to the
					// server log and stop there.
					log.Info("adopt: connectivity verification failed",
						"cluster", clusterName,
						"code", verifyResult.ErrorCode,
						"diagnostic", verifyResult.Diagnostic())
					cr.Status = "failed"
					cr.Error = fmt.Sprintf("connectivity verification failed: %s",
						verify.FriendlyMessageFor(verifyResult.ErrorCode, eks))
					result.Results = append(result.Results, cr)
					continue
				}
			}
		}

		// Dry-run exit point.
		if req.DryRun {
			valuesPath := path.Join(o.paths.ClusterValues, clusterName+".yaml")
			clusterAddonsPath := o.paths.ManagedClusters
			if clusterAddonsPath == "" {
				clusterAddonsPath = "configuration/managed-clusters.yaml"
			}

			// Generate content for preview (reuse the same generation logic as real path)
			addons := make(map[string]bool)
			if len(o.defaultAddons) > 0 {
				for k, v := range o.defaultAddons {
					addons[k] = v
				}
			}
			previewValuesContent := generateClusterValues(clusterName, "", addons, nil)

			previewClusterAddonsData, _ := o.git.GetFileContent(ctx, clusterAddonsPath, o.gitops.BaseBranch)
			if previewClusterAddonsData == nil {
				previewClusterAddonsData = []byte("clusters:\n")
			}

			clusterLabels := make(map[string]string, len(addons))
			for addon, enabled := range addons {
				clusterLabels[addon] = models.AddonLabelValue(enabled)
			}

			previewClusterAddons, _ := gitops.AddClusterEntry(previewClusterAddonsData, gitops.ClusterEntryInput{
				Name:                clusterName,
				Labels:              clusterLabels,
				ConnectionManagedBy: models.ConnectionManagedByUser,
			})

			var filePreviews []FilePreview

			valuesAction := o.fileAction(ctx, valuesPath)
			oldValues, _ := o.readFileIfExists(ctx, valuesPath)
			filePreviews = append(filePreviews, FilePreview{
				Path:   valuesPath,
				Action: valuesAction,
				Diff:   o.buildFileDiff(valuesPath, oldValues, previewValuesContent, valuesAction),
			})

			if previewClusterAddons != nil {
				clusterAddonsAction := o.fileAction(ctx, clusterAddonsPath)
				filePreviews = append(filePreviews, FilePreview{
					Path:   clusterAddonsPath,
					Action: clusterAddonsAction,
					Diff:   o.buildFileDiff(clusterAddonsPath, previewClusterAddonsData, previewClusterAddons, clusterAddonsAction),
				})
			}

			prTitle := fmt.Sprintf("%s adopt cluster %s", o.gitops.CommitPrefix, clusterName)
			cr.Status = "success"
			cr.DryRun = &DryRunResult{
				FilesToWrite: filePreviews,
				PRTitle:      prTitle,
			}
			if cr.Verification != nil {
				cr.DryRun.Verification = cr.Verification
			}
			result.Results = append(result.Results, cr)
			continue
		}

		// Idempotency (Story 6.3): check if an open PR already exists for this cluster adoption.
		existingPR, existingPRErr := o.findOpenPRForCluster(ctx, clusterName, "adopt")
		if existingPRErr == nil && existingPR != nil {
			log.Info("Found existing open PR for cluster adoption — skipping",
				"cluster", clusterName, "pr", existingPR.URL)
			cr.Status = "success"
			prNum := PRNumber(existingPR.ID, existingPR.URL)
			cr.Git = &GitResult{
				PRUrl:  existingPR.URL,
				PRID:   prNum,
				Branch: existingPR.SourceBranch,
			}
			cr.Message = adoptAlreadyWaitingMessage(clusterName, prNum, existingPR.URL)
			result.Results = append(result.Results, cr)
			continue
		}

		// Phase 2: Atomic adoption — create values file + add to managed-clusters.yaml in one PR.
		// AutoMerge is *bool; nil means "fall back to connection default".
		adoptResult := o.adoptSingleCluster(ctx, clusterName, serverURL, req.AutoMerge)
		// Preserve Phase 1 verification result.
		if cr.Verification != nil {
			adoptResult.Verification = cr.Verification
		}
		// Preserve the foreign-owner warning (if any) detected above —
		// adoptSingleCluster returns a fresh AdoptClusterResult that
		// doesn't carry it forward on its own.
		if len(cr.Warnings) > 0 {
			adoptResult.Warnings = uniqueAdoptWarningIDs(append(adoptResult.Warnings, cr.Warnings...))
		}
		result.Results = append(result.Results, adoptResult)
	}

	if len(readyV4) > 0 {
		var written []AdoptClusterResult
		if len(readyV4) == 1 {
			written = []AdoptClusterResult{o.commitAdoptV4Single(ctx, readyV4[0], req)}
		} else {
			written = o.commitAdoptV4Batch(ctx, readyV4, req)
		}
		for i, r := range readyV4 {
			result.Results[readyIndex[r.name]] = written[i]
		}
	}

	// The accurate counts are filled in from the per-cluster answers here,
	// at the single exit, so every caller gets them without having to know
	// they exist.
	result.Summarize()
	return result, nil
}

// adoptSingleCluster performs the Git + ArgoCD secret operations for a
// single cluster. autoMergeOverride is the per-request auto-merge
// decision (nil = fall back to o.gitops.PRAutoMerge). Plumbed into
// commitChangesWithMeta via PRMetadata.AutoMergeOverride — never mutates
// o.gitops.PRAutoMerge, which would race against concurrent ops on the
// shared connection-level config.
func (o *Orchestrator) adoptSingleCluster(ctx context.Context, name, serverURL string, autoMergeOverride *bool) AdoptClusterResult {
	log := logging.LoggerFromContext(ctx)
	cr := AdoptClusterResult{Name: name}

	// Generate values file (empty addons for adopted clusters — user can update later).
	addons := make(map[string]bool)
	if len(o.defaultAddons) > 0 {
		for k, v := range o.defaultAddons {
			addons[k] = v
		}
	}
	valuesContent := generateClusterValues(name, "", addons, nil)
	valuesPath := path.Join(o.paths.ClusterValues, name+".yaml")

	// Build managed-clusters.yaml entry.
	clusterAddonsPath := o.paths.ManagedClusters
	if clusterAddonsPath == "" {
		clusterAddonsPath = "configuration/managed-clusters.yaml"
	}
	clusterAddonsData, err := o.git.GetFileContent(ctx, clusterAddonsPath, o.gitops.BaseBranch)
	if err != nil {
		log.Info("managed-clusters.yaml not found, bootstrapping", "cluster", name)
		clusterAddonsData = []byte("clusters:\n")
	}

	clusterLabels := make(map[string]string, len(addons))
	for addon, enabled := range addons {
		clusterLabels[addon] = models.AddonLabelValue(enabled)
	}

	// Adopted clusters default to a SELF-MANAGED connection (V2-cleanup-57.2):
	// they already have a user-created ArgoCD cluster Secret — that is the
	// whole point of Adopt. Recording connectionManagedBy: user means the
	// reconcilers will only ever sync addon labels onto that Secret and
	// never rewrite or rotate its credential material, and the remove flow
	// will leave the Secret in place. This kills the "Sharko took over my
	// connection" failure mode at the source-of-truth level instead of
	// relying solely on the adopted annotation living on the Secret.
	updatedClusterAddons, addEntryErr := gitops.AddClusterEntry(clusterAddonsData, gitops.ClusterEntryInput{
		Name:                name,
		Labels:              clusterLabels,
		ConnectionManagedBy: models.ConnectionManagedByUser,
	})
	if addEntryErr != nil {
		log.Error("failed to add cluster entry", "cluster", name, "error", addEntryErr)
	}

	files := map[string][]byte{
		valuesPath: valuesContent,
	}
	if updatedClusterAddons != nil {
		files[clusterAddonsPath] = updatedClusterAddons
	}

	// Per-request auto-merge override flows through PRMetadata rather than
	// mutating o.gitops.PRAutoMerge (which would race against concurrent
	// ops on the shared connection-level config). nil here means "fall
	// back to the connection default".
	gitResult, gitErr := o.commitChangesWithMeta(ctx, files, nil, fmt.Sprintf("adopt cluster %s", name),
		o.prMeta(autoMergeOverride, "adopt-cluster", fmt.Sprintf("Adopt cluster %s", name), name, ""))

	if gitErr != nil {
		LogAnswerFailure(ctx, "adopt_git", name, gitErr)
		if gitResult != nil {
			cr.Status = "partial"
			cr.Error = GitErrorSentence(gitErr)
			cr.Message = fmt.Sprintf("PR created but merge failed for cluster %s: %s", name, gitResult.PRUrl)
			cr.Git = gitResult
		} else {
			cr.Status = "failed"
			cr.Error = GitErrorSentence(gitErr)
			cr.Message = "Git commit failed during adoption"
		}
		return cr
	}
	cr.Git = gitResult

	// If the ArgoCD secret manager is available and PR was merged (or auto-merge),
	// set the adopted annotation on the ArgoCD cluster secret.
	if o.argoSecretManager != nil && gitResult.Merged {
		if annotErr := o.argoSecretManager.SetAnnotation(ctx, name, AnnotationAdopted, "true"); annotErr != nil {
			log.Error("failed to set adopted annotation on ArgoCD secret — reconciler will retry",
				"cluster", name, "error", annotErr)
			cr.Status = "partial"
			cr.Error = connectionWriteError(annotErr)
			cr.Message = AdoptMarkFailedMessage
			return cr
		}
	}

	cr.Status = "success"
	cr.Merged = gitResult.Merged && o.argoSecretManager != nil
	if !gitResult.Merged {
		cr.Message = fmt.Sprintf("%s is open: %s. When it is merged, Sharko marks cluster %s as adopted.",
			capitalizeFirst(PullRequestPhrase(PRNumber(gitResult.PRID, gitResult.PRUrl))), gitResult.PRUrl, name)
	}
	return cr
}

// AdoptMarkFailedMessage is the answer when the adoption pull request
// merged but Sharko could not put the "adopted" mark on the cluster's
// ArgoCD Secret. Adopting again finishes it (EP3 dry run round S, S23).
const AdoptMarkFailedMessage = "The adoption pull request is merged, but Sharko could not mark the cluster's ArgoCD connection as adopted. Adopt the cluster again to finish. It is safe to repeat."

// ForeignOwnerUnreadableMessage is the answer when Sharko cannot check
// whether another ArgoCD Application renders the cluster's connection.
func ForeignOwnerUnreadableMessage(name string) string {
	return fmt.Sprintf("Sharko could not check whether another ArgoCD Application owns cluster %s's connection, so it did not adopt it. Nothing has changed. Try again.", name)
}
