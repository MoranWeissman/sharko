package clusterreconciler

// token_renewal.go — keep eks-token connections alive (ep4 serious 1).
//
// An eks-token connection is written with a bearer token Sharko makes at
// write time (ConnectionCredentialSpecForWrite). That token lasts 15
// minutes. createOne only runs for a MISSING Secret, so before this file a
// Secret that already existed kept its first token forever, and ArgoCD lost
// the cluster 15 minutes after every write.
//
// The rules this file keeps:
//
//   - It runs only from the normal write pass (reconcileDiff). The check
//     pass, every read path and every API answer never reach it.
//   - It mints only for a cluster whose git record says credsSource
//     eks-token, that is not self-managed, and whose live Secret is labelled
//     as Sharko's (exactly) and is not adopted.
//   - It mints only when the live token is about 10 minutes old or more, read
//     from the date inside the token itself (so a restart changes nothing),
//     and only when the live config is exactly the bearerToken shape Sharko
//     writes. Anything else is not a renewal; it is left alone.
//   - Before it mints, it reads the stored EKS details read-only (no mint)
//     and checks that the live config is what those details would build with
//     the old token. If the connection changed, it does NOT mint: that is a
//     job for Repair ("Refresh EKS connection"), and the cluster says so
//     (ep4 round R, R3). Before, it minted first and then found the change,
//     and did that again every 2 minutes.
//   - One mint per renewal. A failed renewal waits renewalRetryAfter before
//     the next try, so a broken backend is not asked every 30 seconds.
//   - The token, and every error from the backend or from reading the token,
//     never reaches a log line, an audit entry, a reconcile record or an
//     answer. Errors are logged by fixed class only.
//   - Only data.config changes, through argosecrets.RenewOwnedBearerToken,
//     which re-reads the Secret and checks ownership again right before the
//     Update.
//   - A renewal is not a repair: it writes no "repaired" activity line.
//   - A failed renewal marks the cluster (TokenRenewalFailing), and the
//     cluster list shows the connection as failing instead of "Connected".
//   - A pass that cannot read Git, cannot list the Secrets or cannot write a
//     cluster's connectivity-check label still renews, from the last cluster
//     list a pass read from Git (LO-104). Before, Git being down for about 5
//     minutes was enough for ArgoCD to lose every EKS cluster. Every rule
//     above still holds for those renewals: the last list only says which
//     clusters are eks-token ones.

import (
	"context"
	"encoding/base64"
	"errors"
	"sort"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"

	"github.com/MoranWeissman/sharko/internal/argosecrets"
	"github.com/MoranWeissman/sharko/internal/audit"
	"github.com/MoranWeissman/sharko/internal/credsafe"
	"github.com/MoranWeissman/sharko/internal/logging"
	"github.com/MoranWeissman/sharko/internal/models"
	"github.com/MoranWeissman/sharko/internal/providers"
)

const (
	// renewTokenAfter is how old an EKS token may get before the write pass
	// replaces it. Tokens last 15 minutes; 10 leaves room for a missed tick
	// or two and a retry.
	renewTokenAfter = 10 * time.Minute

	// renewalRetryAfter is how long a failed renewal waits before the next
	// try.
	renewalRetryAfter = 2 * time.Minute
)

// TokenRenewalFailedSentence is what the cluster says while a renewal is
// failing because Sharko could not get a new token. Fixed text — no error
// words ever. "Refresh EKS connection" is the button's real name on the
// cluster's connection page (ep4 round R, R3: it used to say "click Refresh").
const TokenRenewalFailedSentence = "Sharko could not get a new sign-in token for this cluster, so ArgoCD will lose its connection to it soon. Check that Sharko can reach your secrets provider and AWS, then click Refresh EKS connection."

// TokenRenewalConnectionChangedSentence is what the cluster says while a
// renewal is stopped because the connection changed: the stored EKS details no
// longer build the connection ArgoCD has. Sharko makes no token then, because
// a new token on an old connection fixes nothing (ep4 round R, R3).
const TokenRenewalConnectionChangedSentence = "This cluster's details in your secrets store no longer match the connection ArgoCD has, so Sharko did not make a new sign-in token. ArgoCD will lose its connection to this cluster soon. Click Refresh EKS connection to write the new details and a new token."

// TokenRenewalCredentialsGoneSentence is what the cluster says while a renewal
// is failing because the cluster's sign-in details are no longer in the secrets
// store at all (LO-60: the cluster itself may be gone). The button cannot fix
// that, so the sentence does not send anyone to it.
const TokenRenewalCredentialsGoneSentence = "Sharko cannot find this cluster's sign-in details in your secrets store any more, so it cannot make a new token, and ArgoCD will lose its connection to it soon. If the cluster still exists, put its details back in the store. If it is gone, remove it from Sharko."

// TokenRenewalFromLastListLog is the log line of a pass that could not read
// Git and renews EKS tokens from the last cluster list it read (LO-104).
const TokenRenewalFromLastListLog = "[clusterreconciler] Git could not be read — renewing EKS sign-in tokens from the last cluster list Sharko read from Git"

// TokenRenewalNoListLog is the log line of a pass that could not read Git
// when Sharko has not read the cluster list since it started, so there is
// nothing to renew from (LO-104). It is written once per run of failures.
const TokenRenewalNoListLog = "[clusterreconciler] Git could not be read and Sharko has not read the cluster list from Git since it started, so it cannot renew EKS sign-in tokens until Git can be read. ArgoCD loses an EKS cluster about 15 minutes after its last token was made."

// tokenRenewalTroubleKind says why a renewal is failing. It picks the sentence.
type tokenRenewalTroubleKind int

const (
	// troubleNoToken: Sharko could not get a new token (the store or AWS
	// failed, or the write failed).
	troubleNoToken tokenRenewalTroubleKind = iota
	// troubleConnectionChanged: the connection changed, so Sharko did not
	// make a token. Repair fixes it.
	troubleConnectionChanged
	// troubleCredentialsGone: the cluster's details are not in the store at
	// all. Refresh cannot fix it.
	troubleCredentialsGone
)

// tokenRenewalState is one cluster's renewal trouble. It exists only while a
// renewal is failing.
type tokenRenewalState struct {
	since     time.Time
	nextRetry time.Time
	kind      tokenRenewalTroubleKind
}

// TokenRenewalFailing reports whether the last token renewal for this
// cluster failed and no renewal has worked since.
func (r *Reconciler) TokenRenewalFailing(name string) bool {
	_, failing := r.TokenRenewalTrouble(name)
	return failing
}

// TokenRenewalTrouble reports whether the last token renewal for this cluster
// failed, and if so the fixed sentence that says why and what to do. It only
// reads a mark in memory: it never reads a backend and never mints.
func (r *Reconciler) TokenRenewalTrouble(name string) (sentence string, failing bool) {
	if r == nil {
		return "", false
	}
	r.tokenRenewalMu.Lock()
	defer r.tokenRenewalMu.Unlock()
	st, failing := r.tokenRenewal[name]
	if !failing {
		return "", false
	}
	if st.kind == troubleConnectionChanged {
		return TokenRenewalConnectionChangedSentence, true
	}
	if st.kind == troubleCredentialsGone {
		return TokenRenewalCredentialsGoneSentence, true
	}
	return TokenRenewalFailedSentence, true
}

func (r *Reconciler) clearTokenRenewalTrouble(name string) {
	r.tokenRenewalMu.Lock()
	defer r.tokenRenewalMu.Unlock()
	delete(r.tokenRenewal, name)
}

// pruneTokenRenewalTrouble forgets trouble for clusters that are no longer in
// Git. Renewal only runs for clusters in Git, so without this a cluster that
// was taken out would stay "failing" for ever in the counts.
func (r *Reconciler) pruneTokenRenewalTrouble(inGit map[string]models.ManagedClusterEntry) {
	r.tokenRenewalMu.Lock()
	defer r.tokenRenewalMu.Unlock()
	for name := range r.tokenRenewal {
		if _, ok := inGit[name]; !ok {
			delete(r.tokenRenewal, name)
		}
	}
}

// markTokenRenewalTrouble records a failed renewal and returns true when this
// is the first failure of a new run of failures.
func (r *Reconciler) markTokenRenewalTrouble(name string, now time.Time, kind tokenRenewalTroubleKind) bool {
	r.tokenRenewalMu.Lock()
	defer r.tokenRenewalMu.Unlock()
	if r.tokenRenewal == nil {
		r.tokenRenewal = make(map[string]tokenRenewalState)
	}
	prev, had := r.tokenRenewal[name]
	since := now
	if had {
		since = prev.since
	}
	r.tokenRenewal[name] = tokenRenewalState{since: since, nextRetry: now.Add(renewalRetryAfter), kind: kind}
	return !had
}

func (r *Reconciler) tokenRenewalWaiting(name string, now time.Time) bool {
	r.tokenRenewalMu.Lock()
	defer r.tokenRenewalMu.Unlock()
	st, had := r.tokenRenewal[name]
	return had && now.Before(st.nextRetry)
}

// renewEKSTokenIfOld is called by reconcileDiff for every cluster that is in
// git and has a Sharko-labelled Secret. It does nothing unless every rule in
// the file comment holds.
func (r *Reconciler) renewEKSTokenIfOld(ctx context.Context, entry models.ManagedClusterEntry, live *corev1.Secret) {
	name := entry.Name
	if entry.CredsSource != models.CredsSourceEKSToken || entry.UserManagedConnection() ||
		live == nil || live.Labels[argosecrets.LabelManagedBy] != argosecrets.ManagedByValue ||
		argosecrets.IsAdopted(live.Annotations) {
		r.clearTokenRenewalTrouble(name)
		return
	}
	oldToken, shapeOK, issuedAt, dateOK := argosecrets.EKSBearerTokenFacts(live.Data["config"])
	if !shapeOK {
		// Not the shape Sharko writes for an EKS token (a cert pair, an exec
		// config, a hand edit). Not a renewal; Repair owns that.
		r.clearTokenRenewalTrouble(name)
		return
	}
	now := r.now()
	if dateOK && now.Sub(issuedAt) < renewTokenAfter {
		r.clearTokenRenewalTrouble(name)
		return
	}
	if r.tokenRenewalWaiting(name, now) {
		return
	}

	log := logging.LoggerFromContext(ctx)
	fail := func(class string, reason audit.Reason) {
		kind := troubleNoToken
		if class == "connection_changed" {
			kind = troubleConnectionChanged
		}
		if class == "credentials_gone" {
			kind = troubleCredentialsGone
		}
		// class is a fixed word from this file. No error value is logged:
		// the backend's words and anything parsed out of a token stay here.
		log.Warn("[clusterreconciler] connection token renewal failed — nothing was written",
			"cluster", name, "namespace", r.namespace, "stage", class)
		if r.markTokenRenewalTrouble(name, now, kind) {
			r.audit(audit.Entry{
				Level:     "warn",
				Event:     "cluster_connection_token_renewal_failed",
				User:      "sharko",
				Action:    "renew_connection_token",
				Resource:  "cluster:" + name,
				Source:    "reconciler",
				Result:    "failure",
				Changes:   audit.ChangesNone,
				Reason:    reason,
				RequestID: logging.RequestID(ctx),
			})
		}
	}

	// Check the shape BEFORE the mint, read-only. A backend that can say what
	// it stores without making a token is asked first; if the live config is
	// not what those details build with the old token, the connection changed
	// and no token is made.
	switch r.storedShapeMatches(entry, live, oldToken) {
	case shapeChanged:
		fail("connection_changed", audit.ReasonInvalidData)
		return
	case shapeGone:
		fail("credentials_gone", audit.ReasonCredentials)
		return
	case shapeUnread:
		fail("get_credentials", audit.ReasonCredentials)
		return
	}

	// The one mint.
	spec, err := r.ConnectionCredentialSpecForWrite(entry)
	if err != nil {
		if credsafe.IsNotFound(err) {
			fail("credentials_gone", audit.ReasonCredentials)
			return
		}
		fail("get_credentials", audit.ReasonCredentials)
		return
	}
	if spec.Token == "" || spec.Server != string(live.Data["server"]) {
		// The backend now describes a different connection. That is drift
		// for Repair, not a token renewal. The check before the mint catches
		// this for a backend that can be read without a mint; this one stays
		// as the safety net for every other backend.
		fail("connection_changed", audit.ReasonInvalidData)
		return
	}
	// Prove only the token differs: the same spec carrying the OLD token must
	// build exactly the live config.
	oldSpec := spec
	oldSpec.Token = oldToken
	expected, err := argosecrets.BuildSecretConfigJSON(oldSpec)
	if err != nil || expected != string(live.Data["config"]) {
		fail("connection_changed", audit.ReasonInvalidData)
		return
	}
	fresh, err := argosecrets.BuildSecretConfigJSON(spec)
	if err != nil {
		fail("build_config", audit.ReasonInvalidData)
		return
	}
	mgr := argosecrets.NewManager(r.deps.ArgoClient, r.namespace)
	if err := mgr.RenewOwnedBearerToken(ctx, name, expected, fresh); err != nil {
		stage := "write"
		switch {
		case errors.Is(err, argosecrets.ErrRepairOwnershipChanged):
			stage = "ownership_changed"
		case errors.Is(err, argosecrets.ErrRenewalConfigChanged),
			errors.Is(err, argosecrets.ErrRepairSecretChangedUnderneath):
			stage = "changed_underneath"
		case errors.Is(err, argosecrets.ErrRepairSecretMissing):
			stage = "secret_missing"
		}
		fail(stage, audit.Classify(err))
		return
	}

	recordWrite("updated")
	r.clearTokenRenewalTrouble(name)
	log.Info("[clusterreconciler] connection token renewed",
		"cluster", name, "namespace", r.namespace)
}

// storedShape is what the read-only check before a mint found.
type storedShape int

const (
	// shapeNotChecked: the backend cannot say what it stores without a mint,
	// so the check runs after the mint instead, as before.
	shapeNotChecked storedShape = iota
	// shapeSame: the stored details build exactly the live config with the
	// old token, so only the token would change.
	shapeSame
	// shapeChanged: the connection changed. No mint.
	shapeChanged
	// shapeUnread: the stored details could not be read. No mint either: the
	// mint reads the same details and would fail the same way.
	shapeUnread
	// shapeGone: the store says the details are not there at all.
	shapeGone
)

// storedShapeMatches reads the cluster's stored details WITHOUT minting
// (StoredConnectionFacts) and checks that, with the old token put in, they
// build exactly the live config. It builds the spec the same way
// ConnectionCredentialSpecForWrite does, so a renewal that would only change
// the token passes, and anything else is "changed".
func (r *Reconciler) storedShapeMatches(entry models.ManagedClusterEntry, live *corev1.Secret, oldToken string) storedShape {
	vault := r.vault()
	if vault == nil {
		return shapeNotChecked
	}
	if _, isArgo := vault.(*providers.ArgoCDProvider); isArgo {
		// The ArgoCD reader's "stored details" are the live Secret itself, so
		// comparing them with the live Secret proves nothing.
		return shapeNotChecked
	}
	reader, ok := vault.(providers.StoredConnectionFactsProvider)
	if !ok {
		return shapeNotChecked
	}
	facts, err := reader.StoredConnectionFacts(entry.CredentialLookupKey())
	if err != nil {
		if credsafe.IsNotFound(err) {
			return shapeGone
		}
		return shapeUnread
	}
	if facts == nil {
		// Nothing to say read-only: fall back to the check after the mint.
		return shapeNotChecked
	}
	if facts.Server != string(live.Data["server"]) {
		return shapeChanged
	}
	expected, err := argosecrets.BuildSecretConfigJSON(argosecrets.ClusterSecretSpec{
		Name:     entry.Name,
		Server:   facts.Server,
		Region:   entry.Region,
		RoleARN:  r.effectiveRoleARN(entry),
		Token:    oldToken,
		CertData: base64.StdEncoding.EncodeToString(facts.CertData),
		KeyData:  base64.StdEncoding.EncodeToString(facts.KeyData),
		CAData:   base64.StdEncoding.EncodeToString(facts.CAData),
	})
	if err != nil || expected != string(live.Data["config"]) {
		return shapeChanged
	}
	return shapeSame
}

// rememberDesired keeps the cluster list this pass read from Git, for a
// later pass that cannot read it (LO-104).
func (r *Reconciler) rememberDesired(desired map[string]models.ManagedClusterEntry) {
	kept := make(map[string]models.ManagedClusterEntry, len(desired))
	for name, entry := range desired {
		kept[name] = entry
	}
	r.lastDesiredMu.Lock()
	defer r.lastDesiredMu.Unlock()
	r.lastDesired = kept
	r.noListWarned = false
}

// lastEKSTokenEntries returns the eks-token clusters of the last list a pass
// read from Git, by name. haveList is false when no pass has read Git since
// the start.
func (r *Reconciler) lastEKSTokenEntries() (entries []models.ManagedClusterEntry, haveList bool) {
	r.lastDesiredMu.Lock()
	defer r.lastDesiredMu.Unlock()
	if r.lastDesired == nil {
		return nil, false
	}
	for _, entry := range r.lastDesired {
		if entry.CredsSource == models.CredsSourceEKSToken && !entry.UserManagedConnection() {
			entries = append(entries, entry)
		}
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name < entries[j].Name })
	return entries, true
}

// warnNoListOnce reports whether the "no list yet" line should be written
// now: once per run of failures, until a pass reads Git again.
func (r *Reconciler) warnNoListOnce() bool {
	r.lastDesiredMu.Lock()
	defer r.lastDesiredMu.Unlock()
	if r.noListWarned {
		return false
	}
	r.noListWarned = true
	return true
}

// renewWithoutPassReason says why a pass renews outside its normal flow.
type renewWithoutPassReason int

const (
	// renewGitUnread: the pass could not read Git (or the file in it). It
	// lists the Secrets itself, and reads each one if that fails too.
	renewGitUnread renewWithoutPassReason = iota
	// renewSecretListFailed: the pass read Git but could not list the
	// Secrets. It reads each eks-token cluster's Secret on its own.
	renewSecretListFailed
)

// renewTokensFromLastList is how a pass that stopped early still keeps
// eks-token connections alive (LO-104). It goes through renewEKSTokenIfOld
// for each eks-token cluster of the last list read from Git, with the live
// Secret, so every rule in the file comment still holds.
func (r *Reconciler) renewTokensFromLastList(ctx context.Context, reason renewWithoutPassReason) {
	log := logging.LoggerFromContext(ctx)
	entries, haveList := r.lastEKSTokenEntries()
	if !haveList {
		if reason == renewGitUnread && r.warnNoListOnce() {
			log.Warn(TokenRenewalNoListLog, "namespace", r.namespace)
		}
		return
	}
	if len(entries) == 0 {
		return
	}
	if reason == renewGitUnread {
		log.Info(TokenRenewalFromLastListLog, "clusters", len(entries), "namespace", r.namespace)
	}

	var listed map[string]*corev1.Secret
	if reason == renewGitUnread {
		if existing, _, err := r.listManagedSecretsWithDuplicates(ctx); err == nil {
			listed = existing
		}
	}
	mgr := argosecrets.NewManager(r.deps.ArgoClient, r.namespace)
	for _, entry := range entries {
		var live *corev1.Secret
		if listed != nil {
			if live = listed[entry.Name]; live == nil {
				// No connection yet: nothing to renew. Creating one is the
				// normal pass's job, with Git read.
				continue
			}
		} else {
			secret, err := mgr.GetClusterSecret(ctx, entry.Name)
			if err != nil {
				if !apierrors.IsNotFound(err) {
					// Fixed words only, same as every other renewal line.
					log.Warn("[clusterreconciler] connection token renewal failed — nothing was written",
						"cluster", entry.Name, "namespace", r.namespace, "stage", "read_secret")
				}
				continue
			}
			live = secret
		}
		r.renewEKSTokenIfOld(ctx, entry, live)
	}
}
