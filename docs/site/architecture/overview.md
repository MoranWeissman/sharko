# Architecture Overview

Sharko is a server-first system. The server runs in-cluster alongside ArgoCD and holds the platform credentials. The CLI, UI, and integrations are thin clients that talk to the server's REST API.

## System Diagram

```
Developer laptop:
  sharko CLI ---------> Sharko Server API

Backstage / Port.io:
  plugin -------------> Sharko Server API

Terraform / CI:
  curl / CLI ---------> Sharko Server API

Sharko Server (in-cluster):
  +-- UI (React dashboard)
  +-- API (read + write endpoints)
  +-- Orchestrator (workflow engine, Git-serialized via mutex)
  +-- ArgoCD client (account token auth)
  +-- Git client (GitHub, Azure DevOps)
  +-- Secrets provider (AWS SM, K8s Secrets)
  +-- Remote client (deliver secrets to remote clusters)
  +-- AI assistant (multi-provider)
  +-- Swagger UI (/swagger/index.html)
```

## Why Server-First

- **Platform credentials stay on the cluster.** No ArgoCD tokens, Git tokens, or AWS credentials on developer laptops. The CLI does keep your own Sharko session token in `~/.sharko/config` on the machine you run it from.
- **One `sharko login`** replaces configuring ArgoCD + Git + AWS locally.
- **Every consumer uses the same API** — the UI, CLI, Backstage, Terraform, and CI/CD pipelines all talk to the same REST endpoints.
- **One place records every operation** — all operations go through one server, so there is a single in-memory activity history and a single stream of log lines to monitor.

## The Orchestrator Pattern

All write operations follow the same pattern. HTTP handlers are thin — they validate the request and delegate to the Orchestrator:

```
HTTP Handler
  |
  +-- Validates request
  +-- Gets ArgoCD client from ConnectionService
  +-- Gets Git provider from ConnectionService
  |
  v
Orchestrator
  |
  +-- Acquires gitMu (serializes all Git operations)
  +-- Step 1: Fetch credentials from provider
  +-- Step 2: Register in ArgoCD
  +-- Step 3: Create values file
  +-- Step 4: Create PR in Git
  +-- Step 5: Auto-merge if PRAutoMerge=true
  +-- Releases gitMu
```

A mutex (`gitMu`) serializes all Git operations, preventing concurrent PRs from conflicting on the same branch.

## Tech Stack

| Layer | Technology |
|-------|------------|
| Backend | Go 1.26, `net/http`, Cobra CLI framework |
| Frontend | React 19, TypeScript, Vite |
| Styling | Tailwind CSS v4, shadcn/ui components |
| GitOps | ArgoCD ApplicationSets, Helm charts |
| API docs | Swagger / OpenAPI (swag) |
| Secrets | AWS Secrets Manager, Kubernetes Secrets |
| AI | OpenAI, Claude, Gemini, Ollama, custom OpenAI-compatible |

## Secrets Providers

Sharko uses a pluggable provider interface to fetch cluster kubeconfigs:

| Provider | Description |
|----------|-------------|
| `aws-sm` | AWS Secrets Manager — uses IRSA on EKS; anywhere else it needs an access key ([how](../operator/configuration.md#aws-login-outside-eks)) |
| `k8s-secrets` | Kubernetes Secrets — no cloud dependency, simpler setup |
| `gcp` | GCP (stub) — OAuth2 token generation. Planned for community contribution |
| `azure` | Azure (stub) — Azure AD token generation. Planned for community contribution |

Implement the `ClusterCredentialsProvider` interface to add a custom provider:

```go
type ClusterCredentialsProvider interface {
    GetCredentials(clusterName string) (*Kubeconfig, error)
    ListClusters() ([]ClusterInfo, error)
}
```

### Multi-Cloud Provider Architecture

The interface is designed for multi-cloud from the start. The provider abstraction means the Sharko server, orchestrator, and secrets reconciler are all cloud-agnostic — they receive a `*Kubeconfig` regardless of which cloud the credentials came from.

```
ClusterCredentialsProvider interface
  |
  +-- aws-sm     → IRSA → AWS SM GetSecretValue → kubeconfig or STS token
  +-- k8s-secrets → in-cluster K8s client → Secret data["kubeconfig"]
  +-- gcp (stub) → oauth2 TokenSource → GKE cluster credentials [PLANNED]
  +-- azure (stub) → Azure AD credential → AKS kubeconfig [PLANNED]
  +-- custom     → implement the interface, register with New() factory
```

The GCP and Azure stubs define the interface boundary. Community contributions implementing them are welcome — see `internal/providers/` for the AWS SM implementation as a reference.

### AWS SM — Credential Flow

The `aws-sm` provider supports two secret formats and auto-detects which is in use:

```
AWS Secrets Manager
  |
  | GetSecretValue("{prefix}{cluster-name}")
  v
Format detection (internal/providers/aws_sm.go)
  |
  +-- Parses as JSON with a non-empty "host" key? → structured EKS descriptor
  |     → resolve the IAM role to assume (precedence: the secret's own
  |       "roleArn" > the cluster's registered role_arn > connection default)
  |     → presign STS GetCallerIdentity (60s expiry, matching argocd-k8s-auth)
  |     → k8s-aws-v1.<base64url(presigned-url)> token
  |     → build kubeconfig from host + caData + fresh token
  |
  +-- Anything else → parse as a raw kubeconfig YAML
```

The STS path requires IRSA — the Sharko pod's service account is annotated with an IAM role ARN that has `secretsmanager:GetSecretValue`, `eks:DescribeCluster`, and optionally `sts:AssumeRole` for cross-account clusters. See [IRSA Setup](../operator/configuration.md#irsa-setup).

## Connection Management

ArgoCD and Git connections are stored encrypted in a Kubernetes Secret (`sharko-connections`), using AES-256-GCM. Connections are managed through the Settings UI — no restart required when updating connections.

## AI Assistant

The AI assistant runs as an agent loop with tool-calling capabilities. It has 25 read tools and 5 write tools. Every signed-in user can chat and use the read tools. The read tools answer from the same services as the screens, so the assistant's cluster and add-on numbers are the dashboard's numbers.

The write tools (enable or disable an add-on, change a catalog version, sync or refresh an ArgoCD app) are offered to the model only when the Helm value `gitops.actions.enabled` is `true`. That Helm value is the only switch: there is none in the AI settings, and a saved AI setting never turns it on or off. When it is off, Sharko refuses a call for a write tool before it runs. When it is on, each write tool needs the same role as the same action done by hand (`operator` for all five), and a viewer is refused. There is no separate "are you sure" step in the chat: the assistant is told to ask first, and a change to Git still goes through a pull request. On a repo in the current (v4) layout the add-on write tools do not write; they point to the Add-ons screen.

The assistant can keep short notes for a user (`save_memory`). Notes belong to the signed-in user who saved them: only that user's chats see them, and they are given to the model as quoted text marked as the user's words, not as instructions. Each user keeps at most 20 notes of up to 500 bytes. A letter with an accent or a letter that is not Latin takes 2 to 4 bytes, so such notes hold fewer letters; a longer note is cut. The notes file lives in the pod's `/tmp`, so a restart usually clears it. Notes saved by an older Sharko were shared by every user and have no owner, so they are not loaded at all.

Multi-provider support means you can use any combination of cloud models or self-hosted Ollama, configured per-deployment.

## Secrets Reconciler Architecture

The secrets reconciler is a background subsystem that keeps addon secrets fresh on remote clusters without requiring External Secrets Operator:

```
Secrets Provider (AWS SM / K8s Secrets)
  |
  |  GetSecret(path) — fresh fetch, no cache
  v
secrets.Reconciler (Sharko Server)
  |
  +-- SHA-256 hash comparison (skip write if unchanged)
  |
  v
remoteclient → K8s Secret on remote cluster
  labeled: app.kubernetes.io/managed-by: sharko

Trigger sources:
  1. time.Ticker  — default every 5 minutes (the backstop; catches everything else)
  2. PR merge     — any tracked pull request merging nudges the reconciler
                    right away, so an addon enabled through Sharko gets its
                    secret without waiting for the next tick
  3. Webhook      — POST /api/v1/webhooks/git. Refused unless the call is
                    signed with the shared secret an operator configured;
                    with no shared secret set, this route is closed
  4. Manual       — POST /api/v1/secrets/reconcile
```

ArgoCD is configured with a resource exclusion to ignore these labeled secrets. This prevents ArgoCD from deleting secrets that are not in Git — the secrets are managed exclusively by the Sharko reconciler.

## Operations Engine

Long-running workflows (init, large batch operations) use the async operations engine:

```
HTTP Handler
  |
  +-- Creates OperationSession (ID, status=pending)
  +-- Returns 202 Accepted + operation_id
  |
  Goroutine (async):
    +-- Runs workflow steps, appends to session.Log
    +-- Sets status = running → succeeded / failed
  |
Client:
  +-- GET /api/v1/operations/{id}    — polls for status
  +-- POST /api/v1/operations/{id}/heartbeat — keep-alive (required every 15s)
```

Sessions expire if the client stops sending heartbeats. This prevents orphaned sessions from accumulating when a client disconnects mid-operation.

## Managed vs Discovered Clusters

Sharko distinguishes clusters by whether they have a values file in the addons Git repo:

```
ArgoCD cluster registry
  |
  +-- Has a Sharko values file in Git?
        YES → "managed"   — full Sharko lifecycle
        NO  → "discovered" — read-only in Sharko, can be adopted
```

The `GET /api/v1/clusters` response includes a `"managed": bool` field on each entry. The UI lists managed clusters as the main Clusters page; discovered clusters collapse into a single hint line with a count, which opens **Register New Cluster** pre-set to adopt one of them — same **Adopt** action underneath, creating the initial values file via PR.

## Notifications

Sharko includes a background notification checker (`internal/notifications/`) that fires on a configurable timer (default 24h):

```
notifications.Checker (Sharko Server)
  |
  +-- For each addon in catalog:
  |     fetch Helm repo index → compare semver
  |     major version bump? → security_advisory notification
  |
  +-- Version drift check (per-cluster vs catalog)
  |     diverged clusters → version_drift notification
  |
  v
notifications.Store (in-memory, read/unread state)
  |
  GET /api/v1/notifications          → list all
  POST /api/v1/notifications/{id}/read → mark read
```

Security advisory notifications are raised when an addon has a new **major** version available (e.g., v3 → v4). These are surfaced prominently in the UI notification bell with an amber shield icon.

## Audit Log

Every write operation that passes through the API is recorded in the audit log. The in-app feed shows what happened **since Sharko started**: it is held in memory only and empties on every pod restart, and nothing else keeps a copy — see [what Sharko keeps and for how long](../operator/audit-log.md). The durable reconciliation evidence is elsewhere: the Git commits themselves and the applied-revision annotations Sharko stamps on the Secrets it writes.

```
HTTP Handler (write operation)
  |
  +-- requireAdmin check
  +-- Execute operation
  |
  v
audit.Logger
  +-- Records: actor, action, target, result, timestamp, detail
  +-- Stores in-memory ring buffer (last N entries, configurable)
  |
  GET /api/v1/audit     → list entries (admin only)
  GET /api/v1/audit?cluster=<name>  → filter by cluster
  GET /api/v1/audit?addon=<name>    → filter by addon
```

Audit entries capture:
- `actor` — username from the session, or API key name for token-authenticated requests
- `action` — operation name (`register_cluster`, `remove_addon`, `upgrade_addon`, etc.)
- `target` — the primary resource name (cluster name or addon name)
- `result` — `success` or `failure`
- `detail` — optional additional context (e.g., PR URL created, error message on failure)
- `timestamp` — RFC3339 UTC

The activity history lives only in that ring buffer. It is never written to disk or to Git, and `persistence.enabled: true` does not change that — that volume backs the on-disk state under `/app/data`, and no activity entry is ever written there. Every entry is gone when the pod restarts. Sharko's own pod log carries ordinary log lines rather than activity entries, so shipping it to a log system does not reproduce this list either; the durable record of what changed is the Git/PR history in your repo.

## GitOps Flow

Every write operation that changes fleet state:

1. Sharko modifies files in the addons repo (values files, cluster directories)
2. Batch file changes are committed atomically via the Git tree API (`BatchCreateFiles`)
3. A PR is opened in Git
4. ArgoCD watches the repo and syncs the ApplicationSet after the PR is merged
5. The ApplicationSet generates ArgoCD Applications per-cluster, per-addon

Sharko changes your addons only through a pull request. Apart from its own settings, it writes two things directly, without Git: the ArgoCD cluster Secret for each managed cluster, and the secrets that some addons need. First-run setup also adds your repo connection and the engine app to ArgoCD once. The diagram below traces this end to end for a cluster registration: the orchestrator commits and opens the PR, the merge (manual or auto-merge) wakes the cluster reconciler, and the reconciler is what actually writes the ArgoCD cluster Secret and addon labels that the ApplicationSet reads.

![UI/API request flows through the orchestrator to a Git PR; once the PR merges, the cluster reconciler writes the ArgoCD cluster Secret and addon labels, and the ApplicationSet generates the Application that deploys the addon.](../assets/diagrams/02-pr-write-path.drawio.svg)

This means Sharko's state is always reflected in Git — the addons repo is the source of truth, not the Sharko database.

When `SHARKO_CONN_GITOPS_PR_AUTO_MERGE=true`, Sharko also deletes the feature branch immediately after a successful merge (`DeleteBranch`). Branch cleanup is best-effort — a failure is logged but does not affect the operation result.
