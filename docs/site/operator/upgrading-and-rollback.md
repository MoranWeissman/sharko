# Upgrading and Rolling Back

This page shows how to move Sharko to a newer v4 release, how to go back
to the version you had, and what is kept or lost when the Sharko pod
restarts.

Only v4 releases are supported (see [what we tested and current limits](../technical-preview.md)). If you still run an older line, do not upgrade it
in place. Install v4 fresh with the [installation guide](installation.md),
and then [migrate your repo](migrating-to-the-new-format.md).

## What you'll do

1. Read the release notes for the version you are moving to.
2. Upgrade the Sharko chart with `helm upgrade`.
3. If the new release ships a newer engine, move the engine pin in your
   repo.

What you need:

- The values file you installed with (in this guide, `sharko-values.yaml`).
- Helm 3, and access to the `sharko` namespace.
- The version number you want. The
  [releases page](https://github.com/MoranWeissman/sharko/releases) lists
  them, with notes for each one.

## Only one Sharko runs

Sharko runs as one pod. The chart ships `replicaCount: 1`. Leave it at 1.
Sign-ins live in that one pod's memory, so a second copy would sign
people out at random and do the same background work twice against the
same repo. See [the current limits](../technical-preview.md).

This also keeps upgrades simple: there is one Sharko to upgrade, and you
upgrade it in one step. Never let an older Sharko read a repo that a
newer one has already written to.

## Upgrade Sharko

Pick the version, then run:

<!-- verify: sharko-upgrade -->
```bash
helm upgrade sharko oci://ghcr.io/moranweissman/sharko/sharko \
  --version 4.2.2 \
  -n sharko \
  -f sharko-values.yaml
```

Change `4.2.2` to the version you want. Always pass `-f` with your values
file. Without it, Helm goes back to the chart's defaults for anything you
had set.

What happens while it runs:

- The chart does not set its own update strategy, so Kubernetes uses its
  default. It starts the new pod first. When the new pod is ready, it
  stops the old one.
- The UI and API stay reachable, but everyone who was signed in has to
  sign in again. Sign-ins are kept in memory and do not move to the new
  pod.
- Your addons are not touched. ArgoCD keeps deploying them from your repo
  the whole time.

Check that the new version is running:

<!-- verify: sharko-upgrade-check -->
```bash
kubectl get pods -n sharko
kubectl exec -n sharko deploy/sharko -- \
  wget -qO- http://localhost:8080/api/v1/health
```

The health answer includes `"version"`. It should show the version you
just installed.

**Upgrading from 4.0.x.** If `admin` still logs in with the password Sharko
made (the one in the Secret `sharko-initial-admin-secret`), Sharko now asks
for a new one at the next admin login. Pick your own there. Sharko then
deletes that Secret, because the password in it no longer works. If that
Secret is gone (you deleted it, or set `bootstrapAdmin.writeInitialSecret:
false`), Sharko cannot tell, so change the password yourself with
`sharko user passwd`.

## Move the engine pin

The engine is the small Helm chart that ArgoCD runs from your repo. It
creates one ApplicationSet per addon in your catalog, and those
ApplicationSets deploy your addons. Your repo says which engine version to
use in one file at the repo root: `sharko-engine.yaml`. That file is an
ArgoCD Application. The engine version is the `targetRevision` of its
`sharko-engine` chart source.

Upgrading Sharko does not change that file. Each Sharko release ships
with a matching engine version. When your repo pins an older one, move
the pin with a pull request.

Check the pin, then open the pull request:

<!-- verify: engine-pin-calls -->
```bash
# Compare the pin in your repo with the engine this Sharko ships with.
curl -s -H "Authorization: Bearer $SHARKO_TOKEN" \
  "$SHARKO_URL/api/v1/engine/pin" | jq

# See the change without opening anything.
curl -s -X POST -H "Authorization: Bearer $SHARKO_TOKEN" \
  -H 'Content-Type: application/json' -d '{"dry_run": true}' \
  "$SHARKO_URL/api/v1/engine/pin/upgrade" | jq

# Open the pull request.
curl -s -X POST -H "Authorization: Bearer $SHARKO_TOKEN" \
  -H 'Content-Type: application/json' -d '{}' \
  "$SHARKO_URL/api/v1/engine/pin/upgrade" | jq
```

The pull request changes only the `targetRevision` line. Nothing changes
in any cluster until the pull request is merged (by you, or by Sharko if
you turned on auto-merge). You can also make the same one-line
change yourself, in a normal pull request on `sharko-engine.yaml`.

Leave the other source in that file alone. Its `targetRevision` is your
Git branch (for example `main`), not the engine version.

## Roll back

To go back to the Sharko version you had before, use Helm's own history:

<!-- verify: sharko-rollback -->
```bash
# See the list of releases Helm remembers.
helm history sharko -n sharko

# Go back one step.
helm rollback sharko -n sharko

# Or go back to a given revision number from the list.
helm rollback sharko 3 -n sharko
```

Things to know before you roll back:

- If you also moved the engine pin, rolling back Sharko does not move it
  back. To undo it, revert that pull request in your repo.
- A newer Sharko can write a field into your repo files that an older
  Sharko does not know. When that happens, the older Sharko refuses to
  read the file and says why. It does not read the file as empty, and it
  does not delete anything. If you see this, upgrade again. See
  [Unrecognized Sharko apiVersion](#unrecognized-sharko-apiversion) below.
- As with an upgrade, everyone has to sign in again.
- Users and passwords. From 4.2.0 Sharko keeps them in the
  `sharko-auth-users` ConfigMap and the `sharko-auth` Secret, which
  Sharko makes itself. Helm does not hold a copy of them, so a rollback
  between 4.2.0 and a newer version, or an ArgoCD sync, leaves them as they
  are.
- Rolling back to 4.1.0 or older is different. Those versions keep users
  and the admin password in the chart, in the `sharko-users` ConfigMap and
  the `sharko` Secret. The rollback writes back the copy Helm saved with
  that old revision. So the old version comes up with the users and the
  admin password it had back then: users added later are missing, and an
  admin password you have since changed works again. Change the admin
  password again after such a rollback. Upgrading to 4.2.0 or newer again
  brings back the users and passwords you had on 4.2.0, because the rollback
  did not touch the `sharko-auth` objects. A password you
  picked on the old version after the rollback stops working then. The
  password that works is the one you last chose on 4.2.0 or newer.
- The first time 4.2.0 starts on an existing install, it copies your users,
  their roles and their password hashes from the old `sharko-users`
  ConfigMap and `sharko` Secret into the new objects, once. Nobody has to
  sign up again or pick a new password. The old objects are left in place.

## What survives a restart

An upgrade, a rollback and a plain pod restart all start a new Sharko
pod. This is what the new pod keeps and what it loses. Names below are for
a release called `sharko`; with another release name they start with that
name instead. A rollback to 4.1.0 or older is the one exception for users
and passwords, see [Roll back](#roll-back).

Kept (stored in Kubernetes, in the `sharko` namespace):

| What | Where it is kept |
|---|---|
| Users and their roles | the `sharko-auth-users` ConfigMap (made by Sharko, not by the chart) |
| Passwords (stored as hashes) | the `sharko-auth` Secret (made by Sharko, not by the chart) |
| API tokens (stored as hashes) | the `sharko-api-tokens` Secret |
| Git and ArgoCD connections, including your Git token (encrypted) | the `sharko-connections` Secret |
| Notifications you have cleared | the `sharko-notifications` ConfigMap |
| Pull requests Sharko is still waiting on | the `sharko-pending-prs` ConfigMap |
| Your clusters, catalog, addons and values | your Git repo |

Lost:

- **Sign-ins.** Everyone signs in again.
- **Activity History.** It is kept in memory only, and holds the last
  1000 entries. A restart starts it empty. See
  [Activity History](audit-log.md).

If you turned on `persistence.enabled`, anything Sharko keeps on disk
under `/app/data` is also kept. It is off by default.

## Settings removed in 4.2.0 {#settings-removed-in-420}

From 4.2.0 there is one setting for the ArgoCD namespace: the `argocdNamespace`
Helm value (default `argocd`). See
[Which namespace ArgoCD is in](configuration.md#which-namespace-argocd-is-in).
These settings did nothing, or did only part of the job, and are gone:

| Gone | What to do |
|------|------------|
| `clusterTest.argocdNamespace` | No template read it. Set `argocdNamespace` instead. |
| `clusterRegSource.type` and `clusterRegSource.argocdNamespace` | Sharko read them and did nothing. Delete them. The chart no longer sets the two environment settings that went with them. |
| `rbac.argocdNamespace` | Still works as the old name for `argocdNamespace`. Move to `argocdNamespace` when you can. |
| `SHARKO_ARGOCD_NAMESPACE` | Still works, with one warning at startup. Use `argocdNamespace`. |

If ArgoCD is not in `argocd`, also move the engine pin: the new engine chart
(0.5.0) takes the namespace. Run the pin move described above after you
upgrade.

## Error messages you may meet after an upgrade

Two checks protect your clusters when a repo file and the Sharko version
reading it do not match. Both are working as intended when you see them.

### Unrecognized Sharko apiVersion

Every Sharko repo file starts with an `apiVersion` line. Today that is
`sharko.dev/v1`. Sharko still reads the older `sharko.io/v1`.

If a file has a `sharko.*` apiVersion this Sharko does not know (for
example one written by a newer release), Sharko stops reading it and logs:

```
unrecognized Sharko apiVersion "sharko.dev/v2": this file was written by a
newer or unknown Sharko — refusing to guess how to read it ...
```

Sharko never treats such a file as empty. What to do: upgrade Sharko to a
version that knows the file. Do not edit the `apiVersion` by hand to hide
the error, unless you know the rest of the file has the right shape.

Files with no `apiVersion`, and files that are not Sharko's, are read as
before.

### Orphan sweep held

The cluster reconciler is the part of Sharko that runs in the background
and keeps ArgoCD's cluster secrets in line with your repo. Part of its job
is the orphan sweep: it deletes the ArgoCD cluster secret of a cluster
that was removed from `managed-clusters.yaml`.

The sweep refuses to run when all three of these are true at once:

1. `managed-clusters.yaml` reads as **zero** clusters,
2. the file is in Git and is **not empty**, and
3. at least one ArgoCD cluster secret that Sharko manages still exists.

That mix usually means the file was misread, not that you removed every
cluster. So Sharko deletes nothing. It skips the sweep, logs an error,
and adds an `orphan_sweep_held` entry to
[Activity History](audit-log.md). It checks again on every pass, so the
hold clears by itself once the files agree again.

What to do when you see `orphan_sweep_held`:

1. Open `managed-clusters.yaml` on the branch Sharko reads (by default
   `main`). Check its `apiVersion` and its contents. A file written by a
   different Sharko version is the most likely cause.
2. If the file is wrong, find what wrote it. Usually an older Sharko was
   run against the repo after a newer one. Upgrade it, or stop it.
3. If you really want zero clusters, remove the clusters through Sharko
   (that deletes their secrets as part of the removal), or delete the
   leftover secrets by hand. Once no Sharko-managed cluster secret is
   left, the check stops holding the sweep.

A fresh install is not affected. A missing `managed-clusters.yaml`, or an
empty one, never holds the sweep.

## Related pages

- [Installation](installation.md) — the first install.
- [Migrating a repo to the new format](migrating-to-the-new-format.md) —
  moving an older repo to the v4 layout.
- [Failure Mode Index](failure-mode-index.md) — search for your error
  message.
- [Cluster Reconciler](cluster-reconciler.md) — how the sweep and the
  ownership label work.
- [Managing Cluster Connections Yourself](self-managed-connections.md) —
  connections you manage yourself are never touched by the sweep.
