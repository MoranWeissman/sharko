# No Git host? Run Gitea in the hub

Sharko keeps everything in a Git repository. To try it on your laptop without a GitHub or Azure DevOps account, run a small [Gitea](https://about.gitea.com/) server inside the hub cluster. This page sets one up for the kind setup in [Try it on your laptop](../getting-started/try-on-your-laptop.md). It is for trying Sharko only: the Gitea below keeps its data inside the pod, so deleting or restarting the pod loses the repository.

Every command names the hub cluster with `--context kind-hub`, the same as the laptop page.

## 1. Start Gitea

Save this as `gitea.yaml`:

```yaml
apiVersion: v1
kind: Namespace
metadata:
  name: gitea
---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: gitea
  namespace: gitea
spec:
  replicas: 1
  selector:
    matchLabels:
      app: gitea
  template:
    metadata:
      labels:
        app: gitea
    spec:
      containers:
        - name: gitea
          image: gitea/gitea:1.23.5-rootless
          env:
            - name: GITEA__security__INSTALL_LOCK
              value: "true"
            # The address you open on your laptop (through the port-forward
            # below). Gitea puts it in every pull request link it hands out,
            # so the links Sharko shows you open in your browser.
            - name: GITEA__server__ROOT_URL
              value: "http://localhost:3000/"
            - name: GITEA__database__DB_TYPE
              value: sqlite3
          ports:
            - containerPort: 3000
          readinessProbe:
            httpGet:
              path: /api/healthz
              port: 3000
---
apiVersion: v1
kind: Service
metadata:
  name: gitea
  namespace: gitea
spec:
  selector:
    app: gitea
  ports:
    - port: 3000
      targetPort: 3000
```

`ROOT_URL` is the address you open on your laptop. Gitea puts it into every pull request link it hands out, so the pull request links Sharko shows you open in your browser. Sharko itself talks to Gitea at its address inside the cluster, which `ROOT_URL` does not change.

```bash
kubectl apply -f gitea.yaml --context kind-hub
kubectl rollout status deployment/gitea -n gitea --context kind-hub --timeout=180s
```

In a second terminal, keep a port-forward open, so `http://localhost:3000` reaches Gitea:

```bash
kubectl port-forward svc/gitea 3000:3000 -n gitea --context kind-hub
```

## 2. Make a Gitea user, a token and a repository

Make a password and keep it in a private file. You need it to log in to Gitea and merge pull requests:

```bash
(umask 077; openssl rand -hex 16 > gitea-password.txt)

kubectl exec -n gitea deploy/gitea --context kind-hub -- \
  gitea admin user create --admin --username sharko \
  --password "$(cat gitea-password.txt)" \
  --email sharko@example.invalid --must-change-password=false
```

The `-rootless` image runs Gitea as its own user, so `gitea admin` works through `kubectl exec`. (The other image runs as root, and the `gitea` command refuses to run as root.)

Make an access token for Sharko. It needs to read and write the repository and open pull requests. The token goes into a private file and is not printed:

```bash
(umask 077; curl -sf -u "sharko:$(cat gitea-password.txt)" \
  -H "Content-Type: application/json" \
  -d '{"name":"sharko","scopes":["write:repository","write:issue"]}' \
  http://localhost:3000/api/v1/users/sharko/tokens \
  | sed -n 's/.*"sha1":"\([^"]*\)".*/\1/p' > gitea-token.txt)
test -s gitea-token.txt && echo "token saved"
```

Make the repository, with a first commit on `main`:

```bash
curl -sf -o /dev/null -u "sharko:$(cat gitea-password.txt)" \
  -H "Content-Type: application/json" \
  -d '{"name":"addons","auto_init":true,"default_branch":"main","private":false}' \
  http://localhost:3000/api/v1/user/repos && echo "repository made"
```

## 3. Use it in the wizard

In step 2 of the [first-run wizard](../getting-started/first-run.md):

| Field | Value |
|-------|-------|
| Git provider | **Gitea** |
| Repository URL | `http://gitea.gitea.svc.cluster.local:3000/sharko/addons.git` (the address inside the cluster: Sharko runs in the hub) |
| Token | the text in `gitea-token.txt` |

Click **Test Connection**; it should say **Connected**. Then go on with the wizard.

To look at or merge a pull request by hand, open [http://localhost:3000](http://localhost:3000) (with the port-forward running) and log in as `sharko` with the password in `gitea-password.txt`. ArgoCD checks the repository about every 3 minutes, so a pull request you merge by hand can take that long to show up; press **Refresh** on the app in ArgoCD to hurry it. See [Reference — Gitea Provider](gitea-provider.md) for what else works a little differently on Gitea.

## Clean up

Deleting the kind clusters (the last step of the laptop page) removes Gitea too. Delete the two files as well:

```bash
rm gitea-password.txt gitea-token.txt
```
