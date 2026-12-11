# Notifications

Sharko surfaces important events through the notification bell in the top-right corner of the UI. Notifications are generated server-side and do not require external alerting infrastructure.

## Notification Types

| Type | Trigger |
|------|---------|
| **Upgrade available** | A newer version of a catalog addon is detected |
| **Drift detected** | A cluster is set to a different addon version than the catalog. The note reads "Set to <version>, catalog has <catalog version>" |
| **Connection to a cluster failed** | The last connection check for a cluster failed. One note per cluster. Two things can raise it. (1) ArgoCD says it cannot connect to the cluster: the note goes away when ArgoCD connects again. (2) Sharko's own check with the login it stores for the cluster failed (a test you ran, or the read-only check Sharko runs by itself on a schedule, set by `SHARKO_CLUSTER_CHECK_INTERVAL`): the note goes away when that check passes, which is the next automatic check after you fix the login, or sooner if you press Test connection. If both raised it, it stays until both are fine |
| **Connection notes for Git and ArgoCD** | Sharko cannot reach its Git connection, or ArgoCD refused Sharko's token or cannot sync the repo. They go away on their own when the connection works again |

## Viewing Notifications

Click the **bell icon** in the top navigation bar to open the notification panel. Unread notifications are indicated by a badge on the bell.

Each notification shows:

- The affected addon or cluster
- The nature of the issue (version mismatch, a broken connection, etc.)
- A **Go to** link that navigates directly to the relevant page

## How Often the Bell Updates

The bell keeps asking the server for new notes. While a connection problem is open, it asks more often, so the note goes away soon after you fix the problem. A connection note has an **Open Cluster connections** link that takes you to the page where you can fix it.

## Upgrade Alerts

When a newer version of an addon is available (based on Helm chart version checks), Sharko generates an upgrade alert for each affected addon. The alert includes:

- Current version in the catalog
- Latest available version

A pre-release (a beta or a release candidate) is never announced as an upgrade or as a major update. Notes that stop being true go away at the next check.
- Number of clusters that would be affected by an upgrade

Click the alert to jump to the upgrade workflow. See [Upgrades](upgrades.md) for step-by-step instructions.

## Drift Alerts

Drift alerts are raised when the version Git asks for on a cluster differs from the catalog version. This happens when a cluster has its own version for an addon, for example after an upgrade of chosen clusters only.

The alert names the cluster and both versions. To bring the cluster in line, upgrade the addon for all clusters, or for that cluster, on the addon's **Upgrade** tab. See [Upgrades](upgrades.md).

## Dismissing Notifications

Individual notifications can be dismissed by clicking the **×** on each item. Dismissed notifications do not reappear unless the underlying condition re-triggers.

To clear all notifications, click **Mark all as read** at the top of the notification panel.

## Notification Settings

Notifications are generated on every health check cycle. The check interval is controlled server-side and is not currently user-configurable. Future versions will support configurable alert channels (Slack, PagerDuty, email).

!!! note "External alerting"
    For alerting through your own on-call tooling (paging, chat channels), expose Sharko's health endpoint `/api/v1/health` and fleet status endpoint `/api/v1/fleet/status` to your existing monitoring stack (Prometheus, Datadog, etc.). These endpoints return structured JSON suitable for alert rules.
