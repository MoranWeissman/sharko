# Installation

!!! warning "Sharko v4 is a technical preview, for evaluation and staging environments. It is not supported in production."
    Start with the
    [latest published v4 release](https://github.com/MoranWeissman/sharko/releases/latest)
    and read the [current limitations](../technical-preview.md) before deploying
    it more widely.

## Prerequisites

- Kubernetes with **ArgoCD** installed and running (tested against **1.31** in CI — see [Operator prerequisites](../operator/installation.md#prerequisites) for the full Kubernetes and ArgoCD compatibility range). If you need to install ArgoCD, see [Install ArgoCD for Sharko](../operator/install-argocd.md). To try Sharko on your own computer, see [Try it on your laptop with kind](try-on-your-laptop.md).
- **Helm 3.x** (`helm version` to verify)

That's it. Connection credentials (Git token, ArgoCD token) are entered through the first-run wizard after install — not at Helm install time.

## Install Sharko

<!-- verify: install-sharko -->
```bash
helm install sharko oci://ghcr.io/moranweissman/sharko/sharko \
  --namespace sharko --create-namespace
```

!!! warning "Install only published `v4.0.1`-or-later artifacts"
    Do not install any Sharko chart version below `v4.0.1` — all earlier
    release lines are retired and unsupported. There is no patch for the `v3`
    line.
    See [SECURITY.md](https://github.com/MoranWeissman/sharko/blob/main/SECURITY.md#why-v300-is-retired).

!!! warning "Installing Sharko with ArgoCD or another GitOps tool"
    Sharko locks the Git token, the ArgoCD token, personal tokens and the AI
    key with one encryption key (`SHARKO_ENCRYPTION_KEY`). If that key changes,
    Sharko cannot read what it saved, and you have to type all of it in again.

    By default the chart makes a random key when it is installed. That is fine
    for a plain `helm install` and `helm upgrade`. It goes wrong in two cases:

    - **ArgoCD or another GitOps tool renders the chart.** They cannot look at
      the cluster, so every sync makes a new key and writes it over the old one.
    - **`helm uninstall`, then `helm install` again.** Sharko keeps the saved
      connections, but the old key was deleted with the chart's Secret, so the
      new install makes a new key and cannot read them.

    **Recommended: bring your own key.** Make a Secret before you install
    (create the namespace first if it does not exist yet), then name it in your
    values. The chart then makes no key and keeps none:

    ```bash
    kubectl create namespace sharko   # only if it does not exist yet
    kubectl create secret generic sharko-encryption-key -n sharko \
      --from-literal=SHARKO_ENCRYPTION_KEY="$(openssl rand -base64 24)"
    ```

    ```yaml
    encryption:
      existingSecret:
        name: sharko-encryption-key
        key: SHARKO_ENCRYPTION_KEY   # the default
    ```

    **Why not just tell ArgoCD to ignore the key?** That does not work
    reliably. When the chart cannot look at the live Secret, it makes a new
    random key on every render and writes it as plain text (`stringData`).
    An ignore rule on the saved value does not stop that. Use
    `encryption.existingSecret`, with ArgoCD or any other GitOps tool.

    **Keep a copy of the key** somewhere safe, outside the cluster. If the key
    is lost, there is no way to get the saved values back. To read the chart's
    key:

    ```bash
    kubectl get secret sharko -n sharko \
      -o jsonpath='{.data.SHARKO_ENCRYPTION_KEY}' | base64 -d
    ```

    If Sharko is already running with the chart's key and you want to move to
    your own, put the **same** key value in your Secret before you set
    `encryption.existingSecret`. See also
    [Sharko's encryption key is missing or changed](../operator/encryption-key-not-configured.md).

Verify the pod is running:

<!-- verify: sharko-pods -->
```bash
kubectl get pods -n sharko
```

## AWS Secrets Manager (optional)

If you plan to use AWS Secrets Manager as the secrets provider for cluster credentials, annotate the service account with your IRSA role at install time:

```bash
helm install sharko oci://ghcr.io/moranweissman/sharko/sharko \
  --namespace sharko --create-namespace \
  --set serviceAccount.annotations."eks\.amazonaws\.com/role-arn"=arn:aws:iam::123456789012:role/sharko-role
```

This lets the Sharko pod assume the IAM role via IRSA and read secrets from AWS SM without static credentials.

If Sharko does not run on EKS (for example on kind or on-premises), there is no IRSA. Give it an access key instead. See [Give Sharko an AWS login](../operator/configuration.md#aws-login-outside-eks).

## Get the Admin Password

Sharko generates a random admin password on first install and stores it in the `sharko-initial-admin-secret` Secret (the same pattern ArgoCD uses):

<!-- verify: admin-password -->
```bash
kubectl get secret sharko-initial-admin-secret -n sharko \
  -o jsonpath='{.data.password}' | base64 -d
```

Save this password. You use it once, to log in for the first time. The first time you log in with this password, Sharko asks you to pick a new one before anything else. When you have, the first password stops working, and Sharko deletes the Secret.

## Access the UI

**Port-forward (quickest for initial setup):**

<!-- verify: sharko-port-forward -->
```bash
kubectl port-forward svc/sharko 8080:80 -n sharko
```

Open [http://localhost:8080](http://localhost:8080).

**Via Ingress:**

!!! warning "Keep `/metrics` off the internet"
    `/metrics` has no login, and an Ingress for path `/` sends it to everyone
    who can reach the host name. The metrics carry the name of every cluster
    and the version of every add-on. That is a list of what to attack. Prometheus
    reads the Service inside the cluster, not the Ingress, so it does not need
    `/metrics` here.

    If you use ingress-nginx and it allows snippet annotations, turn this on and
    nginx answers `404` for `/metrics`:

    ```yaml
    ingress:
      blockMetrics: true
    ```

    This adds the annotation `nginx.ingress.kubernetes.io/server-snippet` with
    `location = /metrics { return 404; }`. It is off by default, because many
    ingress-nginx installs refuse snippet annotations, and then they refuse
    the whole Ingress. If yours does, ask your platform team to block the path
    `/metrics` on the public host in the controller instead, or open Sharko
    only on an internal address. After you change it, check from outside:
    `curl -s -o /dev/null -w '%{http_code}' https://sharko.your-domain.com/metrics`
    should print `404`, not `200`.


```bash
helm install sharko oci://ghcr.io/moranweissman/sharko/sharko \
  --namespace sharko --create-namespace \
  --set ingress.enabled=true \
  --set ingress.className=nginx \
  --set "ingress.hosts[0].host=sharko.your-domain.com" \
  --set "ingress.hosts[0].paths[0].path=/" \
  --set "ingress.hosts[0].paths[0].pathType=Prefix" \
  --set "ingress.tls[0].secretName=sharko-tls" \
  --set "ingress.tls[0].hosts[0]=sharko.your-domain.com"
```

Or use a values file:

```yaml
# sharko-values.yaml
ingress:
  enabled: true
  className: nginx
  hosts:
    - host: sharko.your-domain.com
      paths:
        - path: /
          pathType: Prefix
  tls:
    - secretName: sharko-tls
      hosts:
        - sharko.your-domain.com
```

```bash
helm install sharko oci://ghcr.io/moranweissman/sharko/sharko \
  --namespace sharko --create-namespace \
  -f sharko-values.yaml
```

## What's Next

After accessing the UI, the first-run wizard appears automatically. See [First-Run Wizard](first-run.md) for a step-by-step walkthrough.

## Upgrading Sharko

```bash
helm upgrade sharko oci://ghcr.io/moranweissman/sharko/sharko \
  --namespace sharko \
  -f sharko-values.yaml
```

## Uninstalling

```bash
helm uninstall sharko -n sharko
```

!!! warning "What stays, and what goes"
    `helm uninstall` removes what the chart made, **including the chart's Secret
    that holds the encryption key** (the same name as the release if the release name has `sharko` in it, otherwise `<release>-sharko`). It does
    **not** delete what Sharko made itself: the connections Secret
    (`sharko-connections`), the login users and password hashes (`sharko-auth`),
    the API keys (`sharko-api-tokens`), the AI settings (`sharko-ai-config`) and
    some ConfigMaps. After a reinstall, login users, password hashes and API
    keys keep working, because they are stored as hashes and do not need the
    key. Only three things need the old key: the saved connections (Git and
    ArgoCD tokens), the personal tokens, and the AI settings. A new install
    makes a new key, and then Sharko cannot read those. To reinstall and keep your connections, bring your own key
    with `encryption.existingSecret` (see the warning above), or copy the key
    out before you uninstall. To remove everything, delete those Secrets and
    ConfigMaps by hand, for example
    `kubectl delete secret sharko-connections -n sharko`.

    The ArgoCD side stays as well, and that is why the add-ons keep running:
    the Application `sharko-engine`, the AppProject `sharko-addons`, the
    ApplicationSets, the cluster Secrets Sharko registered, the repository
    connection, and the ArgoCD account `sharko` with its RBAC lines.
    [If You Remove Sharko](../operator/removing-sharko.md#what-helm-uninstall-leaves-in-argocd)
    says how to remove them.
