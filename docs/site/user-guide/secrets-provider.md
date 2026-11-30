# Secrets Provider

Sharko uses secrets providers for two distinct concerns:

1. **How Sharko reaches your clusters** — the cluster-credentials provider (argocd / aws-sm / k8s-secrets)
2. **Where addon secret values come from** — a separate addon-secret backend (aws-sm / k8s-secrets; gcp/azure planned but not yet supported)

The split exists because cluster credentials and addon secret values have different lifecycles and sources. This page explains both.

---

## Cluster Credentials Provider

The **cluster-credentials provider** is where Sharko gets the kubeconfig or token it needs to reach each registered cluster.

You configure it in **Settings → Secrets Provider**. You pick the type. For AWS Secrets Manager you also fill in the region and, if you want, a prefix. The other types do not use a region or a prefix, so those fields are hidden. Supported today:

- **AWS Secrets Manager** (`aws-sm`)
- **Kubernetes Secrets** (`k8s-secrets`)
- **ArgoCD** (`argocd`) — auto mode, reads from the ArgoCD cluster Secrets already in your cluster

**Azure Key Vault and GCP Secret Manager are planned but not yet supported** for cluster credentials.

In **Settings → Secrets Provider**, **Default AWS role (optional)** is the role Sharko signs in to your EKS clusters with when a cluster has no role of its own. When you save the connection through `PUT /api/v1/connections/{name}`, an empty `role_arn` that you send clears the role, a `role_arn` you leave out keeps it, and a value that is not an IAM role ARN is refused with `400`.

If the secret of a cluster is not found and you use a name prefix, keep the secret under the store's name prefix and set the secret path to the part after the prefix. A path outside the prefix does not help until Sharko's AWS role may read it.

Sharko never deletes a cluster's login from AWS Secrets Manager. The remove screen and the remove result name the secret and its region. Until it is deleted in AWS, Test Secrets Store still counts it, and adding clusters from the secrets store offers this cluster again.

When Git cannot be read, or the Secret list or a label write fails, Sharko still renews EKS sign-in tokens from the last cluster list it read from Git. After a restart with Git down, it cannot renew until Git can be read, and the log says so.

Changing the backend shows a warning that counts every cluster whose login is in the backend, whoever manages its connection.

### What the cluster-credentials provider does

Those fetched credentials feed two different jobs:

1. **Test and reach the cluster directly.**  
   When you click **Test connection** or **Diagnose connection**, Sharko connects to the cluster on its own — independent of ArgoCD — to run permission checks and confirm it can create Kubernetes Secrets there.

2. **Write the ArgoCD cluster Secret.**  
   Once a cluster is registered, Sharko hands the connection to ArgoCD by creating the ArgoCD cluster Secret (the same Secret you'd get from `argocd cluster add`). That's how ArgoCD gets access to deploy to the cluster.

These are the two cluster-credentials jobs.

---

## Addon Secret Values Provider

The **addon-secret-values provider** is a separate concern. This is where the secret VALUES that addons need — API keys, tokens, license files, database passwords — are read from and pushed to the target cluster.

Supported today for addon secret values:

- **AWS Secrets Manager** (`aws-sm`)
- **Kubernetes Secrets** (`k8s-secrets`)
- **GCP Secret Manager** and **Azure Key Vault** — planned but not yet supported

### Important: "argocd" is cluster-credentials-ONLY

If you choose **`argocd`** as the cluster-credentials provider, it covers reaching clusters and writing ArgoCD cluster Secrets, but it **does NOT provide addon secret values**.

This is by design and enforced in code. The ArgoCD provider reads from ArgoCD's own cluster Secrets to get cluster credentials, but those Secrets don't contain addon-specific values like Datadog API keys or license files. You need a dedicated secret store for those.

**What you'll see if you try:**  
If you select `argocd` as the Secrets Provider and then try to deploy an addon that references a secret, Sharko will return this error:

> argocd provider is cluster-credentials-only; configure a separate secrets provider (aws-sm or k8s-secrets) for addon secret values.

The message lists more names than Sharko supports. Only `aws-sm` and `k8s-secrets` work for addon secret values today. `gcp-sm`, `azure-kv` and `vault` are not supported yet.

**How to fix it:**  
Configure a second Secrets Provider for addon secrets. The two can coexist — one for cluster credentials (e.g., `argocd`), another for addon secret values (e.g., `aws-sm`).

---

## The Flow (reconciled view)

Here's how the two concerns fit together:

```
Register a cluster
  ↓
Sharko fetches cluster credentials from the cluster-credentials provider
  ↓
Tests the cluster directly (Test connection / Diagnose)
  ↓
Writes the ArgoCD cluster Secret
  ↓
ArgoCD deploys addons to the cluster
  ↓
Addon secret values (if any) are fetched from the addon-secret-values provider
  and deployed to the target cluster
```

The first two jobs are the cluster-credentials provider's. The last job — deploying addon secret values — is the separate addon-secret backend's, which is why "argocd" can't do it.

