# API Endpoints

Key endpoints reference. For full request/response schemas, use the interactive [Swagger UI](../api/overview.md#interactive-documentation) or see [docs/api-contract.md](https://github.com/MoranWeissman/sharko/blob/main/docs/api-contract.md).

## Read Endpoints

### Clusters

| Method | Path | Description |
|--------|------|-------------|
| `GET` | `/api/v1/clusters` | List all registered clusters with health stats |
| `GET` | `/api/v1/clusters/{name}` | Cluster detail with addon status |
| `GET` | `/api/v1/clusters/available` | Clusters ArgoCD already connects to that Sharko does not manage yet |
| `GET` | `/api/v1/providers/clusters` | Clusters in the credentials backend, and which ones Sharko already has. A cluster counts as already had when its name is in Git or ArgoCD, when its secret path is used, when a register pull request for it is open, or when ArgoCD has the same address. `registered_as` gives the other name. Answers `502` when Git cannot be read |

List endpoints support pagination via `?page=<n>&per_page=<n>` query params. A value that is not a whole number of 1 or more answers `400`.

#### Filtering and Sorting

`GET /api/v1/clusters` and `GET /api/v1/addons/catalog` accept additional query params:

| Param | Example | Description |
|-------|---------|-------------|
| `?sort=<field>` | `?sort=name` | Sort by field. Prefix with `-` for descending: `?sort=-health` |
| `?filter=<pred>` | `?filter=env:prod` | Filter predicate. Multiple params are AND-joined |

Supported sort fields for clusters: `name`, `env`, `health`, `addon_count`.
Supported filter predicates for clusters: `env:<value>`, `health:<value>`, `addon:<name>`.

### Addons

| Method | Path | Description |
|--------|------|-------------|
| `GET` | `/api/v1/addons/catalog` | Addon catalog with deployment stats |
| `GET` | `/api/v1/addons/catalog?ai_summary=true` | Catalog with AI-generated summaries included inline (requires `ai.enabled: true`) |
| `GET` | `/api/v1/addons/version-matrix` | Version matrix: addon × cluster grid |

Each add-on deployment in an answer has a `reason` field when the add-on is in `error` or failing. It is Sharko's own sentence about the kind of problem, for example a values file with broken YAML or a chart version that does not exist. It never repeats ArgoCD's own text, because that text can quote the repository address.

### Fleet

| Method | Path | Description |
|--------|------|-------------|
| `GET` | `/api/v1/fleet/status` | Cluster status overview |
| `GET` | `/api/v1/observability/overview` | ArgoCD health groups and sync activity |

### Notifications

| Method | Path | Description |
|--------|------|-------------|
| `GET` | `/api/v1/notifications` | List all notifications (upgrade available, version drift, security advisories) |
| `POST` | `/api/v1/notifications/{id}/read` | Mark a notification as read |

### Tokens & Secrets

| Method | Path | Description |
|--------|------|-------------|
| `GET` | `/api/v1/tokens` | List API keys (any signed-in user; never shows the key values) |
| `GET` | `/api/v1/clusters/{name}/secrets` | List managed secrets on a cluster |

The managed secrets answer (`GET /api/v1/system/managed-secrets`) lists each engine with `puts_back_on_its_own`. It says whether Sharko puts a changed or deleted connection back without anyone clicking Sync. The old name, `self_heals`, is still sent next to it for now, with the same value, and will be removed in a later version. Read `puts_back_on_its_own`. Each engine also reports `last_error`, `last_error_cluster` and `last_error_at` for its latest failure.

### Audit Log

| Method | Path | Description |
|--------|------|-------------|
| `GET` | `/api/v1/audit` | List audit log entries (any signed-in user) — records all write operations with actor, timestamp, and result |
| `GET` | `/api/v1/audit?cluster=<name>` | Filter audit entries by cluster |
| `GET` | `/api/v1/audit?addon=<name>` | Filter audit entries by addon |
| `GET` | `/api/v1/audit?limit=<n>&before=<cursor>` | Paginate results (default `limit=100`) |

Audit log entries include: `id`, `timestamp`, `actor` (username or API key name), `action` (e.g., `register_cluster`, `upgrade_addon`), `target` (cluster or addon name), `result` (`success` / `failure`), and an optional `detail` string.

Sharko holds this activity history in memory only. It starts empty again after a restart, so it is not a durable record — the durable record of what changed is the Git/PR history in your repo. See [Activity history](../operator/audit-log.md) for what it keeps and for how long.

---

### Errors you can match on

- A secrets store test that AWS turned down answers with `ERR_AWS_LOGIN_REFUSED`. One that never got an answer from AWS says `ERR_AWS_UNREACHABLE`. One where Sharko has no AWS login at all says `ERR_AWS_NO_LOGIN`.
- A Git or ArgoCD test that the host turned away because Sharko asked too often says `ERR_UPSTREAM_RATE_LIMIT`. Wait a minute or two, then test again.
- `POST /api/v1/clusters/{name}/test` for a name Sharko does not know says `ERR_UNKNOWN_CLUSTER`.
- `DELETE` of a connection that does not exist answers `404`.
- `GET /api/v1/prs/merged` says `pr_provider_unreachable` (`502`) when Sharko could not read the merged pull requests from your Git provider, and `upstream_rate_limit` (`429`) when the Git provider says Sharko asked too often. It used to answer `500` with the Git provider's own error text, which could carry the repository token.
- The cluster and fleet answers report why ArgoCD could not be read as `argocd_unavailable_reason` or `argo_unavailable_reason`: `auth_refused`, `unreachable` or `answered_with_error`.

## Write Endpoints

Write endpoints need the `operator` role or higher. The ones that reach past the caller's own work (removing clusters or addons, managing users, changing the AI provider) need `admin`. See [Security → Application Roles](../operator/security.md#application-roles) for the full list.

### Clusters

| Method | Path | Description |
|--------|------|-------------|
| `POST` | `/api/v1/clusters` | Register a cluster |
| `POST` | `/api/v1/clusters/batch` | Batch register up to 10 clusters |
| `DELETE` | `/api/v1/clusters/{name}` | Deregister a cluster |
| `PATCH` | `/api/v1/clusters/{name}` | Update addon labels |
| `POST` | `/api/v1/clusters/{name}/refresh` | Refresh cluster credentials |
| `POST` | `/api/v1/clusters/{name}/secrets/refresh` | Deliver the Git-defined addon secrets to a cluster now (optionally `?addon=` for one addon; the addon must be defined in the Git catalog) |
| `POST` | `/api/v1/clusters/{name}/test` | Test cluster connectivity (returns `{"reachable": bool, "version": "..."}`) |
| `POST` | `/api/v1/clusters/{name}/unadopt` | Stop Sharko managing an adopted cluster. Opens a pull request that removes it from Git and keeps the ArgoCD connection (body: `{"yes": true}`). Answers `502` when the un-adopt did not happen, or `409` when another removal of the same cluster still waits in its pull request |
| `POST` | `/api/v1/clusters/adopt` | Adopt one or more discovered ArgoCD clusters into Sharko management (body: `{"clusters": [...]}`) |
| `POST` | `/api/v1/clusters/{name}/doctor` | Run the [connection doctor](../operator/connection-doctor.md) — six real-attempt checks with plain-English fixes |
| `POST` | `/api/v1/clusters/{name}/reconcile` | Trigger a manual cluster-secret reconcile ("Sync now") — returns `202`, read the result from `last_reconcile` on the next `GET`. This is a fleet-wide reconcile pass, not scoped to just the named cluster. |

### Addons

| Method | Path | Description |
|--------|------|-------------|
| `POST` | `/api/v1/addons` | Add addon to catalog |
| `DELETE` | `/api/v1/addons/{name}?confirm=true` | Remove addon from catalog and all clusters |
| `POST` | `/api/v1/addons/{name}/upgrade` | Upgrade addon (all clusters, or one with `cluster`) |
| `POST` | `/api/v1/addons/upgrade-batch` | Upgrade multiple addons in one PR |
| `POST` | `/api/v1/upgrade/ai-summary` | Generate an AI summary of an addon's upgrade impact (body: `{"addon_name": "...", "target_version": "..."}`) |

### Addon Secrets

The `/addon-secrets` definition endpoints were removed in v4.0.0. Addon secret
definitions live only in the Git catalog (the `secrets:` block on a v3 catalog
entry, the `push:` block on a v4 one); the background addon-secret sync and
`POST /api/v1/clusters/{name}/secrets/refresh` both read from there.

### Tokens

| Method | Path | Description |
|--------|------|-------------|
| `POST` | `/api/v1/tokens` | Create an API key |
| `POST` | `/api/v1/tokens/{name}/renew` | Give an existing API key a fresh window |
| `DELETE` | `/api/v1/tokens/{name}` | Revoke an API key |

### Initialization

| Method | Path | Description |
|--------|------|-------------|
| `POST` | `/api/v1/init` | Initialize addons repo from templates (async — returns `operation_id`) |

### Operations

| Method | Path | Description |
|--------|------|-------------|
| `GET` | `/api/v1/operations/{id}` | Get operation status and log lines |
| `POST` | `/api/v1/operations/{id}/heartbeat` | Keep-alive for an active operation session |

### Secrets

| Method | Path | Description |
|--------|------|-------------|
| `POST` | `/api/v1/secrets/reconcile` | Trigger immediate secrets reconcile (all clusters or specific cluster) |
| `GET` | `/api/v1/secrets/status` | Addon-secret sync status per cluster (last run, hash result, errors) |

### Webhooks

| Method | Path | Description |
|--------|------|-------------|
| `POST` | `/api/v1/webhooks/git` | Git push webhook. Every call must carry an HMAC-SHA256 signature matching the shared secret an operator configured; with no shared secret configured this endpoint refuses every call |

---

## Example Requests

### Register a Cluster

```bash
curl -X POST https://sharko.your-domain.com/api/v1/clusters \
  -H "Authorization: Bearer <token>" \
  -H "Content-Type: application/json" \
  -d '{
    "name": "prod-eu",
    "addons": ["cert-manager", "monitoring"],
    "region": "eu-west-1",
    "env": "prod"
  }'
```

**Request fields:**

| Field | Type | Required | Description |
|-------|------|----------|-------------|
| `name` | string | Yes | Cluster name (used as the directory name in Git) |
| `addons` | string[] | No | Addons to enable on registration |
| `region` | string | No | AWS region (for `aws-sm` provider) |
| `env` | string | No | Environment label (`dev`, `staging`, `prod`, etc.) |
| `secret_path` | string | No | Override the path used to look up credentials in the secrets provider. Defaults to the cluster `name`. Use when the secret key differs from the cluster name (e.g., `"clusters/prod/prod-eu"`). |

When a cluster cannot be found at the expected path, the API returns 404 with a `suggestions` array of close matches found in the provider:

```json
{
  "error": "cluster not found",
  "suggestions": ["clusters/prod/prod-eu", "clusters/staging/prod-eu"]
}
```

### Upgrade an Addon

```bash
curl -X POST https://sharko.your-domain.com/api/v1/addons/cert-manager/upgrade \
  -H "Authorization: Bearer <token>" \
  -H "Content-Type: application/json" \
  -d '{
    "version": "1.15.0"
  }'
```

The body takes `version`, and optionally `cluster` (move one cluster only), `dry_run` and `auto_merge`. Without `cluster` the upgrade is for all clusters: one pull request that changes the version in `catalog.yaml`.

The answer can carry `warnings`, a list of plain sentences (for example a cluster that was left on a newer version, or values that still belong to the old chart).

| Code | Status | Meaning |
|------|--------|---------|
| `version_not_found` | 400 | The version is not in the addon's chart repository. Nothing was changed. |
| `nothing_to_change` | 400 | The addon is already on that version. |
| `chart_repo_unreadable` | 502 | Sharko could not check the version, because the chart repository could not be reached, asks for a sign-in, or has a list of versions bigger than 10 MB (the most Sharko reads). Nothing was changed. For the last two, trying again will not help. |
| `catalog_unreadable` | 502 | Sharko could not read `catalog.yaml`, so it could not check or change the version. Nothing was changed. |
| `empty_catalog_file` | 422 | `catalog.yaml` is in the repo but has nothing in it. Nothing was changed. |
| `cluster_file_invalid` | 422 | A cluster file in `cluster-addons/` is not valid. The message names the file. Nothing was changed. |
| (none) | 404 | The addon is not in the catalog. |

`POST /api/v1/addons/upgrade-batch` and `POST /api/v1/addons/{name}/upgrade-clusters` use the same codes.

Any other failure (most often Git turning the change down) answers `502` with no code and no details. The reason is in the Sharko server log.

`GET /api/v1/upgrade/{addonName}/versions`, `GET /api/v1/upgrade/{addonName}/recommendations`, `POST /api/v1/upgrade/check` and `POST /api/v1/upgrade/ai-summary` answer `404` with code `not_in_catalog` for an addon that is not in the catalog: "<addon> is not in your catalog. Check the name, or add it to the catalog first." `POST /api/v1/upgrade/ai-summary` answers `409` with code `ai_not_configured` while AI is off: "AI is off, so Sharko cannot write a summary of this upgrade. An admin can set it up in Settings, AI Provider." Both used to answer `500`.

`POST /api/v1/upgrade/check` and `POST /api/v1/upgrade/ai-summary` answer `400` with code `version_not_found` for a `target_version` that the chart repository does not list: "Version <version> of <addon> was not found in its chart repository (<repository>). Pick a version that the repository lists." That used to answer `500` too.

`PATCH /api/v1/catalog/addons/{name}` (edit an addon in the catalog) answers `400` with code `nothing_to_change` when the edit asks for what the entry already has, and opens no pull request: "Your catalog already has <addon> set this way. Nothing to change, and no pull request was opened." That used to open a pull request with no change in it.

`DELETE /api/v1/catalog/addons/{name}` (remove an addon from the catalog) first checks which clusters use the addon, also for a preview and for the impact report. When a cluster file in `cluster-addons/` is not valid, it answers `422` with code `cluster_file_invalid`: "<file> is not a valid cluster file, so Sharko could not check which clusters use <addon>. Nothing was changed. Fix that file in Git, then try again." When Git does not give a cluster file back, it answers `502` with a sentence that names the file and says that nothing was changed. The same pull request also deletes the add-on's entries (the `enabled: false` ones) from every `cluster-addons/<cluster>.yaml`, and leaves the other add-ons in those files as they are. If the add-on is still enabled on any cluster, nothing is removed.

The `POST /api/v1/upgrade/check` answer has a list `follows_default`: settings in the global values file that move with the chart on an all-clusters upgrade. They are not conflicts. Version matrix cells have a field `ahead_of_catalog`, and ArgoCD application data has `synced_revision` (the version ArgoCD really deployed last).

### Batch Upgrade

```bash
curl -X POST https://sharko.your-domain.com/api/v1/addons/upgrade-batch \
  -H "Authorization: Bearer <token>" \
  -H "Content-Type: application/json" \
  -d '{
    "upgrades": [
      {"name": "cert-manager", "version": "1.15.0"},
      {"name": "ingress-nginx", "version": "4.9.0"}
    ]
  }'
```

### API Keys (Tokens)

API keys are the machine door into Sharko: a CI job, a Terraform run, or an
internal tool holds one instead of a username and password.

#### How long a key lasts

**Every key you create expires after 90 days.** That is the default. Ask for a
different window with `expires_in_days` — anything from **1 to 365 days**.
There is no "never expires" option for new keys.

#### Create a key

```bash
curl -X POST https://sharko.your-domain.com/api/v1/tokens \
  -H "Authorization: Bearer <token>" \
  -H "Content-Type: application/json" \
  -d '{
    "name": "ci-pipeline",
    "role": "viewer",
    "expires_in_days": 30
  }'
```

```json
{
  "name": "ci-pipeline",
  "token": "sharko_a1b2c3d4e5f6a7b8c9d0e1f2a3b4c5d6",
  "role": "viewer",
  "expires_at": "2026-08-29T09:14:22Z"
}
```

The `token` value is shown **once**, right here. Store it immediately — Sharko
keeps only a bcrypt hash and cannot show it to you again.

#### List keys

```bash
curl https://sharko.your-domain.com/api/v1/tokens \
  -H "Authorization: Bearer <token>"
```

Each entry carries a `status`:

| `status` | What it means |
|----------|---------------|
| `active` | Has an expiry date that is still ahead. Works normally. |
| `expired` | The expiry date has passed. Every request with it is refused. |
| `legacy-no-expiry` | Stored before Sharko put expiry dates on keys, so it has none. It keeps working — we do not force it to expire. Create a replacement when you get the chance so it picks up an expiry. |

Keys within 14 days of their expiry also report `expiring_soon: true`, so the
UI can nudge you before anything breaks.

The list never contains the key value or its hash — only the name, role,
dates, and status.

#### Renew a key

Renewing pushes the expiry out by a fresh window, counted from now. **The key
value does not change**, so every pipeline already holding it keeps working —
nothing to redeploy.

```bash
curl -X POST https://sharko.your-domain.com/api/v1/tokens/ci-pipeline/renew \
  -H "Authorization: Bearer <token>" \
  -H "Content-Type: application/json" \
  -d '{"expires_in_days": 180}'
```

Leave the body out entirely to get the default 90 days. Renewing works on an
expired key too — it starts working again straight away.

#### Revoke a key

```bash
curl -X DELETE https://sharko.your-domain.com/api/v1/tokens/ci-pipeline \
  -H "Authorization: Bearer <token>"
```

Revoking is immediate. There is no grace period and no undo — make a new key
if you need one.

#### Key names

"An API key name can use letters, numbers, dots, dashes and underscores, with no spaces, up to 63 characters." A key cannot have the name of a user, and a user cannot have the name of a key. The names Sharko uses for its own work are refused for keys and for users, in any mix of capital letters: `sharko`, `sharko-bot`, `system`, `anonymous`, `unknown`, `ai-agent` and `webhook`. The answer is 400, for example "The name "system" is kept for Sharko's own work. Pick another name."

#### What a refused key looks like

An **expired** key gets a `401` that names it, because whoever sent it already
holds it:

```json
{"error": "API token \"ci-pipeline\" expired on 2026-08-29 — renew it or create a new one, then try again"}
```

A key that was **revoked, mistyped, or never existed** gets a flat `401`:

```json
{"error": "unauthorized"}
```

That difference is deliberate: someone guessing at key names learns nothing.

Two more refusals name the key (both `401`):

- `API token "NAME" cannot be used: the user who created it is disabled`. The key works again when the user is enabled again. When a user is deleted, the keys they created are revoked; the `DELETE /users/{name}` answer lists them in `revoked_api_keys`. A password reset (`POST /users/{name}/reset-password`) revokes them too and lists them the same way, unless the body is `{"revoke_api_keys": false}`. A reset or a delete that stops half way answers `500` with a sentence that says what was done; `revoked_api_keys` still lists the keys already revoked, and they stay revoked. A user name that does not exist answers `404` on all three user calls (`PUT`, `DELETE` and the reset).
- `API token "NAME" cannot be used: a user has the same name. Revoke this token and create one with another name`.

An API key cannot change a password. `POST /auth/update-password` with a key answers `403`: "An API key has no password to change. Log in as the user to change that user's password."

The `POST /auth/login` answer and `GET /users/me` have the field `must_change_password`. When it is `true`, the user must pick a new password with `POST /auth/update-password` first. Until then every call from that login answers `403` with `code: "must_change_password"`, except `POST /auth/update-password`, `POST /auth/logout` and `GET /users/me`. This is true for a new user, after an admin reset the user's password, for the first `admin` from the install, after `sharko reset-admin`, and after an upgrade from 4.0.x while `admin` still uses the password in the Secret `sharko-initial-admin-secret`. An API key is never refused for this.

`GET /users/me` has the fields `api_key` (true or false) and `auth_type` (`api_key` or `session`). With a key, `username` is the name of the key.

#### Who can do what

| Action | Minimum role |
|--------|--------------|
| List keys | viewer |
| Create a key | operator |
| Renew a key you own | operator |
| Revoke a key you own | operator |
| Renew or revoke anyone else's key | admin |

### Poll an Operation

```bash
# Start init (returns operation_id):
curl -X POST https://sharko.your-domain.com/api/v1/init \
  -H "Authorization: Bearer <token>"
# Response: {"operation_id": "op_a1b2c3d4", "status": "running"}

# Poll until done:
curl https://sharko.your-domain.com/api/v1/operations/op_a1b2c3d4 \
  -H "Authorization: Bearer <token>"
# Response: {"id": "op_a1b2c3d4", "status": "succeeded", "log": [...]}

# Send heartbeat (required every 15s to keep session alive):
curl -X POST https://sharko.your-domain.com/api/v1/operations/op_a1b2c3d4/heartbeat \
  -H "Authorization: Bearer <token>"
```

### Trigger Secrets Reconcile

```bash
# Reconcile all clusters:
curl -X POST https://sharko.your-domain.com/api/v1/secrets/reconcile \
  -H "Authorization: Bearer <token>"

# Reconcile a specific cluster:
curl -X POST https://sharko.your-domain.com/api/v1/secrets/reconcile \
  -H "Authorization: Bearer <token>" \
  -H "Content-Type: application/json" \
  -d '{"cluster": "prod-eu"}'
```

### Check Secrets Status

```bash
curl https://sharko.your-domain.com/api/v1/secrets/status \
  -H "Authorization: Bearer <token>"
# Response: [{"cluster": "prod-eu", "last_run": "2026-04-06T10:00:00Z", "status": "ok", "secrets_pushed": 2}]
```

### Test Cluster Connectivity

```bash
curl -X POST https://sharko.your-domain.com/api/v1/clusters/prod-eu/test \
  -H "Authorization: Bearer <token>"
# Response (reachable):    {"reachable": true, "version": "v1.29.3"}
# Response (unreachable):  {"reachable": false, "error": "connection refused"}
```

### Adopt a Discovered Cluster

```bash
curl -X POST https://sharko.your-domain.com/api/v1/clusters/adopt \
  -H "Authorization: Bearer <token>" \
  -H "Content-Type: application/json" \
  -d '{"clusters": ["prod-eu"]}'
# Response: {"results": [{"name": "prod-eu", "status": "success", "git": {"pr_url": "https://github.com/.../pull/55"}}]}
```

### List Notifications

```bash
curl https://sharko.your-domain.com/api/v1/notifications \
  -H "Authorization: Bearer <token>"
# Response: [{"id": "notif_1", "type": "security_advisory", "title": "cert-manager major version available", "read": false, ...}]
```

### Filter and Sort Clusters

```bash
# Only prod clusters, sorted by health descending
curl "https://sharko.your-domain.com/api/v1/clusters?filter=env:prod&sort=-health" \
  -H "Authorization: Bearer <token>"
```
