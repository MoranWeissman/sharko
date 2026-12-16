# Quick Start

!!! note "Sharko is open source and ready to try on your own clusters."
    Start with the
    [latest published v4 release](https://github.com/MoranWeissman/sharko/releases/latest).
    Before you run it, read [what we tested and the current limits](../technical-preview.md).

**Sharko is a GitOps agent with an API: your portal or pipeline asks for "a cluster with these addons," and Sharko opens a pull request. Addons change only through that pull request. Sharko writes only the ArgoCD cluster connection and the addon secrets directly.**

Registering a cluster is an API call that tells ArgoCD about a new cluster and its addons. Get Sharko running on your cluster.

## Prerequisites

- Kubernetes with ArgoCD installed (tested against 1.31 in CI — see [Installation prerequisites](installation.md#prerequisites) for the full range). If you need to install ArgoCD, see [Install ArgoCD for Sharko](../operator/install-argocd.md). Want to try everything on your own computer first? See [Try it on your laptop with kind](try-on-your-laptop.md).
- Helm 3.x

## 1. Install Sharko

<!-- verify: quickstart-install-sharko -->
```bash
helm install sharko oci://ghcr.io/moranweissman/sharko/sharko \
  --namespace sharko --create-namespace
```

!!! warning "Install only published `v4.0.1`-or-later artifacts"
    Do not install any Sharko chart version below `v4.0.1` — all earlier
    release lines are retired and unsupported. There is no patch for the `v3`
    line.
    See [SECURITY.md](https://github.com/MoranWeissman/sharko/blob/main/SECURITY.md#why-v300-is-retired).

## 2. Get the Admin Password

<!-- verify: quickstart-admin-password -->
```bash
kubectl get secret sharko-initial-admin-secret -n sharko \
  -o jsonpath='{.data.password}' | base64 -d
```

Sharko stores the generated admin password in a dedicated `sharko-initial-admin-secret` Secret — the same pattern ArgoCD uses with `argocd-initial-admin-secret`.

## 3. Open the UI

```bash
kubectl port-forward svc/sharko 8080:80 -n sharko
```

Open [http://localhost:8080](http://localhost:8080) and log in with `admin` and the password from step 2. Sharko then asks you to pick a new password before anything else. The password from step 2 stops working after that, and Sharko deletes the `sharko-initial-admin-secret` Secret.

## 4. Complete the First-Run Wizard

The wizard appears automatically on first access.

**Step 1 — Welcome:** Overview of what the wizard will configure.

**Step 2 — Git connection:** Enter your addons repo URL and a personal access token with read/write access.

**Step 3 — ArgoCD connection:** Sharko auto-discovers the ArgoCD service in-cluster. Confirm the server URL and enter an ArgoCD account token ([how to make one](first-run.md#make-the-argocd-token-first)). Optionally configure a secrets provider (AWS Secrets Manager or Kubernetes Secrets) for cluster credentials.

**Step 4 — Initialize repository:** Sharko opens a pull request with the starting layout — the empty `cluster-addons/` and `values/` folders, the engine pin `sharko-engine.yaml` (the one file that says which version of Sharko's engine chart runs), and a `README.md` explaining the layout. That's it: no `catalog.yaml` and no `managed-clusters.yaml` yet. Sharko writes each of those the first time it has something to put in them — `catalog.yaml` when you add your first addon, `managed-clusters.yaml` when you register your first cluster. Choose **auto-merge** to merge the PR immediately, or review it yourself in GitHub/Azure DevOps first.

**Step 5 — Catalog:** Your Catalog starts **empty** — nothing runs in your org that nobody chose. This step offers two doors into it: pick addons from the Marketplace (common picks like cert-manager are highlighted, but nothing is pre-selected — you choose), or add your own in-house chart by filling in its location, version, and namespace. Pick as many as you like; Sharko opens **one** pull request for all of them, not one per addon. You can skip this step and add addons later — an empty Catalog is a normal, working state, not an error.

After the wizard completes, the dashboard loads and shows any clusters ArgoCD already knows. On a new ArgoCD the list is empty (see below).

## 5. Register a Cluster

From the dashboard, you will see:

- **Managed clusters** — clusters registered and managed by Sharko
- A line for **discovered clusters** under the page title: "N clusters ArgoCD already knows that Sharko doesn't manage yet."

On a new ArgoCD that list is empty. ArgoCD knows only the cluster it runs in, and that one is not a cluster Sharko can adopt, so the page says "Nothing connected yet". Then register your first cluster instead: [Try it on your laptop, steps 6 and 7](try-on-your-laptop.md#6-give-sharko-the-spokes-kubeconfig) shows the whole path with a second kind cluster, and [Managing Clusters](../user-guide/clusters.md) shows the three ways to hand Sharko a cluster's credentials.

When ArgoCD already knows other clusters, the fastest first cluster is one **adopted** from that discovered list — a cluster ArgoCD already knows how to reach, so there is no credentials step to fill in. (Sharko's own credentials — a kubeconfig, a stored secret, or an EKS token — only matter later, for addons that push their own secrets to the cluster; a plain registration or adoption works without any of them.)

**Via UI:** Click the discovered-clusters line to open **Add Cluster**. Pick your cluster under **Discovered clusters** and click **Adopt <name>**. Preview the changes, tick any warnings after you have read them, and click **Confirm Adoption**.

**Via CLI:** you need the `sharko` command first. See [CLI overview](../cli/overview.md) for how to get it. Then log in to your Sharko server (with the port-forward from the install page, that is `http://localhost:8080`):

```bash
sharko login --server http://localhost:8080
sharko adopt my-cluster
```

Either path opens a pull request that creates `managed-clusters.yaml` (if this is your first cluster) with an entry for `my-cluster`, plus its addon file, `cluster-addons/my-cluster.yaml`. Nothing is adopted until that pull request is merged. Merge it (or turn on **Auto-merge PRs** in **Settings**, **GitOps** before you register, and Sharko merges it for you). Then the cluster moves from "discovered" to **Managed Clusters**.

Registering a brand-new cluster ArgoCD doesn't already know works the same way, with `sharko add-cluster my-cluster --region us-east-1` in place of `adopt`; see [Managing Clusters](../user-guide/clusters.md) for the three ways to hand Sharko its credentials.

## 6. Deploy Your First Addon

Adding an addon to your Catalog and turning it on for a cluster are normally two separate changes — but the Marketplace can do both in one pull request.

**Via UI:** Go to **Addons → Marketplace**, open an addon (e.g. cert-manager), and use the **Also enable on a cluster** dropdown to pick `my-cluster` before clicking **Add to catalog**.

**Via CLI:**

<!-- verify: quickstart-first-addon -->
```bash
sharko add-to-catalog cert-manager \
  --from-marketplace --version v1.20.5 \
  --enable-on my-cluster \
  --set installCRDs=true --yes
```

Two flags are there on purpose. `--yes` confirms that you are also switching the addon on for a real cluster; without it the command stops and tells you to run it again with `--yes`. `--set installCRDs=true` gives cert-manager the one setting it needs before it can be switched on (the chart then installs its own CRDs). `--set` is repeatable, like `helm --set`, and the settings go into the cluster's own values file in the same pull request.

This opens one pull request that adds `cert-manager` to `catalog.yaml` (created now, if this is your first catalog entry) and turns it on for `my-cluster` in `cluster-addons/my-cluster.yaml`. Merge the PR and ArgoCD deploys it — open the cluster's detail page and watch cert-manager go from syncing to healthy in the addon table.

## Next Steps

- [Add more addons to the catalog](../user-guide/addons.md)
- [Configure ingress so the UI and API are reachable](installation.md#access-the-ui)
- [Check your install](check-your-install.md): add a test add-on, watch it run, and remove it again
- [Enable the AI assistant](../operator/configuration.md#ai-provider)
- [Set up API keys for CI/CD](../user-guide/connections.md#api-keys)
