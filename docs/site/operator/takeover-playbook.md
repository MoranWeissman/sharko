# Taking Over a Fleet That Is Already Running

> **Not yet tried on a real set of clusters.** Every step below is part
> of Sharko today and has tests, but nobody has yet run this whole recipe
> on a real fleet that was already running ("brownfield": a fleet set up
> before Sharko came along). Treat the "what you will see" notes as what
> we expect, not what we watched happen.

Most people who find Sharko already have ArgoCD running. They have a
cluster secret per cluster, a handful of ApplicationSets, and addons
deployed to real workloads. The question is never "how do I start from
scratch" — it is **"how do I hand this over without breaking anything?"**

This is that recipe. It is written so you can do one cluster, stop, look
around, and come back tomorrow for the next one.

## Who owns the connection

**Sharko owns cluster connections.** That is the normal, supported way. When Sharko registers a cluster, it creates the ArgoCD cluster Secret and keeps its credentials up to date.

- **Adopt** and **Take ownership** are for connections that already exist and that nothing else keeps managing. For example, a connection you made by hand, with `argocd cluster add`, or with a script you ran one time.
- **A connection that a GitOps tool keeps managing is not supported.** That means an ArgoCD Application, External Secrets, or any other controller that writes the Secret again and again.
- Sharko refuses some of these. It stops when the Secret carries another tool's ownership label, or an ArgoCD mark that clearly shows an Application renders this exact Secret. It does not look for External Secrets, so it may not notice it. Details are in [Managing Cluster Connections Yourself](self-managed-connections.md).

!!! warning "Anything else that manages the connection Secret can fight with Sharko"
    Sharko puts its addon labels on the connection Secret. If something else also manages that Secret (External Secrets, an ArgoCD Application, Terraform, a script), it may remove those labels each time it writes the Secret. Sharko checks the Secret again and again and puts the labels back. Then the two undo each other, and addons can be removed and put back again. If that Application uses `syncOptions: [Replace=true]`, or sets one of Sharko's addon label keys, it is worse. See [Managing Cluster Connections Yourself](self-managed-connections.md).

## The promise, up front

- **Nothing is deleted before you say so.** Not the cluster secret, not
  a label, not an Application. Every step that changes anything asks
  first and tells you what it will change.
- **The cluster keeps its name and its address.** Taking over does not
  rename anything, does not move anything, and does not re-point ArgoCD
  at a different API server.
- **The connection is never absent, not even for a moment.** The
  handover is a single edit to the secret that is already there — not a
  delete followed by a create. ArgoCD never sees the cluster disappear.
- **Values are copy-paste.** Whatever `values:` block your addon has in
  its current Helm release or Application, you paste it into Sharko's
  values file unchanged. There is no conversion, no new schema, no
  translation layer. If it worked in Helm, it works here.
- **You can stop at any step.** Each step leaves a working fleet.

## Before you start

You need:

- Sharko installed in the same cluster as ArgoCD, from the Sharko chart
  (the takeover checks need to read ApplicationSets, and the chart is
  what grants that).
- A repo in the v4 layout. If Sharko says your repo needs migrating,
  do that first — takeover writes the v4 files and nothing else.
- An admin role in Sharko. The checks are open to operators; the
  handover itself is admin-only.

---

## Step 0 — Make deletion safe first

**Do this before anything else, and do it for the whole fleet, not just
the cluster you are starting with.**

An ApplicationSet decides which clusters it deploys to. When a cluster
stops matching it, the default behaviour is to delete the Application it
generated — and deleting an Application prunes everything that
Application installed. That is the one way a takeover can hurt you, and
it is entirely avoidable.

For each ApplicationSet you care about, set **one** of these:

```yaml
apiVersion: argoproj.io/v1alpha1
kind: ApplicationSet
spec:
  syncPolicy:
    # Either: the Application may go away, but what it installed stays.
    preserveResourcesOnDeletion: true
```

```yaml
spec:
  syncPolicy:
    # Or: never delete Applications at all.
    applicationsSync: create-update   # or create-only
```

Then run the preflight (step 2) and confirm the ApplicationSet check
comes back green. That check exists purely so you do not have to audit
this by hand.

!!! note "Why this is step 0 and not step 4"
    Doing this first means every later step is reversible. Doing it
    later means there is a window where a mistake costs you workloads.

---

## Step 1 — Parity check

Before Sharko owns anything, make sure Sharko's picture of the cluster
matches reality.

1. Go to **Clusters**. A line above the list says how many clusters
   ArgoCD already knows that Sharko does not manage yet. Click it (you
   need the admin role) and pick the cluster from **Discovered
   clusters**. The list has no link to the cluster's own page. If you
   know the name, type the page address in your browser
   (`/clusters/<name>`). That page says **Sharko doesn't manage this
   cluster yet**. Sharko can see the cluster, but does not manage it.
2. Compare what ArgoCD is deploying there with what you expect. The
   preflight in the next step gives you the full list, but do this with
   your own eyes too.
3. Note anything deployed outside ArgoCD (a plain `helm install`, a
   `kubectl apply`). Those are unaffected by everything below, but they
   are the things people forget they have.

Nothing has changed yet.

---

## Step 2 — Preflight

On the cluster's page, choose **Take ownership**. The same button is in
the **Discovered clusters** list: pick the cluster there with its round
button, then click **Take ownership of <name>** under the list. The
dialog opens on four checks:

| Check | What it answers |
|---|---|
| Who owns this cluster's connection today | Is another tool — or another ArgoCD application — writing this cluster secret? |
| What happens if this cluster stops matching an ApplicationSet | Which ApplicationSets would delete workloads? (step 0) |
| What is running on this cluster right now | The full list of Applications pointed at it |
| Whether the name is already taken | Does Sharko already have a cluster with this name? |

From the API:

```bash
curl -s -H "Authorization: Bearer $SHARKO_TOKEN" \
  "$SHARKO_URL/api/v1/clusters/prod-eu/takeover/preflight" | jq
```

Each finding tells you what it means and what to do about it, in words.
There are three outcomes:

- **Green** — nothing to do, carry on.
- **Warning** — you have to read it and tick a box saying you have.
  Warnings do not stop you; they stop you doing it *by accident*. The
  ownership check warns, for example, when nothing claims the
  connection — Sharko can only see markers, so it asks you to confirm
  nothing else manages it rather than assuming.
- **Blocked** — the takeover is refused until you fix it, and no
  tick-box gets you past it. The blocking cases: there is no connection
  to take over; that name already belongs to a different cluster (or
  Sharko could not read its own cluster list to check); and **another
  tool owns the connection** — its ownership label names another
  manager, or an ArgoCD application provably renders this exact secret
  from Git. For that last one, stop the old manager first — and remove
  its ownership marker from the secret, because the label does not fall
  off just because the tool was turned off — then run the check again.

**Fix something, then hit "Check again."** The same check turns green in
place. That loop is the point of the preflight — it is a read, it writes
nothing, and you can run it as many times as you like.

---

## Step 3 — The secret swap

This is the handover. Sharko becomes the owner of the ArgoCD cluster
secret that is already there, but only after your pull request is
merged.

Before you confirm, the dialog lists **every label currently on that
secret that came from the previous owner**, and — for each one — which
ApplicationSets pick clusters using it. Those labels are carried over
unchanged by default. Read that list. It is the thing that decides
whether anything notices the handover.

Confirm, and Sharko:

1. Opens a pull request adding the cluster to `managed-clusters.yaml`
   and creating an empty `cluster-addons/<name>.yaml`.
2. Puts one small mark on the cluster secret, so it can find that pull
   request later. Nothing else about the secret changes now. The owner
   is still the previous owner.
3. When the pull request is merged, edits the existing cluster secret
   **in place**: adds its own ownership marker, keeps every label that
   was already there, and does not touch the credentials or the server
   address.

If the pull request is closed without a merge, Sharko takes its mark off
the secret and changes nothing else. It works the same way as adopt. Until
the merge, the change is listed under **Pending Changes** on the Clusters
page. The command line says `PR opened, waiting for merge:` and exits 0
while it waits.
If you run the take over again while that pull request is still open,
Sharko does not open a second one. It tells you the take over is already
waiting in that pull request, and gives you its link. If the cluster is
already in `managed-clusters.yaml` and has its addon file, no pull
request is opened at all. The comment lines at the top of
`managed-clusters.yaml` stay where they are.

### The note that protects the old labels

While it does that, Sharko writes down the exact list of labels it
carried over, as an annotation on the same secret:
`sharko.dev/takeover-preserved-labels`.

That note is what keeps those labels safe. It is how the rest of Sharko
knows those labels are not its own. So the connection check (the page that
compares the live secret with Git) does not report them as something to
fix, and a re-sync does not take them off. Please do not edit or delete
the note by hand. If it does go missing, run the takeover again on that
cluster. Sharko sees the note is gone, writes it back, and changes nothing
else.

Two things to know about that re-run:

- **It only writes the note back on a connection that came from somewhere
  else**, one Sharko adopted or took over. On a connection Sharko set up
  itself there was no previous owner, so there is nothing to write down.
  A re-run leaves the note out on purpose.

    Why this matters: an addon label from an older (v3) Sharko is just the
    addon name, like `datadog`. That looks exactly like somebody else's
    label, like `env`. If Sharko wrote those into the note, it would mark
    its own addon labels as "hands off". It would then stop switching
    those addons on and off for that cluster.

- **A label can end up both in the note and in Git.** Then the two
  disagree about who owns that label. Sharko keeps its promise and leaves
  the label alone: it does not compare it and does not change it.

    So the connection page lists that label under **Not checked**, and
    does not say the connection is synced. That is Sharko telling you the
    truth, not a warning you can ignore. To fix it, decide who owns the
    label. Either take it out of the note, or stop declaring it in Git.

### The ordering, and why

The new secret has to keep the same name as the old one, and two secrets
cannot share a name in a namespace. So "create the new one first, then
delete the old" is not available — it would have to delete first, and in
that gap ArgoCD would drop the cluster and every Application pointed at
it would go to an unknown state.

So the swap is a single in-place edit of the one object that is already
there, made after the merge. There is no gap. If the pull request is
closed, the only thing to undo is the small mark, and Sharko takes it off
for you.

### Downtime, honestly

**Expected downtime: none.** The cluster secret is never absent, its
credentials never change, and no Application is touched. ArgoCD does not
resync anything as a result of the swap.

Two caveats worth stating plainly:

- If another ArgoCD application still renders this cluster secret from
  Git, its next sync would fight Sharko over it. When the preflight can
  prove that is the case, it blocks the takeover outright; when it only
  suspects it, it warns. Either way: deal with it at the source — stop
  the other application rendering this secret. Do **not** hide it
  with an `ignoreDifferences` rule on that application. That hides the
  fight without stopping it. See
  [Managing Cluster Connections Yourself → When another ArgoCD
  Application also renders this
  secret](self-managed-connections.md#when-another-argocd-application-also-renders-this-secret).
- Adding an ApplicationSet label later (step 4) *does* cause ArgoCD to
  act. That is a deliberate, separate step, one addon at a time.

### The Helm-CLI variant

If you installed Sharko with `helm install` and prefer the command line
throughout, the same handover is available from the API with no UI at
all:

```bash
# 1. Read the checks. Note the id of anything that comes back a warning.
curl -s -H "Authorization: Bearer $SHARKO_TOKEN" \
  "$SHARKO_URL/api/v1/clusters/prod-eu/takeover/preflight" \
  | jq '.summary, (.findings[] | {id, status, title})'

# 2. See the plan without changing anything.
curl -s -X POST -H "Authorization: Bearer $SHARKO_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"dry_run": true}' \
  "$SHARKO_URL/api/v1/clusters/prod-eu/takeover" | jq '.message, .dry_run'

# 3. Do it. Name every warning you read, by the id the checks gave it.
curl -s -X POST -H "Authorization: Bearer $SHARKO_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"yes": true, "acknowledged_findings": ["appset-deletion-safety"]}' \
  "$SHARKO_URL/api/v1/clusters/prod-eu/takeover" | jq
```

The checks are run again on step 3, on that moment's reading of the
world. If a warning turned up in the meantime — somebody pointing an
ApplicationSet at this cluster while you were reading — the call comes
back refused and names it, so you read that one too before going ahead.

Add `"preserve_legacy_labels": false` only if you already know nothing
selects on the old labels. Leaving it out keeps them, which is the safe
default.

---

## Step 4 — Adopt the addons, one at a time

The takeover turns nothing on. Your addons are still deployed by
whatever deployed them before. Now you move them across, one addon per
cluster, at your own pace.

For each addon:

1. **Copy the values across.** Take the `values:` your current release
   uses and paste it into Sharko's values file for that addon — global
   values if the whole fleet should get them,
   `values/clusters/<cluster>/<addon>.yaml` if this cluster is
   different. No conversion. Same YAML.
2. **Check the chart version matches** what is deployed today. If it
   does not, Sharko will upgrade it the moment you enable it — decide
   whether you want that now or later.
3. **Enable the addon on the cluster** in Sharko. That opens a pull
   request; merging it is what makes ArgoCD act.
4. **Watch one sync**, confirm the Application is Healthy and Synced,
   then remove the old deployment path (the old Application, or the old
   `helm release`) so two things are not managing the same workload.
5. Move to the next addon.

Do not batch this. One addon, one merge, one look.

---

## Step 5 — Drop the old labels

Once every addon on the cluster is running through Sharko, the labels
you carried over in step 3 have usually done their job. Removing them is
its own explicit action, with its own confirmation:

Open the cluster and choose **Remove the old labels**. Sharko lists what
it would remove and — by name — every ApplicationSet that still picks
clusters using one of those labels, and what each of those would do if
this cluster stopped matching. You tick a box saying you have read that,
then confirm.

```bash
# Dry run first — this is what produces the warnings and their ids.
curl -s -X POST -H "Authorization: Bearer $SHARKO_TOKEN" \
  -H 'Content-Type: application/json' -d '{"dry_run": true}' \
  "$SHARKO_URL/api/v1/clusters/prod-eu/takeover/legacy-labels/drop" \
  | jq '.warnings, .warning_ids'

# Then, having read them, send those ids back.
curl -s -X POST -H "Authorization: Bearer $SHARKO_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"yes": true, "acknowledged_findings": ["appset:legacy-addons"]}' \
  "$SHARKO_URL/api/v1/clusters/prod-eu/takeover/legacy-labels/drop" | jq
```

**This is the step where step 0 matters most.** If an ApplicationSet
still selects one of these labels and you did not make it deletion-safe,
removing the label is what deletes the workloads. Sharko warns you and
names it. With step 0 done, that warning cannot cost you anything.

Some labels are never removable here: ArgoCD's own marker that makes the
secret count as a cluster, Sharko's ownership marker, and Sharko's addon
labels. Asking to remove any of those is refused with an explanation.

There is no rush. Leaving the old labels in place indefinitely is
perfectly fine — nothing degrades.

---

## Then: the next cluster

Go back to step 1. Step 0 you only do once (it is fleet-wide); steps 1
through 5 you repeat per cluster.

---

## Unregistering, later

If you ever want a cluster out of Sharko, the removal shows you its
consequences before it does anything:

```bash
curl -s -H "Authorization: Bearer $SHARKO_TOKEN" \
  "$SHARKO_URL/api/v1/clusters/prod-eu/unregister/consequences" | jq
```

It reads out what leaves the repo, what happens to the ArgoCD
connection, what is deployed there right now, and which ApplicationSets
may react to the labels the takeover carried over. Nothing is deleted
until you send the removal itself with an explicit confirmation.

Two promises the removal keeps:

- **If you want the cluster out of Sharko but want ArgoCD to keep
  talking to it**, ask for `"cleanup": "git"`. Sharko drops its own
  records and keeps the connection. It only takes its own label off it.
  To read the consequences of that removal first, add `?cleanup=git` to
  the address above.
- **Sharko only ever deletes a connection it owns.** A full removal
  deletes the ArgoCD connection secret only when it carries Sharko's
  ownership label. If the label is missing, names another tool, or
  cannot be read, the secret stays and the response says so — doubt
  means leave it alone.

## See also

- [Managing Cluster Connections Yourself](self-managed-connections.md)
  — for connections you would rather keep authoring by hand.
- [If You Remove Sharko (no lock-in)](removing-sharko.md) — the same
  honesty, at the whole-install level.
- [Reference — Cluster Reconciler](cluster-reconciler.md) — what keeps
  the labels in step with Git once a cluster is yours.
