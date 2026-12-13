# CLI Commands

Full reference for all `sharko` commands.

## Authentication

### `sharko login`

Authenticate with a Sharko server. Stores the session token in `~/.sharko/config` (a file with no extension, readable only by you).

<!-- verify: cli-login -->
```bash
sharko login --server https://sharko.your-domain.com

# Non-interactive (CI/CD):
sharko login --server https://sharko.your-domain.com --username admin --password mypassword
```

| Flag | Description |
|------|-------------|
| `--server <url>` | Sharko server URL (required) |
| `--username <user>` | Username (prompted if not provided) |
| `--password <pass>` | Password (prompted if not provided) |

The saved token belongs to the server you logged in to. If you give another address with `--server`, the CLI does not send the token there. It stops with: "you are not logged in to ADDRESS. The saved login belongs to another Sharko server and is never sent anywhere else. Run 'sharko login --server ADDRESS' first."

When the user must pick a new password first, `sharko login` adds: "You must pick a new password before Sharko does anything else for you. Run: sharko user passwd". Until then every other command is refused.

### `sharko version`

Show the CLI version and the server version.

```bash
sharko version
# Sharko CLI: 4.0.8
# Server: https://sharko.your-domain.com (connected, 4.0.8, Kubernetes)
```

A build of a release says the plain number, for example `4.1.0`. A build from the main branch says the number of the last release, then `-dev+` and the commit, for example `4.1.0-dev+6f7f217`, so it does not look like the release.

---

## Initialization

### `sharko init`

Initialize the addons repository. Creates the initial folder structure and bootstrap Application in your Git repo via a PR.

<!-- verify: cli-init -->
```bash
sharko init
```

Run once per repository. Requires an active Git connection in Settings.

| Flag | Description |
|------|-------------|
| `--auto-merge` | Merge the bootstrap pull request automatically instead of waiting for you |
| `--no-bootstrap` | Skip the ArgoCD bootstrap step |

Init is asynchronous — the CLI prints an operation ID and streams log lines until the operation completes:

```
Initializing repository...
Operation ID: op_a1b2c3d4
[10:01:05] Creating branch sharko/init-2026-04-06...
[10:01:06] Committing scaffold files (12 files)...
[10:01:08] Creating pull request...
[10:01:09] Auto-merging PR #42...
[10:01:12] Waiting for ArgoCD sync...
[10:01:30] Done. Root application is Healthy.
```

With auto-merge disabled (`SHARKO_CONN_GITOPS_PR_AUTO_MERGE=false`, or `connection.gitops.prAutoMerge: "false"` in Helm values), the init completes after the PR is created. Merge the PR manually, then re-run `sharko init` to continue ArgoCD bootstrap. The server recognizes the existing operation and resumes it automatically.

### `sharko validate`

Validate the configuration files of a repo in the **older (v3) layout** without pushing any changes. It reads `configuration/addons-catalog.yaml` and `configuration/managed-clusters.yaml` (or `configuration/cluster-addons.yaml`) under the folder you give it. The argument is the **folder that holds `configuration/`**, not a file.

```bash
sharko validate                   # looks for ./configuration/addons-catalog.yaml
sharko validate path/to/repo      # looks for path/to/repo/configuration/...
```

Exits 0 on valid, 1 on schema errors.

!!! warning "On a v4 repo this command fails and points you to validate-config"
    A v4 repo has no `configuration/` folder. When `sharko validate` finds neither file it exits `1` and says: "nothing was checked: neither configuration/addons-catalog.yaml nor configuration/managed-clusters.yaml was found. Give the folder that holds the configuration folder, not a file. For a repo in the v4 layout, use: sharko validate-config". Use [`sharko validate-config`](#sharko-validate-config) below for a v4 repo. Run it on the repo folder to check `catalog.yaml`, `managed-clusters.yaml`, `cluster-addons/` and the values files.

### `sharko validate-config`

Validate Sharko configuration YAML against the committed JSON Schema. Auto-detects the schema
from the file's top-level `apiVersion: sharko.dev/v1` + `kind:` fields, validates against the
embedded `managed-clusters.v1.json` or `addons-catalog.v1.json`, and prints a human-readable
violation list with a direct link to the schema URL on failure.

This is the CLI front end for the same read-time validator that `sharko serve` runs against
every config it loads — running `validate-config` locally is equivalent to seeing what the
server would say at startup.

```bash
# Validate a single file
sharko validate-config managed-clusters.yaml

# Validate every YAML in a directory (recursive)
sharko validate-config templates/bootstrap/configuration/

# Quiet mode — only show failures + summary, no per-file pass or skip lines
sharko validate-config --quiet .
```

| Flag | Description |
|------|-------------|
| `-q`, `--quiet` | Suppress per-file pass and skip lines; only show failures + summary. |

**File selection in directory mode.** The walker descends recursively and picks up every
`*.yaml` / `*.yml` file. For each file it peeks at the top-level `apiVersion`:

- `apiVersion: sharko.dev/v1` → validated against the matching schema (`kind` decides which one).
- anything else (or missing) → skipped with a one-line `skip: <path> (not a Sharko-enveloped file)`.

Hidden directories (anything starting with `.`, e.g. `.git`, `.github`) are not descended
into, so `sharko validate-config .` in the repo root stays fast.

**Exit codes:**

- `0` — every Sharko-enveloped file validated; non-Sharko files were skipped.
- `1` — at least one Sharko-enveloped file failed schema validation.

**Example output (success)**, from `sharko validate-config .` at the root of a GitOps repo:

```
✓ cluster-addons/my-cluster.yaml
✓ managed-clusters.yaml
skip: sharko-engine.yaml (not a Sharko-enveloped file)
```

**Example output (failure):**

```
✘ managed-clusters.yaml: schema violations (kind: ManagedClusters)
   ✘ /clusters/0: missing properties: 'name' (line 4)
   → for details: https://raw.githubusercontent.com/MoranWeissman/sharko/main/docs/schemas/managed-clusters.v1.json

1 file failed validation
```

**CI use.** A GitHub Actions job named *Sharko Config Validation* runs `validate-config` on
every changed YAML file in every PR (see `.github/workflows/ci.yml`). The job is permissive
by design: it only blocks PRs that change Sharko-enveloped YAML in a schema-invalid way.
PRs that touch only non-Sharko YAML (workflows, Helm templates, kind configs, etc.) pass
through untouched.

---

## Cluster Commands

### `sharko add-cluster`

Register a cluster with Sharko.

```bash
sharko add-cluster <name> [flags]
```

| Flag | Description |
|------|-------------|
| `--addons <list>` | Comma-separated list of addons to enable |
| `--region <region>` | Cloud region of the cluster. Used with the `eks-token` and `secret-kubeconfig` sources, not with `inline-kubeconfig` |
| `--creds-source <source>` | How Sharko gets the cluster's credentials: `eks-token`, `secret-kubeconfig` or `inline-kubeconfig`. These are the same choices as the register dialog in the UI. Leave it out and Sharko works it out from the other flags |
| `--secret-path <name>` | Name or path of the secret that holds the credentials. Used with `secret-kubeconfig` (the stored kubeconfig) and, optionally, `eks-token` |
| `--role-arn <arn>` | AWS role Sharko takes on to reach this cluster. With `eks-token` it is the role used to make the token. With `secret-kubeconfig` it is the role used to read the stored kubeconfig. Not allowed with `inline-kubeconfig` |
| `--kubeconfig-file <path>` | A kubeconfig file to hand to Sharko once. Only its current context is sent; every other cluster and login in the file stays on your machine. `inline-kubeconfig` only. This source is off by default. An admin has to turn on "Allow legacy inline credentials" in Settings first |
| `--connection-managed-by <who>` | Who looks after the ArgoCD cluster secret: `sharko` (the default) or `user`. With `user` you make the secret yourself and Sharko never writes it |
| `--dry-run` | Preview the registration without making changes — prints the PR title, effective addons, secrets that would be created, the connectivity check result, and per-file the exact diff the pull request would contain |

Sharko checks the mix of flags before it sends anything. For example,
`--kubeconfig-file` with `--creds-source eks-token` is refused, and so is
`--region` with `--creds-source inline-kubeconfig`.

One example for each source:

<!-- verify: cli-add-cluster -->
```bash
# Sharko makes a short-lived AWS token each time it connects (EKS only)
sharko add-cluster prod-eu --creds-source eks-token \
  --region eu-west-1 --role-arn arn:aws:iam::123456789012:role/sharko-access

# Sharko reads a kubeconfig kept in your secrets backend
sharko add-cluster prod-eu --creds-source secret-kubeconfig \
  --secret-path clusters/prod-eu

# You hand Sharko a kubeconfig file once
sharko add-cluster prod-eu --creds-source inline-kubeconfig \
  --kubeconfig-file ./prod-eu.kubeconfig

# You create the ArgoCD cluster secret yourself
sharko add-cluster prod-eu --creds-source eks-token --connection-managed-by user
```

With addons:

```bash
sharko add-cluster prod-eu \
  --addons cert-manager,monitoring,logging \
  --region eu-west-1
```

### `sharko add-clusters`

Batch register multiple clusters in a single API call (up to 10).

```bash
sharko add-clusters cluster-a,cluster-b,cluster-c \
  --addons cert-manager,metrics-server
```

To register every cluster your cloud account has that Sharko does not know
yet, use `--from-provider`. It needs no list of names. Sharko shows what it
found and asks before it registers them.

```bash
sharko add-clusters --from-provider
```

Sharko always asks before it registers. If there is no terminal (for example in
a script), it cannot ask, so it stops with an error and changes nothing. Add
`--yes` to go ahead without asking, or `--dry-run` to only check.

A batch can take a minute or two. If the command stops waiting for the server,
some clusters may be registered and some may not. Do not run it again straight
away. Run `sharko pr list` or open the Clusters page to see which ones went in.

A cluster Sharko already has is skipped. The command prints `Skipping <name>: it is already registered as <other>.` Sharko counts a cluster as already registered when its name is in Git or ArgoCD, when its secret path is used, when a register pull request for it is open, or when ArgoCD has the same address.

When Sharko could not read a cluster's login, the check says "Sharko could not read its login" instead of "no login found". The register steps in the API then carry `credentials_unreadable`. When no secrets store is set up at all, the step is `credentials_no_store`.

### `sharko remove-cluster`

Deregister a cluster through a pull request. Requires `-y/--yes` — the server
refuses a removal without an explicit confirmation. See what the removal will
do first with `sharko unregister-consequences <name>`.

Nothing changes on the cluster until the pull request is merged. When the
pull request is still open, the command says `PR opened, waiting for merge:`
and gives the link. It prints `Cluster <name> removed.` only when the removal
really happened.

**Exit code:** the command exits `0` when the pull request is left waiting.
Waiting is not an error, and the command did what it can do now. This means
`sharko remove-cluster x -y && next-step` runs `next-step` while the cluster
is still there. If your script needs the cluster gone, wait for the merge
first with `sharko pr wait <PR number>`. The command prints the pull request link, not its number. The number is the last part of the link: for a link that ends in `/pull/12`, run `sharko pr wait 12`. If the pull request already merged, `sharko pr wait` says so at once and exits 0. The exit code is not `0`
only when something went wrong. `sharko unadopt-cluster` and `sharko adopt`
work the same way.

<!-- verify: cli-remove-cluster -->
```bash
sharko unregister-consequences <name>   # read this first
sharko remove-cluster <name> -y
sharko remove-cluster <name> -y --cleanup git   # keep the ArgoCD connection
```

`--cleanup` takes `all` (default — repo files, remote addon secrets, and the
ArgoCD connection only if Sharko owns it; a connection owned by another tool
or by you is always left alone), `git` (repo files only), or `none` (only the
fleet-record entry).

When the removal keeps the ArgoCD connection, the connection gets a
`sharko.dev/remove-keep-pending-pr` mark while the pull request waits, so
nothing deletes it in the meantime. See
[A removal that keeps the connection](../operator/cluster-reconciler.md#a-removal-that-keeps-the-connection).

### `sharko update-cluster`

Update the addon assignments for a cluster.

```bash
sharko update-cluster <name> --add-addon cert-manager,metrics-server --remove-addon logging
```

| Flag | Description |
|------|-------------|
| `--add-addon <list>` | Comma-separated addons to enable |
| `--remove-addon <list>` | Comma-separated addons to disable |

### `sharko test-cluster`

Test connectivity to a cluster. Verifies that Sharko can reach the cluster's Kubernetes API, using the connection Sharko holds for it. For a cluster whose connection ArgoCD holds, that is the one stored in ArgoCD. It makes a small test secret on the cluster, reads it back and deletes it.

```bash
sharko test-cluster <name>
```

For example:

<!-- verify: cli-test-cluster -->
```bash
sharko test-cluster prod-eu
```

Example output:

```
Cluster: prod-eu
Reachable: yes
Kubernetes version: v1.29.3
```

If the cluster does not answer, the command says `Reachable: no` and a short sentence about why.

If Sharko could not read the cluster's login, it never tries the cluster. The command then says:

```
Reachable: not tested. Sharko could not read this cluster's login, so it did not try to reach the cluster.
```

The next line says why the login could not be read. For example, AWS turned down Sharko's login, or the secret is not in your secrets store.

The command exits `0` only when the cluster answered. It exits `1` when the cluster did not answer, or when the test could not run.

### `sharko adopt`

Adopt one or more existing ArgoCD clusters into Sharko management. Opens a pull request that adds each cluster to `managed-clusters.yaml`. The clusters are already in ArgoCD but not yet managed by Sharko. Nothing is adopted until the pull request is merged. The command says `PR opened, waiting for merge:` with the link, and exits `0` while it waits. When the pull request is merged, Sharko starts managing the ArgoCD connection and marks it adopted. If it is closed without a merge, nothing changes on the cluster.

```bash
sharko adopt <cluster1> [cluster2] ... [flags]
```

`sharko adopt-cluster` is another name for the same command.

| Flag | Description |
|------|-------------|
| `-y`, `--yes` | Skip the confirmation prompt |
| `--dry-run` | Preview what would happen without making changes. Says `would adopt` for each cluster that is ready (or `would finish an earlier adopt`), and prints per-file the exact diff the pull request would contain |
| `--acknowledge <id,id,...>` | Ids of the warnings you have read. `--yes` does not skip warnings. `--dry-run` shows them |
| `--auto-merge` | Auto-merge the adoption PR (overrides the server default) |

A cluster that is already adopted is not adopted twice. The command prints `<name>: already adopted, nothing to do` and opens no pull request. If an earlier adopt was cut off, run the command again: it records the open pull request again, or, when that pull request already merged, starts managing the ArgoCD connection without a new pull request.

### `sharko unadopt-cluster`

Reverse adoption of a cluster. Removes Sharko management (GitOps config, managed-by labels) but keeps the ArgoCD cluster secret intact. Nothing changes until the pull request is merged. While it is open the command says `PR opened, waiting for merge:` and exits `0`. It prints that the cluster is un-adopted only when that is really done. The cluster must carry the `sharko.dev/adopted` annotation, which Sharko puts on a cluster when you adopt it.

```bash
sharko unadopt-cluster <name>
```

| Flag | Description |
|------|-------------|
| `-y`, `--yes` | Skip the confirmation prompt |
| `--dry-run` | Preview what would happen without making changes — prints per-file the exact diff the pull request would contain |

A name Sharko does not know is answered with a plain "not found" (HTTP 404).

When the un-adopt did not happen, the command prints why and exits with a non-zero code, for example `API error (HTTP 502): ...`. Nothing was changed. On HTTP 409, another removal of the same cluster is still waiting for its pull request, so merge or close that pull request, then run the command again.

### `sharko list-clusters`

List all registered clusters. A cluster that ArgoCD knows and Sharko does not manage shows `not managed yet`.

<!-- verify: cli-list-clusters -->
```bash
sharko list-clusters
```

### `sharko status`

Show cluster status overview: sync status, addon counts, health.

```bash
sharko status
```

---

## Addon Commands

### `sharko add-addon`

Add an addon to the catalog of a repo in the **older (v3) layout**.

!!! warning "Not for a v4 repo"
    On a v4 repo, `sharko add-addon` is refused with a `409` (code `repo_layout`), because it writes a file a v4 repo does not use. Use [`sharko add-to-catalog`](#sharko-add-to-catalog) there. `add-to-catalog` does the same job (it adds the addon to `catalog.yaml` and opens a pull request) and can also turn the addon on for a cluster in the same pull request.

```bash
sharko add-addon <name> [flags]
```

| Flag | Required | Description |
|------|----------|-------------|
| `--chart <name>` | Yes | Helm chart name |
| `--repo <url>` | Yes | Helm repository URL |
| `--version <ver>` | Yes | Chart version |
| `--namespace <ns>` | No | Target namespace |

There is no `--values` flag. The values file for an addon is written for you when the addon is added, and you change it afterwards in Git (see [Viewing and Changing Helm Values](../user-guide/values-editing.md)).

Example:

```bash
sharko add-addon ingress-nginx \
  --chart ingress-nginx \
  --repo https://kubernetes.github.io/ingress-nginx \
  --version 4.9.0 \
  --namespace ingress-nginx
```

### `sharko remove-addon`

Remove an addon from the catalog.

```bash
sharko remove-addon <name> [--confirm]
```

For example, to remove `cert-manager` from the catalog:

<!-- verify: cli-remove-addon -->
```bash
sharko remove-addon cert-manager --confirm
```

Without `--confirm`, runs a dry-run and shows what the removal would change. With `--confirm`, opens the removal PR.

If another pull request that Sharko opened also changes `catalog.yaml` and is still open, the dry run prints a line that starts with `Warning:`:

```text
Warning: Pull request #1 ("sharko: remove reloader from the catalog") also changes catalog.yaml and is still open. Once one of the two is merged, Git may not be able to merge the other. Merge or close it before you merge this removal.
```

If the removal is merged straight away (auto-merge), the line says so instead:

```text
Warning: Pull request #1 ("sharko: remove reloader from the catalog") also changes catalog.yaml and is still open. This removal is already merged, so Git may not be able to merge that pull request now. Check it, and update it or close it.
```

It is only a warning. The removal still goes ahead. In the API, the impact report, the dry run and the answer of `DELETE /api/v1/catalog/addons/{name}` carry the same sentence in a `warnings` list.

On a repo in the new format, Sharko will not remove an addon that is still switched on for a cluster. The command names those clusters. Switch it off on each one first with `sharko disable-addon <cluster> <name>`, then run `remove-addon` again.

### `sharko configure-addon`

Update one or more configuration fields for an existing addon. Only the flags you pass are sent to the server.

!!! note "Older (v3) layout"
    Like `add-addon`, this command writes the old catalog file. A v4 repo refuses it with a `409` (code `repo_layout`). On a v4 repo, change the addon's entry in `catalog.yaml` with a pull request.

```bash
sharko configure-addon <name> [flags]
```

| Flag | Description |
|------|-------------|
| `--version <ver>` | Chart version |
| `--self-heal <true\|false>` | Self-heal setting |
| `--sync-option <opt>` | ArgoCD sync option (repeatable) |
| `--ignore-differences <json>` | ignoreDifferences entries as a JSON array |
| `--extra-helm-value <k=v>` | Extra Helm value (repeatable) |

Example:

```bash
sharko configure-addon kyverno --sync-option ServerSideApply=true
sharko configure-addon prometheus --self-heal=false
```

### `sharko describe-addon`

Show the full details of an addon, including its catalog defaults and how many ArgoCD applications it has, by health.

```bash
sharko describe-addon <name>
```

### `sharko upgrade-addon`

Upgrade an addon version, on all clusters or on one cluster.

```bash
sharko upgrade-addon <name> --version <ver> [--cluster <name>] [--dry-run] [--auto-merge] [--allow-downgrade]
```

| Flag | Description |
|------|-------------|
| `--version <ver>` | Target version (required) |
| `--cluster <name>` | Upgrade on this one cluster only (the other clusters stay as they are) |
| `--dry-run` | Show the files the pull request would change, without opening it |
| `--auto-merge` | Auto-merge the PR (overrides the server default; only sent when you pass this flag) |
| `--allow-downgrade` | Allow a version lower than the catalog's, without the `DOWNGRADE` question |

Examples (here the catalog has cert-manager `v1.20.5`. `v1.21.3` is an upgrade, and after it `v1.20.5` is the way back down. Use versions that fit your own catalog):

<!-- verify: cli-upgrade-addon -->
```bash
# All clusters
sharko upgrade-addon cert-manager --version v1.21.3

# One cluster
sharko upgrade-addon cert-manager --version v1.21.3 --cluster staging

# See what a pull request would change, without opening it
sharko upgrade-addon cert-manager --version v1.21.3 --cluster staging --dry-run

# Go back down to an older version, without the DOWNGRADE question (for scripts)
sharko upgrade-addon cert-manager --version v1.20.5 --allow-downgrade

# Go back down on one cluster
sharko upgrade-addon cert-manager --version v1.20.5 --cluster staging --allow-downgrade
```

`sharko upgrade-addon <name> --version X` upgrades the add-on on ALL clusters in one pull request. It changes the version in `catalog.yaml`. A cluster that had its own version for this add-on goes back to following the catalog. A cluster that is already on a newer version is left as it is.

`sharko upgrade-addon <name> --version X --cluster <c>` moves only that cluster; the catalog and the other clusters stay.

A version lower than the catalog's moves every cluster that follows the catalog down. The command then prints why and asks `Type DOWNGRADE to go ahead:`. Anything else changes nothing. Where nobody can type (a script), it stops and says to use `--allow-downgrade`. See [Going down to an older version](../user-guide/upgrades.md#going-down-to-an-older-version).

When the new chart no longer has some settings, Sharko removes the ones nobody changed from `values/global/<addon>.yaml` and names the ones somebody changed in a `Warning:` line. When the new chart's `values.schema.json` refuses the values file, no pull request is opened and the command fails with the settings named. See [Values on upgrade](../user-guide/upgrades.md#values-on-upgrade).

The version must exist in the add-on's chart repository. If it does not, nothing is opened:

```text
Version 99.0.0 of podinfo was not found in its chart repository (<address>). Nothing was changed. Pick a version that the repository lists.
```

If Sharko cannot reach the chart repository, the command stops and says so; it does not blame the version.

The output reads `Upgrading addon podinfo to 6.8.0 on all clusters... done` (or `on cluster spoke-1` for one cluster), followed by a `Warning: ...` line for each warning from the server. See [Upgrades](../user-guide/upgrades.md) for what the warnings mean.

### `sharko upgrade-addons`

Upgrade several add-ons on all clusters in one pull request.

```bash
sharko upgrade-addons cert-manager=v1.21.3,metrics-server=3.13.0
```

Every version is checked the same way as in `upgrade-addon` before the pull request opens. `--auto-merge` and `--allow-downgrade` work here too.

### `sharko upgrade-clusters`

Move one addon to a version on the clusters you choose, in a single pull request. The catalog
version is left alone. Clusters left out of `--cluster` are untouched — the diff is one small
block per selected cluster. Every selected cluster must already have the addon enabled; this
never enables an addon as a side effect of upgrading it. The version must exist in the addon's
chart repository.

```bash
sharko upgrade-clusters <addon> --version <ver> --cluster <name> [--cluster <name> ...] [flags]
```

| Flag | Description |
|------|-------------|
| `--version <ver>` | Target version (required) |
| `--cluster <name>` | Cluster to upgrade (repeatable; at least one required) |
| `--dry-run` | Preview every file the PR would change, including the diff, without making changes |
| `-y`, `--yes` | Skip confirmation prompt |
| `--auto-merge` | Auto-merge the PR (overrides the server default; only sent when you pass this flag) |

Example:

```bash
sharko upgrade-clusters cert-manager --version 1.16.0 \
  --cluster prod-eu --cluster staging-us -y
```

### `sharko list-addons`

List all addons in the catalog, with chart, version, namespace and how many clusters run each one. `--show-config` adds two columns, `SELF-HEAL` and `SYNC-OPTIONS`. It does not print the addon's secrets or its values.

<!-- verify: cli-list-addons -->
```bash
sharko list-addons
sharko list-addons --show-config
```

---

## v4 / Takeover Commands

Sharko's v4 data-file format replaces the old global catalog with per-cluster addon files
(`cluster-addons/<cluster>.yaml`) and lets you take over a cluster ArgoCD already manages instead
of only registering brand-new ones. These commands only work against a v4-format repo.

### `sharko takeover-preflight`

Read-only. Runs the checks Sharko does before a takeover: who owns the cluster's ArgoCD
connection today, which ApplicationSets would react to it changing owners, what is deployed
there, and whether the name clashes with a cluster Sharko already has. Writes nothing — safe to
run as often as you like.

```bash
sharko takeover-preflight <cluster>
```

Each finding prints with a status glyph (✓ ok, ⚠ warning, ✗ blocked) plus what it means and what
to do about it.

### `sharko takeover`

Makes Sharko the owner of an existing cluster's ArgoCD connection, keeping the same name, the
same API address and — by default — every label the previous owner left on it. Adds the cluster
to Sharko's fleet through a pull request and creates an empty addon file for it; no addon is
turned on.

```bash
sharko takeover <cluster> [flags]
```

| Flag | Description |
|------|-------------|
| `--dry-run` | Preview the plan (files, diffs) without making changes |
| `-y`, `--yes` | Skip confirmation prompt |
| `--acknowledge <id>` | Finding id to acknowledge. Repeat the flag, or give several ids split by commas (`--acknowledge a,b`) |
| `--preserve-legacy-labels` | Carry the previous owner's labels over (only sent when you set this flag) |
| `--region <region>` | Region to record on the fleet entry |
| `--auto-merge` | Auto-merge the takeover PR (overrides the server default; only sent when you set this flag) |

Always fetches and prints the preflight report first. Every **warning** finding has to be named
in `--acknowledge` before the takeover is allowed to write anything — a **blocked** finding has
to be fixed instead, and re-running the command is how you check it turned green.

If a warning wasn't acknowledged, the server refuses with a 409 naming which finding ids are
still missing, and the CLI prints the exact rerun command to copy-paste:

```
$ sharko takeover prod-eu -y
Preflight for prod-eu: ready
  ⚠ [appset-deletion-safety] ApplicationSet reacts on removal
      ...

Rerun with: sharko takeover prod-eu -y --acknowledge appset-deletion-safety
1 warning has not been read yet. Look at appset-deletion-safety in the checks above, then run the command again with --acknowledge appset-deletion-safety
```

The checks print once, and the usage help does not print after an error.

Take over opens the pull request first, the same as adopt. When you run it, Sharko only puts one small mark on the ArgoCD connection, so it can find the pull request later. Nothing about the owner of the connection changes yet. When the pull request is merged, Sharko takes over the connection. If the pull request is closed without a merge, Sharko takes the mark off and changes nothing else. The command says `PR opened, waiting for merge:` with the link and exits `0` while it waits.

If you run it again while that pull request is open, Sharko says the take over is already waiting and gives the link. It does not open a second one.

If something goes wrong after the merge (the ownership swap fails), Sharko says so, nothing is
deleted, and the takeover is safe to run again.

### `sharko drop-legacy-labels`

Removes the labels a takeover carried over from the previous owner. Warns first, by name, about
any ApplicationSet that still picks clusters using one of those labels — removing it is what
makes this cluster fall out of that ApplicationSet.

```bash
sharko drop-legacy-labels <cluster> [flags]
```

| Flag | Description |
|------|-------------|
| `--label <key>` | Label key to remove (repeatable; omit for every carried-over label) |
| `-y`, `--yes` | Skip confirmation prompt |
| `--dry-run` | Preview what would be removed without making changes |
| `--acknowledge <id>` | Warning id to acknowledge. Repeat the flag, or give several ids split by commas (`--acknowledge a,b`) |

Same acknowledge-then-rerun pattern as `takeover`: every warning must be named in
`--acknowledge`, and an unacknowledged warning gets you the exact rerun command back.

### `sharko unregister-consequences`

Read-only. Reads out, one by one, what unregistering this cluster will do — what leaves the
repo, what happens to its ArgoCD connection, what is deployed there today, and which
ApplicationSets may react to labels a takeover carried over. Writes nothing and deletes nothing.
A name Sharko does not know is answered with a plain "not found" (HTTP 404).

The list ends with: "Sharko only sees what ArgoCD deploys. Anything that runs on the cluster in some other way is not on this list, and taking the cluster out of Sharko does not touch it."

```bash
sharko unregister-consequences <cluster>
```

### `sharko enable-addon`

Enables an addon on a cluster (v4 format). Writes the cluster's addon-assignment entry and,
when values are supplied, the per-cluster values file.

```bash
sharko enable-addon <cluster> <addon> [flags]
```

| Flag | Description |
|------|-------------|
| `--version <ver>` | Pin the chart version for this cluster only (omit to leave any existing pin unchanged) |
| `--clear-version` | Clear the per-cluster version pin and follow the catalog default again |
| `--values-json <json>` | Inline JSON object of values to deep-merge onto the cluster's values file |
| `--dry-run` | Preview what would happen without making changes — prints per-file the exact diff the pull request would contain |
| `-y`, `--yes` | Skip confirmation prompt |
| `--auto-merge` | Auto-merge the PR (overrides the server default; only sent when you set this flag) |

The shortest form turns the addon on with the catalog's version and the chart's own values:

<!-- verify: cli-enable-addon-plain -->
```bash
sharko enable-addon prod-eu cert-manager -y
```

`--version` and `--clear-version` are mutually exclusive. Example:

<!-- verify: cli-enable-addon -->
```bash
sharko enable-addon prod-eu cert-manager \
  --version 1.15.0 --values-json '{"installCRDs": true}' -y
```

A validation failure (missing required values, an addon not yet in the catalog, and similar)
comes back as a 422 naming exactly what's missing — the CLI prints the server's `code` and
`problems` list alongside the message.

### `sharko disable-addon`

Disables an addon on a cluster (v4 format) by setting `enabled: false` on its entry — the entry
(and its version pin and settings) is kept by default, so re-enabling later is a one-word change.

```bash
sharko disable-addon <cluster> <addon> [flags]
```

For example, to turn `cert-manager` off on `prod-eu`:

<!-- verify: cli-disable-addon -->
```bash
sharko disable-addon prod-eu cert-manager -y
```

| Flag | Description |
|------|-------------|
| `--remove` | Delete the addon's entry entirely instead of keeping it disabled |
| `--dry-run` | Preview what would happen without making changes — prints per-file the exact diff the pull request would contain |
| `-y`, `--yes` | Skip confirmation prompt |
| `--auto-merge` | Auto-merge the PR (overrides the server default; only sent when you set this flag) |

A name that is not in the catalog and not on that cluster is refused: "X is not in your catalog and is not turned on for CLUSTER, so there is nothing to turn off. Check the name."

The pull request keeps the header comment lines of `cluster-addons/<cluster>.yaml`. Its title is `sharko: disable addon X on cluster Y` (and `sharko: enable addon X on cluster Y` for `enable-addon`).

---

## Catalog Commands

### `sharko add-to-catalog`

Add an addon to your org's catalog (`catalog.yaml`) and open a pull request. This is the approval step — nothing runs until the addon is in that file. The pull request also writes the addon's global values file (`values/global/<name>.yaml`), a copy of the chart's own defaults.

```bash
sharko add-to-catalog <name> [flags]
```

| Flag | Description |
|------|-------------|
| `--chart <name>` | Chart name in the repo (required unless `--from-marketplace`) |
| `--repo <url>` | Chart repository URL. It must start with `https://`, `oci://` or `http://`; anything else is refused (required unless `--from-marketplace`) |
| `--version <ver>` | Chart version (always required) |
| `--namespace <ns>` | Namespace to install into |
| `--from-marketplace` | Copy the chart location, namespace, and needed-secrets list from the Marketplace entry of the same name |
| `--enable-on <cluster>` | Also switch the addon on for this cluster, in the same pull request. Needs `--yes` |
| `--yes`, `-y` | Confirm switching the addon on for the `--enable-on` cluster. Without it the command sends nothing and says: "this also switches the addon on for my-cluster, which changes what runs on a real cluster. Run it again with --yes to confirm." |
| `--set <key=value>` | A setting for the `--enable-on` cluster, written to `values/clusters/<cluster>/<addon>.yaml` in the same pull request. Repeatable. `a.b=c` nests, `true` and `false` become booleans, whole numbers become numbers. Needs `--enable-on`: "--set writes settings into the cluster's own values file, so it needs --enable-on <cluster>. Without a cluster there is nowhere to put them." |

Examples:

<!-- verify: cli-add-to-catalog -->
```bash
sharko add-to-catalog cert-manager --from-marketplace --version 1.14.5
```

Add and switch on in one pull request. cert-manager needs `installCRDs` before it can be switched on:

```bash
sharko add-to-catalog cert-manager --from-marketplace --version 1.14.5 \
  --enable-on my-cluster --set installCRDs=true --yes
```

An addon that lists required values (the Marketplace page shows them) is refused on the add-and-enable form until you give each one with `--set`, or it is already set in the addon's global values file.

The version must exist in the chart repository. A version that is not there is refused before any pull request, with the same sentence as in [`upgrade-addon`](#sharko-upgrade-addon). If Sharko cannot reach the chart repository, the add still goes through, with a warning: "Sharko could not reach the chart repository of metrics-server, so it did not check that version 3.12.1 exists. If the version is wrong, ArgoCD will not be able to install it." Two more cases give a warning in the same way. The first is when the chart repository asks for a sign-in: "The chart repository of metrics-server asks for a sign-in, and Sharko cannot sign in to a chart repository yet, so it did not check that version 3.12.1 exists. If the version is wrong, ArgoCD will not be able to install it." The second is when its list of versions is bigger than 10 MB: "The list of versions in the chart repository of metrics-server is bigger than 10 MB, the most Sharko reads, so it did not check that version 3.12.1 exists. If the version is wrong, ArgoCD will not be able to install it."

If the addon is already in the catalog with the same chart, version and namespace, nothing is opened: "X is already in your catalog, with the same chart, version and namespace. Nothing to do, and no pull request was opened." With a different version the command opens a pull request that updates the entry. Everything else in the entry that you did not name (settings, secrets, extra sources, extra Helm values) is kept. The same pull request moves the values Sharko copied from the old chart in `values/global/<addon>.yaml` to the new chart's defaults, the same way [`upgrade-addon`](#sharko-upgrade-addon) does.

The namespace is checked: "A namespace can only use lowercase letters, digits and hyphens. It must start and end with a letter or digit, and be 63 characters at most."

### `sharko validate-catalog`

Validate a curated catalog file (`catalog/addons.yaml` format) against the same rules the running server enforces when it embeds the catalog at build time.

```bash
sharko validate-catalog <file>
```

Exits 0 on valid, 1 on validation errors (printed to stderr).

---

## Connection Commands

### `sharko connect`

Adds a connection and makes it the active one. A connection with the same name is replaced.

Before it saves anything, the command checks the Git details with the server. If Git turns them down, the command shows the server's reason and saves nothing.

<!-- verify: cli-connect -->
```bash
sharko connect \
  --name my-git-connection \
  --git-provider github \
  --git-repo https://github.com/your-org/addons-repo \
  --git-token ghp_xxxx
```

| Flag | Description |
|------|-------------|
| `--name <name>` | Connection name (required) |
| `--git-provider <provider>` | `github`, `azuredevops` or `gitea` (required) |
| `--git-repo <url>` | Addons repository URL (required) |
| `--git-token <token>` | PAT or access token. The command does not require this flag. |
| `--argocd-url <url>` | ArgoCD server URL |
| `--argocd-token <token>` | ArgoCD API token |
| `--argocd-namespace <ns>` | The namespace ArgoCD runs in. Leave it out to use the server's `argocdNamespace` Helm value (`argocd` by default) |

### `sharko connect list`

List the connections Sharko has.

<!-- verify: cli-connect-list -->
```bash
sharko connect list
```

### `sharko connect test`

Test the active connection. It prints one line for Git and one for ArgoCD: `ok`, `failed` with the server's reason, or `not tested`. The command exits with code 1 when Git or ArgoCD failed.

<!-- verify: cli-connect-test -->
```bash
sharko connect test
```

```text
Testing active connection...
  Git:    ok
  ArgoCD: failed. <the server's reason>
Error: the connection test found a problem with ArgoCD. Fix it, then run sharko connect again with the same name.
```

### `sharko repair-connection`

Make a cluster's ArgoCD connection match the Git-defined connection. Checks a cluster's ArgoCD connection against what Sharko means it to be, shows you what does not match, and then puts it right.

```bash
sharko repair-connection <cluster>
```

| Flag | Description |
|------|-------------|
| `-y`, `--yes` | Skip the confirmation prompt |
| `--check-only` | Run the read-only check and stop; change nothing |

Use this when a cluster's ArgoCD Secret has drifted from what Sharko wrote to Git (for example, after manually editing the Secret or after a takeover).

---

## Secrets Commands

### `sharko refresh-secrets`

Trigger an immediate secrets reconcile for **all clusters**. Useful after changing a secret's value in your provider. The command takes no cluster name. If you give one, it stops with: "refresh-secrets does not take a cluster name. It refreshes the add-on secrets of every cluster. Run it with no name." To refresh one cluster, call `POST /api/v1/clusters/{name}/secrets/refresh`.

```bash
sharko refresh-secrets
```

It only does something for an addon whose catalog entry has a `push:` block. See [Addon Secrets](../user-guide/addons.md#addon-secrets). With no such entry the server log says `no addons with secret definitions — nothing to reconcile`, and `secret-status` keeps showing the last real run.

### `sharko secret-status`

Show the current addon-secret sync status per cluster: last run time, hash comparison result, and any errors.

```bash
sharko secret-status
```

---

## API Key Commands

### `sharko token create`

Create a new API key.

```bash
sharko token create --name <name> --role <role> [--expires-in-days <n>]
```

| Flag | Description |
|------|-------------|
| `--name <name>` | Key name for identification (required) |
| `--role <role>` | `admin`, `operator`, or `viewer`. If you leave it out, the key is a `viewer` key, the same as in the UI and the API. |
| `--expires-in-days <n>` | How long the key stays usable, 1–365. Leave it out for the default of 90 days. |

For example, an operator key that stays usable for 30 days:

<!-- verify: cli-token-create -->
```bash
sharko token create --name ci-bot --role operator --expires-in-days 30
```

A number outside 1–365 is refused with "expires_in_days must be between 1 and 365 — leave it out to get the default of 90 days".

Output includes the plaintext key — shown once only — plus the expiry date.

### `sharko token list`

List all API keys: names, roles, status, creation and expiry dates. Never the
key values.

<!-- verify: cli-token-list -->
```bash
sharko token list
```

The `STATUS` column reads `active`, `expired`, or `legacy-no-expiry` (a key
made before Sharko put expiry dates on keys — it keeps working, but has no
expiry).

### `sharko token renew`

Give an existing key a fresh window, counted from now. **The key value does not
change**, so anything already using it keeps working — nothing to redeploy.
Works on an expired key too.

```bash
sharko token renew <name> [--expires-in-days <n>]
```

| Flag | Description |
|------|-------------|
| `--expires-in-days <n>` | New window in days, 1–365. Leave it out for the default of 90 days. |

### `sharko token revoke`

Revoke an API key by name. Takes effect immediately — no grace period, no undo.

<!-- verify: cli-token-revoke -->
```bash
sharko token revoke <name>
```

---

## PR Commands

Manage pull requests Sharko has opened and is tracking.

<!-- verify: cli-pr-wait -->
```bash
sharko pr list                 # list tracked pull requests
sharko pr status <id>          # show details for a tracked PR
sharko pr refresh <id>         # force-refresh a tracked PR's status
sharko pr wait <id>            # wait for a PR to be merged or closed
```

`sharko pr list` takes `--cluster <name>`, `--user <name>`, `--status open|merged|closed|finishing` and `-o table|json`. Without `--status` you see open pull requests, the ones Sharko is still finishing, and the merged or closed ones where Sharko gave up (it keeps those for 30 days). Use `--status merged` or `--status closed` to see finished ones. When Sharko gave up on the work after a merge, the status reads "merged, but the work Sharko does after it kept failing, so Sharko stopped trying. Finish it by hand: look at the cluster and its ArgoCD connection." The API list shows the same as `finish_gave_up: true`.

`sharko pr wait <id>` keeps checking and exits `0` when the pull request is merged, `1` when it is closed without a merge, and `2` when the wait runs out. `--timeout` sets how long it waits.

---

## User Commands

Manage Sharko user accounts. `sharko user passwd` is for everyone; the others are for admins only.

<!-- verify: cli-user-passwd -->
```bash
sharko user list                          # list all users
sharko user create <username>             # create a new user
sharko user delete <username>             # delete a user
sharko user update <username>             # update a user's role or enabled status
sharko user reset-password <username>     # give a user a new temporary password
sharko user passwd                        # change your own password
```

Examples with the options an admin uses most:

<!-- verify: cli-user-create -->
```bash
sharko user create anna --role operator
```

<!-- verify: cli-user-update -->
```bash
sharko user update anna --role viewer
sharko user update anna --enabled=false
```

<!-- verify: cli-user-delete -->
```bash
sharko user delete anna --yes
```

`sharko user passwd` (also `sharko user change-password`) changes the password of the user you are logged in as. It asks for your current password, then for the new one twice. A new password needs at least 12 characters. You stay logged in, and every other place where you were logged in is logged out. A new user, and a user whose password was reset, must do this (or use the web page) before Sharko does anything else for them; `sharko login` tells them so.

`sharko user update` takes `--role admin|operator|viewer` and `--enabled=true|false`. Changing only the role leaves a switched-off account switched off. Pass `--enabled=true` to switch it on again.

`sharko user reset-password <username>` makes a new temporary password and prints it once. The user is logged out everywhere, and the API keys they created are revoked. Add `--keep-api-keys` to keep those keys working. An admin can do the same in **Settings → Users**.

`sharko user delete` also logs the user out and revokes the API keys they created. A disabled user is refused on every call, and so are the keys they created, until the user is enabled again.

### `sharko reset-admin`

Reset the admin user's password by directly updating the Kubernetes Secret. Requires kubectl access to the namespace where Sharko is installed.

```bash
sharko reset-admin
```

| Flag | Description |
|------|-------------|
| `--kubeconfig <path>` | Path to kubeconfig file (defaults to `KUBECONFIG` env or `~/.kube/config`) |
| `--namespace <ns>` | The namespace Sharko runs in. Default: inside the Sharko pod, the pod's own namespace; elsewhere `SHARKO_NAMESPACE`, or `sharko` |
| `--secret <name>` | The Secret Sharko keeps passwords in: your release name plus `-auth`. Default: inside the Sharko pod, the right name for your release; elsewhere `sharko-auth` (the name for a release called `sharko`) |

If your release is not called `sharko`, find the Secret with:

```bash
kubectl get secret -n <namespace> -l app.kubernetes.io/managed-by=sharko,app.kubernetes.io/component=auth
```

Use this when you have lost access to the admin account and need to recover it. If the `admin` user was deleted, switched off or is no longer an admin, the command puts it back as an admin that can log in, and keeps every other user. The command generates a new random password and prints it. Sharko then logs `admin` out everywhere, so a login made with the old password stops working. The next time you log in as `admin`, Sharko asks you to pick a new password.

The command also writes the new password into the `sharko-initial-admin-secret` Secret, so you can read it with `kubectl`. If you made a Secret with that name yourself, the command leaves it as it is, and the new password is not in it.

---

## Server Commands

### `sharko serve`

Start the Sharko API server. This is the command the Helm chart runs inside the Sharko pod. Operators do not usually run this directly — it is for local development and testing.

```bash
sharko serve
```

| Flag | Description |
|------|-------------|
| `--port <port>` | HTTP server port (default: 8080) |
| `--config <path>` | Path to config file for local mode |
| `--static <path>` | Path to static files directory for the UI |
| `--demo` | Run with mock backends for testing (no external dependencies) |
| `--demo-clusters <n>` | Demo mode: number of clusters to generate |
| `--demo-addons <n>` | Demo mode: number of addons to generate |
| `--demo-scale <preset>` | Demo mode: size preset. `big` is 50 clusters and 30 addons with messy, production-like data |
| `--demo-seed <n>` | Demo mode: random seed, so the same estate comes back each time |

### `sharko completion`

Print a shell completion script: `sharko completion bash`, `zsh`, `fish` or `powershell`.
