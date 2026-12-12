# Settings

After the first-run wizard, all configuration lives in the **Settings** page, accessible from the left navigation panel.

!!! note "Looking for Sharko's own identity (ARN, detection method)?"
    That moved off this page. It now lives on the **System** page — one read-only screen showing the whole Sharko → ArgoCD → Git repo → clusters chain, plus the detected ArgoCD version against Sharko's tested range. The register-cluster dialog still shows a one-line identity summary, but the full detail is on System, not here.

## Connection

Sharko maintains one active ArgoCD connection and one active Git connection. You edit these in place — there is no list of multiple connections.

### ArgoCD

| Field | Description |
|-------|-------------|
| **Server URL** | ArgoCD server URL reachable from within the cluster (e.g., `https://argocd-server.argocd.svc.cluster.local`) |
| **Token** | ArgoCD account token with `applications:get`, `projects:get` permissions |

!!! tip "Generating an ArgoCD token"
    ```bash
    argocd account generate-token --account sharko
    ```
    Create a dedicated `sharko` account with read permissions. Do not use the admin token. The steps to create the account and log in first are in [Make the ArgoCD token first](../getting-started/first-run.md#make-the-argocd-token-first).

### Git

| Field | Description |
|-------|-------------|
| **Provider** | GitHub, Azure DevOps, or Gitea (see [Gitea Provider reference](../operator/gitea-provider.md) for Gitea-specific fields and limits). You pick it in the first-run wizard, and later in **Settings → Connection**, in the **Git provider** field. The field offers **Work it out from the address**, **GitHub (github.com)** and **Gitea**. GitHub Enterprise Server is not supported yet. |
| **Repository URL** | The addons repo URL (e.g., `https://github.com/your-org/addons-repo`) |
| **Personal Access Token** | PAT with `repo` read/write (GitHub), `Code (Read & Write)` (Azure DevOps), or an access token with repo read/write (Gitea) |

Sharko validates each connection when you save it. To re-test at any time:

```bash
sharko connect test
```

Or click **Test** in the Connection settings.

### CLI

```bash
# Configure the Git connection:
sharko connect \
  --git-provider github \
  --git-repo https://github.com/your-org/addons-repo \
  --git-token ghp_xxxx

# Verify:
sharko connect test

# Show current:
sharko connect list
```

### Rotating Credentials

When a token expires:

1. Generate a new token in GitHub or ArgoCD
2. In **Settings → Connection**, update the token field
3. Click **Save** — Sharko validates and re-encrypts the credential immediately

## Secrets Provider

Configure how Sharko fetches cluster kubeconfigs.

| Provider | Description |
|----------|-------------|
| `aws-sm` | AWS Secrets Manager — IRSA for auth on EKS, an access key anywhere else |
| `k8s-secrets` | Kubernetes Secrets — no cloud dependency |

**For `aws-sm`:** Set the AWS region. Sharko uses IRSA for authentication — configure the IRSA role annotation at Helm install time (see [Installation](../getting-started/installation.md#aws-secrets-manager-optional)). If Sharko does not run on EKS, it needs an access key instead. See [Give Sharko an AWS login](../operator/configuration.md#aws-login-outside-eks).

**For `k8s-secrets`:** The Kubernetes namespace where the secrets are stored is not set in Settings, because Settings has no field for it. Set it in the Helm values (`connection.provider.namespace`, and `connection.addonSecretProvider.namespace` for addon secret values). Saving your secrets backend in Settings keeps the namespace you set there.

## Server Settings

A handful of server-wide, admin-only toggles live in their own Settings sections (not Helm values — they're stored in Sharko's in-cluster settings store and take effect immediately, no restart needed).

### Connectivity Probe (`probe_mode`)

**Settings → Connectivity Probe.** Controls how Sharko confirms a newly registered cluster is reachable, before you've deployed a real addon to it.

| Value | Behavior |
|-------|----------|
| `check-app` (default) | Sharko deploys a tiny throwaway ArgoCD app to the new cluster and watches it sync, then removes it once your first real addon deploys. Proves the whole path end to end, but it is a real (transient) deployment. |
| `api-test` | Sharko never deploys anything — reachability comes straight from ArgoCD's own connection state to the cluster. |

```bash
curl -X PUT https://sharko.your-domain.com/api/v1/settings/probe-mode \
  -H "Authorization: Bearer <token>" \
  -H "Content-Type: application/json" \
  -d '{"probe_mode": "api-test"}'
```

### Allow legacy inline credentials

**Settings → same section as Connectivity Probe.** Server-wide, admin-only toggle (`allow_inline_credentials`, default **false**) that controls whether cluster registration is allowed to accept a pasted kubeconfig at all.

A pasted (inline) credential exists **only in the live ArgoCD cluster Secret** — it is never stored in Git, so Sharko cannot restore it from Git if that Secret is lost. That is why the paste path is off by default: it is a legacy escape hatch, not a recommended registration source.

| Value | Behavior |
|-------|----------|
| `false` (default) | Registrations that paste inline kubeconfig bytes are rejected with a plain message pointing at the supported credential providers. The **paste a kubeconfig** option does not appear in the UI. Pointing at an already-stored secret, minting an EKS token, or registering with no credentials at all all work as documented in [Adding a Cluster](clusters.md#adding-a-cluster). |
| `true` (legacy) | The paste path is re-enabled install-wide. Existing installs that depend on pasted registrations can turn this on explicitly — nothing existing is deleted or converted either way, and connections registered with a pasted kubeconfig keep working regardless of this setting. |

To move an existing pasted connection onto a supported provider, follow [Migrating Off Pasted (Inline) Credentials](../operator/migrate-inline-credentials.md). Once scoped RBAC lands (see the [roadmap](../community/roadmap.md)), this is planned to become a per-role permission rather than a single server-wide switch.

#### Where there is no settings store, the answer is always no

The setting is persisted in a Kubernetes ConfigMap, and Sharko only wires
that store up when it has an in-cluster Kubernetes client. Run Sharko
out-of-cluster — local development, a laptop binary, anything pointed at a
kubeconfig from outside — and there is no settings store at all.

In that situation:

- Reading the setting returns `false`. `GET /api/v1/settings/allow-inline-credentials`
  answers 200 with the static default.
- Writing it fails. `PUT` on the same path returns **503**, on purpose: a
  write with nowhere to persist to must be visible as an error rather than
  silently dropped.
- So a pasted kubeconfig is refused, and **there is no way to turn the paste
  path on.**

This is deliberate, not a gap waiting for a fix. Fail-closed is the right
answer for a credential path whose material can never be recovered from Git.

**What to do instead.** Do not go looking for a flag. Register the cluster
with a credential Sharko can re-read:

- **Point at a stored secret** — put the kubeconfig in AWS Secrets Manager or
  a Kubernetes Secret and register the cluster with a reference to it. Sharko
  re-reads it whenever it needs to, so the connection survives losing the
  ArgoCD Secret.
- **Let Sharko mint an EKS token** — for EKS, register with the cluster's own
  details. The details are kept in your secrets backend. Sharko makes a
  short-lived token from them, so you never paste a cluster token. On EKS,
  with an AWS role for Sharko's pod (IRSA or EKS Pod Identity), no long-lived
  AWS key is stored. When Sharko does not run on EKS, you give it an AWS
  access key, and that key is stored in a Kubernetes Secret. See
  [Give Sharko an AWS login](../operator/configuration.md#aws-login).
- **Register with no credentials** — allowed for every connection mode. Add
  the credential source later.
- **Self-managed connection** — you create the ArgoCD cluster Secret by hand
  and Sharko only syncs addon labels onto it.

All four are documented in [Adding a Cluster](clusters.md#adding-a-cluster).
If you genuinely need the paste path, run Sharko in-cluster, where the
settings store exists and an admin can turn it on.

## GitOps

Controls how Sharko creates PRs in your addons repo.

| Setting | Description | Default |
|---------|-------------|---------|
| **Auto-merge** | Merge PRs immediately after creation | off |
| **Branch prefix** | Prefix for PR branches | `sharko/` |
| **Commit prefix** | Prefix for commit messages | `sharko:` |
| **Base branch** | Target branch for PRs | `main` |

## Cluster Logins Page

The cluster logins page tells you when Sharko last read the logins from your secrets store ("Cluster logins last read ...") or says "Cluster logins not read yet." if it has not read them since it started. The page refreshes itself while you keep it open. **Check all now** only checks. It does not change anything. When the Secret that holds a connection is gone, the page says "Connection Secret missing". If the sign-in details for a renewal are gone, the renewal says so instead of trying again.

While ArgoCD cannot be read, Sharko keeps the "adopted" marks it already had. It does not drop them.

## Users

Sharko asks the admin to pick a new password at the first login. A user you create, and a user whose password you reset, must also pick a new password when they log in. To change your own password later, use **Account** in the user menu.

## API Keys {#api-keys}

API keys provide long-lived authentication for non-interactive consumers: Backstage plugins, Terraform providers, CI/CD pipelines.

Key format: `sharko_` prefix followed by 32 hex characters.

### Creating an API Key

**Via UI:** Navigate to **Settings → API Keys → Create Key**.

**Via CLI:**

```bash
sharko token create --name ci-pipeline --role viewer
# Output: sharko_a1b2c3d4... (shown once — save it!)
```

!!! warning
    The plaintext key is shown **only once** at creation time. Store it in your secrets manager immediately.

### Roles

| Role | Permissions |
|------|------------|
| `admin` | Full read/write access, manage users and API keys |
| `viewer` | Read-only access to clusters, addons, and health data |

### Managing Keys

```bash
sharko token list           # List all keys
sharko token revoke <name>  # Revoke a key
```

Or use **Settings → API Keys** in the UI.

### Renewing a key

In the UI, go to **Settings → API Keys** and click **Renew** on the key. A box asks how long the key should run, counted from today: **30 days**, **90 days (default)**, **180 days** or **365 days**. The key itself does not change, so everything that uses it keeps working. From the command line, use `sharko token renew <name> --expires-in-days 180`.

## AI

Configure the AI assistant provider.

| Field | Description |
|-------|-------------|
| **Provider** | `gemini`, `claude`, `openai`, `ollama`, or `custom-openai` (shown as **Custom OpenAI-compatible** on screen) |
| **Model** | Model name. The form suggests one for each provider (for example `gpt-4o`, `claude-sonnet-4-20250514`, `gemini-2.5-flash`, `llama3.2`) |
| **API Key** | Provider API key (not required for Ollama) |
| **Base URL** | Custom endpoint for OpenAI-compatible providers |

No provider is set up until you pick one. The AI assistant shows up as a floating panel on every page **only after a provider is saved**. With no provider, the panel does not appear anywhere and nothing on the page says why. Open **Settings → AI** to set one up (the first-run guide has the steps). When it is on, the panel is context-aware: it knows which cluster or addon you are currently viewing.

The assistant can only change things when write actions are switched on for the whole install: the Helm value `gitops.actions.enabled: true` (the environment variable `GITOPS_ACTIONS_ENABLED=true`). There is no switch for this in the AI settings. Helm wins: saving the AI settings never turns it on or off. With it off, the assistant is not offered the write tools, and Sharko refuses one if the model asks anyway. With it on, a write tool (enable or disable an addon, change a catalog version, sync or refresh an ArgoCD app) needs the same role as the same action done by hand. All five need `operator`, and a viewer is refused.

Only an admin sees the **Test**, **Disable** and **Edit** buttons and the "Annotate values on generate" switch. Other users see the settings read-only. **Disable** asks first, because it turns AI off and deletes the saved API key.
