# Upgrades

This page shows you how to move an addon to a new version, on all clusters or on some of them.

## What you'll do

- See which versions exist
- Upgrade one addon on all clusters
- Upgrade one addon on chosen clusters only
- Upgrade several addons in one pull request

## What you need

- Admin or Operator role in Sharko
- The new version number you want

---

## How upgrades work

Every upgrade is a pull request in your Git repo. Sharko changes an addon only through that pull request. It writes only two things directly, without Git: the ArgoCD cluster connection and the addon secrets.

1. Sharko checks that the version exists in the addon's chart repository. If it does not, nothing is opened.
2. Sharko opens one pull request that moves the version (auto-merged if auto-merge is on, see below).
3. Once it merges, ArgoCD sees the change and installs the new version on the cluster(s).

Where the version lives:

- `catalog.yaml` holds the version of each addon. Every cluster follows it.
- A cluster can have its own version for an addon, in `cluster-addons/<cluster>.yaml`. That cluster then stays on its own version until you move it.

## Upgrade on all clusters

Pick a version newer than the one your catalog has (`sharko list-addons` shows it). The examples on this page use cert-manager `v1.21.3`, for a catalog that has cert-manager `v1.20.5`. Use your own versions.

```bash
sharko upgrade-addon cert-manager --version v1.21.3
```

This upgrades the addon on ALL clusters in one pull request. It changes the version in `catalog.yaml`. A cluster that had its own version for this addon goes back to following the catalog. A cluster that is already on a newer version is left as it is, and Sharko names it:

```text
These clusters already run a newer version of podinfo than 6.8.0 and were left as they are: spoke-2 (6.9.0).
```

A cluster where the addon is switched off is not touched.

What the pull request changes:

| File | Change |
|------|--------|
| `catalog.yaml` | The version of the addon |
| `cluster-addons/<cluster>.yaml` | For clusters that had their own version: that version is removed |
| `values/global/<addon>.yaml` | Only when it still holds values copied from the old chart (see [Values on upgrade](#values-on-upgrade)) |

In the UI: **Addons**, open the addon, **Upgrade** tab. Pick a version and click **Analyze**. Then click **Upgrade to X** and confirm. The confirm box says:

> Upgrade podinfo to 6.8.0 on all clusters?
>
> This opens one pull request. Every cluster that has podinfo switched on moves to 6.8.0 once it merges. A cluster that is already on a newer version stays there.

Flags of `upgrade-addon`: `--version` (required), `--cluster`, `--dry-run` (show the files the pull request would change, without opening it), `--auto-merge` and `--allow-downgrade` (see [Going down to an older version](#going-down-to-an-older-version)).

## Upgrade on chosen clusters only

One cluster:

```bash
sharko upgrade-addon cert-manager --version v1.21.3 --cluster my-staging-cluster
```

This moves only that cluster. The catalog and the other clusters stay.

Several clusters:

```bash
sharko upgrade-clusters cert-manager --version v1.21.3 \
  --cluster staging-eu --cluster staging-us
```

This moves the chosen clusters and leaves the catalog version alone. Both commands write the version into `cluster-addons/<cluster>.yaml`.

In the UI: on the same **Upgrade** tab, use the box **Upgrade chosen clusters only**. Its text is "Pick clusters and a version. One pull request moves only those clusters. The catalog version stays 6.8.0." Pick the clusters (**Select all** and **Clear** help), click **Preview N changes** to see the files, then **Upgrade N clusters**. When some of the chosen clusters would go down to an older version the button reads **Change N clusters**, and you have to type `DOWNGRADE` to confirm.

Each cluster row on the tab also has its own **Upgrade to X** button when that cluster is older than the catalog. A cluster that is newer than the catalog shows the badge **Ahead of catalog**; Sharko does not offer to move it down from there.

An upgrade never moves a cluster down by itself. Going down on purpose needs you to confirm it: in the **Upgrade chosen clusters only** box, or for all clusters as below. (Adding an addon that is already in the catalog with a lower version is the one way that does not ask.)

## Going down to an older version

A version lower than the one in `catalog.yaml` moves every cluster that follows the catalog down. Sharko does not do that without asking. The UI asks you to type `DOWNGRADE`. On the command line `sharko upgrade-addon` stops and asks the same:

```text
cert-manager 1.15.0 is lower than the version in your catalog (v1.20.5), so this would move every cluster that follows the catalog down. Sharko did not open a pull request. Helm values may not work with an older chart. To go down on purpose, confirm the downgrade: type DOWNGRADE when Sharko asks, or add --allow-downgrade to the sharko command.
Type DOWNGRADE to go ahead:
```

Anything other than `DOWNGRADE` changes nothing. In a script, where nobody can type, add `--allow-downgrade`. With `--dry-run` nothing is asked; the preview says "This is a downgrade" in a warning. The pull request title then starts with `downgrade`. Through the API, send `"confirm_downgrade": true`; without it the answer is `400 downgrade_needs_confirmation`.

## Several addons in one pull request

```bash
sharko upgrade-addons cert-manager=v1.21.3,metrics-server=3.13.0
```

This upgrades several addons on all clusters in one pull request. A version lower than the catalog's asks for `DOWNGRADE` here too, and `--allow-downgrade` works the same way.

Via API:

```bash
curl -X POST https://sharko.your-domain.com/api/v1/addons/upgrade-batch \
  -H "Authorization: Bearer <token>" \
  -H "Content-Type: application/json" \
  -d '{
    "upgrades": {
      "cert-manager": "v1.21.3",
      "metrics-server": "3.13.0"
    }
  }'
```

## A version that does not exist

The version must exist in the addon's chart repository. If it does not, nothing is opened, and Sharko says:

```text
Version 99.0.0 of podinfo was not found in its chart repository (<address>). Nothing was changed. Pick a version that the repository lists.
```

If Sharko cannot reach the chart repository, it stops the upgrade and does not blame the version:

```text
Sharko could not reach the chart repository of podinfo (<address>), so it could not check that version 6.8.0 exists. Nothing was changed. Try again in a moment.
```

Two other cases stop the upgrade in the same way, and for both of them trying again will not help:

```text
The chart repository of podinfo (<address>) asks for a sign-in, and Sharko cannot sign in to a chart repository yet. So Sharko could not check that version 6.8.0 exists. Nothing was changed. Trying again will not help. To change the version anyway, change it in Git yourself.
```

```text
The list of versions in the chart repository of podinfo (<address>) is bigger than 10 MB, the most Sharko reads. So Sharko could not check that version 6.8.0 exists. Nothing was changed. Trying again will not help. To change the version anyway, change it in Git yourself.
```

When Sharko cannot read `catalog.yaml`, it stops the same way and the answer is `502 catalog_unreadable`. When you upgrade one cluster:

```text
Sharko could not read catalog.yaml, so it could not check that version 99.0.0 of podinfo exists. Nothing was changed. Check that catalog.yaml is in Git and is valid, and that Sharko can reach your Git host, then try again.
```

When you upgrade all clusters:

```text
Sharko could not read catalog.yaml, so it did not upgrade podinfo to 6.8.0. Nothing was changed. Check that catalog.yaml is in Git and is valid, and that Sharko can reach your Git host, then try again.
```

When a cluster file that the upgrade has to read is not valid, it stops too, and the answer is `422 cluster_file_invalid`:

```text
cluster-addons/spoke-2.yaml is not a valid cluster file, so Sharko did not upgrade podinfo. Nothing was changed. Fix that file in Git, then try again.
```

Sharko writes the version the way the chart repository lists it. If you type `v6.8.0` for a chart that lists `6.8.0`, Sharko writes `6.8.0`. A chart that lists `v1.16.3` keeps its `v`. If you type `v6.8.0` while the addon is already on `6.8.0`, there is nothing to change.

If the addon is already on that version:

```text
podinfo is already on version 6.7.1 on every cluster. Nothing to change.
```

If one cluster is ahead:

```text
podinfo is already on version 6.7.1 on every cluster except spoke-2 (6.8.0), which runs a newer version. An upgrade for all clusters never moves a cluster down, so there is nothing to change.
```

A cluster file that is empty, or has only comments, does not stop an upgrade for all clusters. Sharko counts that cluster as not having the addon. A cluster file with broken YAML still stops it.

Chart repositories whose address starts with `oci://` are not checked, because Sharko cannot list their versions.

## Values on upgrade

When you add an addon, Sharko writes `values/global/<addon>.yaml` with the chart's own values in it. Some of those belong to one chart version. The image tag is the usual one.

- **Upgrade on all clusters.** When Sharko made that file, the upgrade moves the settings nobody changed to the new chart's values, in the same pull request. A setting you changed stays. A file you wrote yourself is not changed. Lists and multi-line texts are not moved; the result names them.
- **Settings the new chart no longer has.** Charts drop settings between versions. cert-manager 1.21 dropped `prometheus.servicemonitor.targetPort`, `prometheus.servicemonitor.path` and `prometheus.podmonitor.path`. When Sharko made the file and nobody changed such a setting, the upgrade removes it, with the chart's comment above it, and the pull request lists what it removed under **Please check**. A setting you changed is not removed. It stays, and the upgrade names it in a warning and in the pull request, so you decide. If the new chart has rules (`values.schema.json`, next point) that do not allow that setting, the upgrade stops instead and no pull request opens; remove or move the setting, then run the upgrade again. In a file you wrote yourself nothing is removed; the warning names the settings.
- **The new chart's rules.** Many charts ship a `values.schema.json`, a list of the settings they accept. Helm refuses a values file that breaks it, ArgoCD then shows the app `OutOfSync` with a `ComparisonError`, and the old version keeps running. So before the pull request opens, Sharko lays `values/global/<addon>.yaml` over the new chart's values and checks the result against the new chart's `values.schema.json`. If the chart refuses it, Sharko opens no pull request (a dry run says the same), the answer is `422 values_refused_by_chart_schema`, and the message names the file and the settings. Change them in that file and run the upgrade again. Sharko reads the files the way Helm does, so `enabled: yes` is a yes. Only what the global file brings in can stop the upgrade. Helm also lays each cluster's own values file and the catalog's `extraHelmValues` over the global file, so a setting the chart's own values already break (a value it wants set per cluster, like a cluster name), or a setting one of those also sets, does not stop it. Sharko names those in a warning that says they were not checked, and why. A chart without `values.schema.json` is not checked. If Sharko cannot read the schema, the upgrade goes on with a warning that the file was not checked.
- **Changing the version another way.** Editing the version of a catalog entry (`PATCH /api/v1/catalog/addons/{name}`), or adding an addon that is already in the catalog with another version, moves the chart on all clusters too. Sharko treats the values file the same way as in an upgrade on all clusters: the same moves to the new chart's values, the same removed settings listed in the pull request, and the same check against the new chart's rules (`422 values_refused_by_chart_schema`, no pull request). An edit that lowers the version needs `"confirm_downgrade": true`, the same as an upgrade; without it the answer is `400 downgrade_needs_confirmation`. Adding an addon that is already in the catalog with a lower version does not ask; to go down, use the upgrade. An edit that asks for what the entry already has opens no pull request, and the answer is `400 nothing_to_change`.
- **Upgrade on chosen clusters.** The global values file is shared by every cluster, including the ones that stay on the old chart. So Sharko does not move its settings to the new chart's values. It does two things, the same as for all clusters. It removes a setting the new chart no longer has, when that setting still holds the default of every chart version that a cluster stays on (each cluster's own pin, and the catalog version for clusters with no pin), so the clusters that stay on their current version keep the same value. If Sharko cannot read a cluster file or a chart to check that, it removes nothing and says so in a warning. An all-clusters upgrade and a catalog edit use the same rule for clusters that keep their own pin. The pull request and the answer list what was removed, and the command line prints each one as a `Note:`. A setting you changed stays and is named in a warning. And it checks the file against the new chart's rules: if the chart refuses it, no pull request opens and the answer is `422 values_refused_by_chart_schema`. The message then says to move those settings into the own values file of each cluster that stays behind and remove them from the global file. If that file still sets the old image tag, the chosen clusters get the new chart with the old image, and Sharko says so in a warning:

```text
values/global/podinfo.yaml is shared by every cluster and still sets the old chart's value for: image.tag (6.7.1, new chart default 6.8.0). The chosen clusters get the new chart but keep these old values. To move them too, upgrade podinfo for all clusters, or set them in the cluster's own values file.
```

Other warnings you can get:

```text
values/global/podinfo.yaml still sets the old chart's value for: <settings>. Sharko did not change these. They stay as they are after the upgrade until you edit that file.
```

```text
Sharko could not compare the old and new chart of podinfo, so it left values/global/podinfo.yaml as it is. If that file still sets the old chart's image tag, the old image keeps running after this upgrade. Check the file.
```

```text
The cert-manager chart v1.21.3 no longer has these settings, but values/global/cert-manager.yaml still sets them: prometheus.servicemonitor.targetPort. Sharko did not remove them because someone changed them. Helm may refuse the file or ignore them; remove or move them in that file.
```

```text
The cert-manager chart v1.21.3 does not accept values/global/cert-manager.yaml, so Sharko did not open a pull request. Helm would refuse that file, ArgoCD would stop at a ComparisonError, and the old version would keep running. What the chart refuses: prometheus.servicemonitor: additionalProperties 'targetPort' not allowed. Change these settings in values/global/cert-manager.yaml, then run the upgrade again.
```

If an add-on is already stuck at a `ComparisonError` after an upgrade (for example one made before this check existed, or a values file a cluster sets), see [An addon is stuck Degraded on one cluster](../operator/addon-application-stuck-degraded.md).

In the UI the warnings show under **Check after this upgrade**. On the command line each one is a `Warning: ...` line.

The **Analyze** step tells you about this before you upgrade. "N settings in the global values file move to the new chart defaults" (or, for one, "1 setting in the global values file moves to the new chart defaults") means: nobody changed these, so an upgrade for all clusters updates them in the same pull request. The conflicts box lists settings that a values file sets and where the chart changed its own value. Your value stays after the upgrade. Check that it still fits the new chart.

**Analyze** and the upgrade for all clusters compare the values file with the same chart version. That is the one in the file header (`Generated by Sharko from <chart>@<version>`), or the catalog version when the file has no header. When that version is no longer in the chart repository, both move nothing.

**Analyze** also shows the release notes of every version the upgrade moves over: the versions after the current one, up to the target, newest first. It shows at most 10 releases, and it leaves out pre-releases and drafts. A line above them says how many you see, for example:

```text
Release notes for all 4 versions after 1.0.0, up to 1.4.0, newest first.
```

```text
Release notes for 2 of the 4 versions after 1.0.0, up to 1.4.0, newest first. For the others, see the releases on GitHub.
```

## Seeing which versions exist

On the **Upgrade** tab the version list marks the newest released version **LATEST** and marks a beta or release candidate **Pre-release**. The version the addon is on reads **Already on this version**.

The **notification bell** tells you when a newer version of an addon exists. A pre-release is never announced as an upgrade. When a cluster has its own version, the bell says "Set to <version>, catalog has <catalog version>". Notes that stop being true go away at the next check.

On the cluster page, **Running (in cluster)** is the version ArgoCD really deployed last, not the version Git asks for. Right after a pull request merges the two differ until ArgoCD has installed the new version. If ArgoCD cannot load a version, the cluster page says so:

```text
ArgoCD could not load version 99.0.0. Check that this version exists in the chart repository. Version 6.9.0 is still running.
```

## Staged rollout

For production safety, upgrade in stages:

```bash
# Stage 1: dev clusters
sharko upgrade-addon cert-manager --version v1.21.3 --cluster dev-cluster

# Check it, then stage 2: staging
sharko upgrade-addon cert-manager --version v1.21.3 --cluster staging-cluster

# Stage 3: all clusters
sharko upgrade-addon cert-manager --version v1.21.3
```

The last step moves the catalog and takes the own version off the dev and staging clusters, so every cluster follows the catalog again.

## Pull request titles

| What you did | Title |
|--------------|-------|
| All clusters | `upgrade addon podinfo to 6.8.0 on all clusters` |
| Chosen clusters | `upgrade addon podinfo to 6.8.0 on clusters spoke-1` |
| Several addons | `upgrade addons on all clusters: a to 1, b to 2` |
| Version goes down | starts with `downgrade addon ...` |

The preview shows the same title.

## Auto-Merge

To auto-merge upgrade PRs without manual review, set the Helm value:

```yaml
connection:
  gitops:
    prAutoMerge: "true"
```

That is the way to do it — the chart turns the value into the setting the
server reads, so you never have to type the variable name yourself. See
[Git-Native Server Configuration](../operator/git-native-config.md).

If you set it by hand instead, the name is `SHARKO_CONN_GITOPS_PR_AUTO_MERGE`:

```yaml
extraEnv:
  - name: SHARKO_CONN_GITOPS_PR_AUTO_MERGE
    value: "true"
```

!!! danger "If you copied an older version of this page, your server will not start"
    This page used to show the same block naming
    `SHARKO_GITOPS_PR_AUTO_MERGE` — the name without `CONN_` in it.
    **Sharko has never read that name.** It was ignored in silence, so
    auto-merge was never on for anyone who set it, and from this release a
    `SHARKO_` name Sharko does not recognise stops the server at startup
    instead of being ignored. If that block is in your values file, your
    next upgrade will not come up. Fix the name, or delete the block and
    use `connection.gitops.prAutoMerge` above.

!!! warning
    Auto-merge is convenient but skips human review. Enable it only for addons where automated testing provides sufficient confidence.
