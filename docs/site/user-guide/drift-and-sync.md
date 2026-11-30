# GitOps Drift Detection and Self-Heal

Sharko is a GitOps agent for managing Kubernetes cluster registrations and addon labels through Git. For **Sharko-managed clusters**, Sharko now detects when the live cluster Secret's addon labels drift from what Git declares, reports an **OutOfSync** state, shows you exactly what changed, and optionally re-applies the Git-desired state.

This page covers how drift detection works, what you see in the UI, and the opt-in self-heal behavior.

## Two connection types

How drift is handled depends on who created the ArgoCD cluster Secret:

| Connection type | Who owns the Secret | Behavior |
|-----------------|---------------------|----------|
| **Self-managed** (`connectionManagedBy: user`) | You created the cluster Secret yourself, outside Sharko. Sharko only adds its addon labels. | Sharko already puts its addon labels back by itself, and warns you if it's fighting repeated reverts. This behavior is unchanged. |
| **Sharko-managed** | Sharko created the cluster Secret when you registered the cluster (the default registration flow). | **This is where the v3.0.0 drift detection applies.** Sharko now compares Git-desired addon labels vs live labels, reports **OutOfSync** when they differ, shows the drift diff, and can optionally self-heal. |

The rest of this page focuses on **Sharko-managed clusters** — that's where the new drift/sync surface applies.

## What is OutOfSync?

For a Sharko-managed cluster, Sharko works out which addon labels the cluster should have from Git and compares them with the addon labels on the live ArgoCD cluster Secret. On a v4 repo the source in Git is the cluster's addon file, `cluster-addons/<cluster>.yaml`: every addon with `enabled: true` should have the label `addons.sharko.dev/<addon>=enabled`. On a repo in the older layout it is the cluster's entry in `managed-clusters.yaml`.

- **Synced**: the live addon labels match what Git declares (or the cluster has no addons enabled, so there's nothing to compare).
- **OutOfSync**: one or more addon label keys were **added**, **removed**, or **changed** outside Git — for example, if someone edited the ArgoCD Secret directly via `kubectl` or the ArgoCD UI.

**What gets compared:** only Sharko's addon label keys (the ones under the `addons.sharko.dev/` prefix that say which addons are enabled). Ownership bookkeeping labels like `app.kubernetes.io/managed-by` are excluded from drift detection — they're Sharko internals, not part of your declared configuration.

**What does NOT get compared:** Secret Data (the actual kubeconfig), annotations, or non-addon labels. Drift detection is scoped to addon labels only.

**The pill shows the last check, not this second.** Sharko checks in the background on its own schedule. **Synced** and **No differences** describe the state at the last check. The pill says so itself ("as of the last check, <when>"), and the field **Last checked** shows when that check ran. The **Diff** also shows when the check ran. For operators and admins, opening the Diff starts a new check. When nothing differs it says "No differences found at the last check — this secret's addon labels matched Git." That sentence only shows after a check that worked. After a check that failed the Diff says "The last check failed, so Sharko does not know whether this secret's addon labels match Git." and after a check that was skipped it says "The last check did not compare this secret's addon labels with Git.", each with the reason under it. A label changed a few seconds ago may not show yet, and on a v4 repo a changed addon label is usually put back before you can look at it (see below).

!!! danger "Taking an addon label off by hand uninstalls the addon"
    The label `addons.sharko.dev/<addon>=enabled` on the cluster Secret is what tells ArgoCD to run the addon on that cluster. If you remove it (or change `enabled` to anything else) with `kubectl`, ArgoCD deletes the addon's Application and its pods almost at once. On a v4 repo Sharko puts the label back on its next check, and ArgoCD then installs the addon again from scratch, with a new pod. To turn an addon off on purpose, switch it off in Git (`sharko disable-addon`, or **Add addon** and the toggles on the cluster page), not on the Secret.

## Seeing drift in the UI

The cluster detail page has a **Cluster secret sync** area (added in v3.0.0) that consolidates the sync status, the Sync action, and the drift diff:

- **Synced** (green): Git and live labels match. No drift to show.
- **OutOfSync** (amber): Git and live labels differ. A read-only diff appears below the status pill, showing which label keys were added (green lines), removed (red lines), or changed (both).
- **Sync failed** (red): Sharko tried to sync but encountered an error (check the cluster logs or diagnostics).
- **Reconciling** (blue): a sync you triggered from this page is still running — wait a moment. This is shown only while your own request is in flight; Sharko does not keep a stored "Reconciling" state.

The drift diff uses the same rendering style as the [Preview Changes](clusters.md#preview-changes-before-a-pr-opens) diff: green for additions, red for removals. Unlike the preview diff (which shows a proposed PR's content), this is a **live state diff** — Git-desired on one side, live cluster state on the other.

**Secret values are never shown.** The diff only exposes label keys and values — no secret Data, no kubeconfig, no credentials.

**Who can see what:** The sync status pill and read-only drift diff are visible to all users (including viewers). Only the **Sync now** action button is restricted to admins and operators — viewers can see when a cluster is OutOfSync and what drifted, but cannot trigger the sync. A viewer's Diff shows the answer of the last check and does not start a new one.

## The Sync action

The **Sync** button (or the automatic reconciliation tick, if self-heal is enabled) re-applies the Git-desired addon labels to the cluster Secret. This mirrors [ArgoCD's own Sync action](https://argo-cd.readthedocs.io/en/stable/user-guide/sync-options/), but for Sharko's cluster registration and addon labels rather than ArgoCD application manifests.

**What Sync does:**

1. Reads the cluster entry from `managed-clusters.yaml` (the Git truth).
2. Computes which addon labels should exist based on that entry.
3. Fully converges those labels onto the live ArgoCD cluster Secret — **only Sharko's addon label keys (those under `addons.sharko.dev/`) are touched**. This means addon labels that Git declares are added or updated, and addon labels that Git no longer declares are **deleted** from the live Secret (not left behind). Secret Data, annotations, and other labels remain unchanged.

**Honest reporting:** After a Sync (manual or automatic), Sharko re-reads the cluster Secret to verify the live state actually converged. It only reports **Synced** (or "drift corrected") if the live addon labels genuinely match what Git declares. If any drift remains after the write — for example, if a parallel process reverted the change, or if the ownership label was lost — Sharko reports **Sync failed** with the residual drift, never a false success.

**What Sync does NOT do:**

- Sync does NOT overwrite Secret Data (the kubeconfig).
- Sync does NOT touch annotations, or labels whose key has a `/` in it (other tools' labels, such as `app.kubernetes.io/instance`). A plain label that Git does not name is taken off, unless a take over kept it.
- Sync does NOT block out-of-band edits at write time. This is **enforcement-by-reconcile**, not an admission webhook. If someone edits the Secret directly, that edit succeeds — Sharko detects the drift and reverts it on the next reconcile tick (always for addon labels on a v4 repo, otherwise if self-heal is on), but it doesn't prevent the write.

Clicking **Sync** triggers an immediate reconciliation for that cluster. If you don't click Sync, Sharko checks on its own anyway — so drift is spotted and corrected on the next check (always for addon labels on a v4 repo, otherwise if self-heal is on).

## Self-heal: what the setting does, and what it does not

There are two kinds of label drift, and Sharko treats them differently.

**Addon labels on a v4 repo — always put back.** On a v4 repo, the addon labels (`addons.sharko.dev/<addon>`) are how an enabled addon reaches the cluster at all. Sharko writes them from `cluster-addons/<cluster>.yaml` after every merge, and on every check it compares them again. If the labels on the Secret differ from the file, Sharko puts them back on that same check. **The self-heal setting does not change this**: it is on even when `managed_cluster_self_heal` is off. A label that was removed, added or changed by hand is back after the next check. The cluster is **OutOfSync** only for that short time, and only if you look in that moment.

If Sharko cannot read a cluster's addon file in Git, it leaves all of that cluster's labels alone on that check, even with self-heal on, and records the check as `skipped`. The cluster page then shows **Skipped** beside **Add-on choice**, and **Last checked** gives the reason. The **Diff** says the last check did not compare the labels, with the reason under it.

**Any other drift — only when the setting is on.** For label drift that does not involve an addon label, and for every repo in the older layout, Sharko by default only **detects and warns**: the cluster stays **OutOfSync** until you click **Sync**. You can turn automatic correction on with the `managed_cluster_self_heal` setting (admin-only). When it is on, Sharko re-applies the Git-desired labels on every check.

**Default behavior (setting off), older layout and non-addon labels:**

- Sharko detects drift and reports **OutOfSync**.
- The cluster page shows the drift diff.
- You click **Sync** when you're ready to revert the drift.

**With the setting on:**

- Sharko detects drift and reports **OutOfSync** (same as above).
- On the next check (~30s), Sharko automatically re-applies Git-desired addon labels.
- The cluster returns to **Synced** without manual action.

Self-heal never touches Secret Data, annotations, or labels whose key has a `/` in it. It makes the plain labels and the addon labels match Git.

!!! info "Self-heal is NOT an admission webhook"
    Self-heal is enforcement-by-reconcile — an out-of-band edit to the cluster Secret succeeds at write time, and Sharko reverts it on the next check. It does NOT block the write. An admission-webhook-based hard lock is a future consideration (V3+ backlog), not part of v3.0.0.

## Self-managed vs Sharko-managed summary

| Aspect | Self-managed (`connectionManagedBy: user`) | Sharko-managed (default) |
|--------|-------------------------------------------|--------------------------|
| **Who created the ArgoCD cluster Secret** | You, outside Sharko. | Sharko, when you registered. |
| **Drift detection** | N/A — Sharko already self-heals addon labels every tick. | **Synced / OutOfSync** reported in UI (v3.0.0+). |
| **Drift diff** | N/A | Read-only diff of Git-desired vs live addon labels. |
| **Self-heal behavior** | Always on (pre-existing behavior, unchanged in v3.0.0). Sharko re-applies addon labels every ~30s and warns after repeated fights. | **Addon labels on a v4 repo: always put back, the setting is not asked.** Other drift, and the older layout: opt-in, default OFF. Enable via `managed_cluster_self_heal` setting. |
| **What Sharko touches** | Only addon labels (never Data/annotations). | Only addon labels (never Data/annotations). |

## Limitations and honest framing

- **Labels only.** Drift detection and self-heal apply to labels only — not Secret Data (the kubeconfig itself), not annotations. On a v4 repo, a plain label that the cluster's entry in `managed-clusters.yaml` names is put on the Secret on the next check. A plain label put on the Secret by hand, which Git does not name, shows as a difference. Sharko takes it off the next time it writes the cluster's labels, also with self-heal off. To keep it, put it in Git. Labels kept from a take over stay. Each row of `puts_back_on_its_own` in the managed secrets answer already counts the setting, so a v4 row can say `true` while the setting is off. This field was called `self_heals` before. The old name is still sent for now.
- **Connection Data changes are never applied automatically.** Git is the source of truth for the connection definition. Credential values are resolved from the referenced provider during reconciliation and are never stored in Git. Sharko owns and maintains the rendered ArgoCD cluster Secret; ArgoCD consumes it. But automatic sync is deliberately disabled for the sensitive fields: on the connection page, **Check again** compares the live connection details against what the Git definition, with its credential reference resolved, says they should be — read-only, no write, no self-heal. If they differ, an admin clicks **Repair connection** to deliberately apply the reviewed state: a manual write pinned to the commit shown at check time, never a background reconcile and never automatic. Only the addon labels converge on Sharko's own schedule.
- **Ownership during self-heal: adopted clusters stay guests.** When Sharko self-heals a cluster it **owns** (Sharko created the Secret — it carries `app.kubernetes.io/managed-by: sharko`), it preserves and defensively re-applies its ownership label. When a cluster's Secret is **adopted** (another owner created it — e.g. a Helm chart or an ArgoCD Application manages that Secret, and Sharko is a guest on it), Sharko's self-heal converges only its own addon label keys and **never stamps its own ownership label** or touches the other owner's labels, annotations, or Data. Adopting a cluster does not make Sharko claim the Secret — Sharko stays a well-behaved guest and only keeps its addon labels correct.
- **Enforcement-by-reconcile, not a hard lock.** An out-of-band edit to the cluster Secret is detected and reverted on the next check (always for addon labels on a v4 repo, otherwise only if self-heal is on), but it's not blocked at write time. An admission webhook for hard locking is a V3+ backlog item, not part of v3.0.0.
- **Self-managed clusters already self-heal.** The v3.0.0 drift detection surface (OutOfSync state, drift diff, opt-in self-heal) applies to **Sharko-managed clusters** only. Self-managed clusters continue to use the pre-existing self-heal behavior (always on, with fight detection).

## What's next

Once Sharko reports **Synced**, the cluster's addon labels match Git. Changes to addon labels (adding or removing addons via the UI or CLI) still go through a pull request — Sharko never mutates the GitOps repository directly. The sync surface only applies to the live ArgoCD cluster Secret, not to Git content.

For more about how Sharko manages clusters and addons through Git, see:

- [Managing Clusters](clusters.md) — registration, connection types, credentials
- [Managing Addons](addons.md) — enabling, upgrading, per-cluster values
- [Status Vocabulary](status-vocabulary.md) — what each status name and color means
