# Sharko Helm chart

Sharko manages the addons on your Kubernetes fleet, such as cert-manager, monitoring and logging, and puts an API in front of the whole thing. A request comes from the UI, the CLI or the REST API. Sharko checks it, shows the file changes, and opens a Git pull request. ArgoCD deploys the addons after the pull request is merged.

Sharko is open source. Before you run it on your own clusters, read [what we tested and the current limits](https://docs.sharko.dev/en/latest/technical-preview/).

## Try the demo

You do not need a Kubernetes cluster. The demo uses fake data and runs on your computer:

```bash
docker run --rm -p 127.0.0.1:8080:8080 ghcr.io/moranweissman/sharko:latest --demo
```

Open http://localhost:8080 and log in with `admin` / `admin`. Everything you see is demo data.

## Prerequisites

- Kubernetes (tested on 1.31)
- ArgoCD v3.3 to v3.5, installed in the same cluster. See [Install ArgoCD for Sharko](https://docs.sharko.dev/en/latest/operator/install-argocd/).
- Helm 3
- A Git repo (GitHub, Azure DevOps or Gitea) and a personal access token for it

Git and ArgoCD credentials are entered in the first-run wizard after the install. You do not set them in Helm.

## Install

```bash
helm install sharko oci://ghcr.io/moranweissman/sharko/sharko \
  --namespace sharko --create-namespace
```

Install only published `v4.0.1` or later. Earlier versions are retired and not supported.

Read the first admin password:

```bash
kubectl get secret sharko-initial-admin-secret -n sharko \
  -o jsonpath='{.data.password}' | base64 -d
```

Open the UI with a port-forward:

```bash
kubectl port-forward svc/sharko 8080:80 -n sharko
```

Then open http://localhost:8080 and log in as `admin`. Sharko asks you to choose a new password the first time. The wizard then connects your Git repo and ArgoCD.

If ArgoCD or another GitOps tool renders this chart, or you may uninstall and install again, bring your own encryption key. See [Installation](https://docs.sharko.dev/en/latest/getting-started/installation/).

## Main values

| Value | Default | What it does |
|-------|---------|--------------|
| `image.repository` | `ghcr.io/moranweissman/sharko` | Image to run |
| `image.tag` | `""` (the chart's appVersion) | Image tag |
| `replicaCount` | `1` | Sharko runs as one instance only |
| `service.type` | `ClusterIP` | Kubernetes Service type |
| `service.port` | `80` | Service port |
| `ingress.enabled` | `false` | Create an Ingress |
| `ingress.className` | `""` | Ingress class |
| `encryption.existingSecret.name` | `""` | Use your own Secret for the encryption key. Empty means the chart makes one |
| `bootstrapAdmin.writeInitialSecret` | `true` | Write the first admin password to `sharko-initial-admin-secret` |
| `serviceAccount.annotations` | `{}` | For example an IRSA role for AWS Secrets Manager |
| `catalog.urlsSecret.name` | `""` | Secret with third-party catalog addresses |
| `ai.enabled` | `false` | Turn on the AI assistant |

All values are in [values.yaml](https://github.com/MoranWeissman/sharko/blob/main/charts/sharko/values.yaml).

## Links

- Website: https://sharko.dev
- Documentation: https://docs.sharko.dev
- Source code: https://github.com/MoranWeissman/sharko
