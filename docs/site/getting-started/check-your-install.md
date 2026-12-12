# Check your install

This page checks that your Sharko works from start to end. It takes about 10 minutes.

The check adds one small test add-on to a cluster, waits until it runs, and then removes it. The add-on is called `sharko-verify`. It is one small pod from the public `podinfo` chart. It has no custom resources and nothing that spans the whole cluster.

## What you need

- Sharko installed, with a Git connection and ArgoCD connected. If not, start with [Quick Start](quickstart.md) and [First Run](first-run.md).
- A cluster that is already registered in Sharko, and shows `Successful` in `sharko list-clusters`.
- A Sharko login with the admin or operator role.
- The `sharko` command on your computer.
- Optional: `kubectl` with access to that cluster, if you also want to see the pod yourself.

## What it leaves behind

The check opens pull requests in your Git repository: one to add the test add-on and turn it on, one to turn it off, and one to remove it. If your Sharko merges pull requests by itself, that is 3 pull requests. If your Sharko asks for a review of every change, you merge each pull request yourself in your Git host. The check waits for you.

Nothing else stays. The namespace `sharko-verify` may stay on the cluster. An empty namespace is harmless, and you can delete it by hand.

## Run the steps by hand

Run these in order. Replace `my-cluster` with your cluster name and the example address with your Sharko address.

**1. Log in and look around.** The first command prints the CLI and the server version. The login asks for your password. Use a login that can change add-ons.

<!-- verify: check-version -->
```bash
sharko version
```

<!-- verify: check-login -->
```bash
sharko login --server https://sharko.your-domain.com --username admin
```

You should see `Logged in as admin.`

**2. Check that your cluster is connected.**

<!-- verify: check-list-clusters -->
```bash
sharko list-clusters
```

Your cluster must show `Successful` in the STATUS column. Write down its ADDONS number. You will compare it at the end.

**3. Check that the test add-on is not there yet.**

<!-- verify: check-list-addons -->
```bash
sharko list-addons
```

The list must not have an add-on called `sharko-verify`. If it has one, an earlier check did not finish. Remove it with `sharko remove-addon sharko-verify --confirm`, and run this page again.

**4. Add the test add-on and turn it on.**

<!-- verify: check-add -->
```bash
sharko add-to-catalog sharko-verify \
  --chart podinfo --repo https://stefanprodan.github.io/podinfo \
  --version 6.9.0 --namespace sharko-verify \
  --enable-on my-cluster --yes
```

You should see `sharko-verify added to catalog.yaml and switched on for my-cluster.` If your Sharko asks for a review, merge the pull request it names.

**5. Wait until it runs.** Open the cluster page in the Sharko UI and watch `sharko-verify` change from syncing to healthy. This takes a few minutes. Run `sharko list-clusters` again. The ADDONS number for your cluster is now one higher.

If you have `kubectl` access, you can also look at the pod:

<!-- verify: check-pods -->
```bash
kubectl --context <cluster-context> get pods -n sharko-verify
```

You should see one pod, with `1/1` in READY and `Running` in STATUS.

**6. Turn it off.**

<!-- verify: check-disable -->
```bash
sharko disable-addon my-cluster sharko-verify --yes
```

You should see `Disabling sharko-verify on my-cluster... done`. Merge the pull request if Sharko asks you to.

**7. Remove it from the catalog.**

<!-- verify: check-remove -->
```bash
sharko remove-addon sharko-verify --confirm
```

You should see `Removing addon sharko-verify... done`. Merge the pull request if Sharko asks you to.

**8. Check that nothing is left.** Run `sharko list-addons` and `sharko list-clusters` again. `sharko-verify` is gone from the list, and the ADDONS number for your cluster is back to what it was in step 2. With `kubectl`, the pod in `sharko-verify` is gone too.

## Run the same steps with one command

If you have a copy of the Sharko source code, one command runs all of the steps above. It reads the commands out of this page, so the page and the check cannot drift apart. The command needs Go installed on your computer, and the copy of the source code must be at the same version as your Sharko (check out the tag of your version, for example `git checkout v4.1.0`). A copy at another version can have different steps on this page.

```bash
export SHARKO_URL=https://sharko.your-domain.com
export VERIFY_CLUSTER=my-cluster
export SHARKO_VERIFY_USER=admin
export SHARKO_VERIFY_PASSWORD='your password'
make verify-install
```

| Setting | Needed | What it is |
|---------|--------|------------|
| `SHARKO_URL` | yes | The address of your Sharko. There is no default. The check never uses a login saved on your computer. |
| `VERIFY_CLUSTER` | yes | A cluster already registered in your Sharko. |
| `SHARKO_VERIFY_USER` and `SHARKO_VERIFY_PASSWORD` | yes | A login with the admin or operator role. The password is given to the login on its input, never on the command line. |
| `SHARKO_CLI` | no | The `sharko` command to use. Default: `sharko` from your path. |
| `VERIFY_KUBECONTEXT` | no | A kubectl context. If set, the check also looks at the pod with one read-only `kubectl get pods`. It never uses your default context. |
| `VERIFY_TIMEOUT` | no | How long the whole check may take. Default `10m`. |
| `VERIFY_REVIEW_WAIT` | no | How long it waits for you to merge each pull request, when your Sharko asks for a review. Default `10m`. |
| `VERIFY_CLEAN_OLD` | no | Set to `1` to remove an old `sharko-verify` entry first. |

The check keeps its own login in a temporary folder under `_dist/verify/`. It does not read or change your own Sharko login.

It ends with one line. When all is well:

```text
Your Sharko install works: it added a test add-on to my-cluster, saw it run, and removed it.
```

When a step fails, it prints the step, what it expected, what it saw, and the page to read. It always tries to clean up, also when a step fails. If it cannot, it prints the two commands to run by hand:

```bash
sharko disable-addon my-cluster sharko-verify --yes
sharko remove-addon sharko-verify --confirm
```

## When a step fails

| Step | What it means | Read |
|------|---------------|------|
| Login | The address, the user or the password is wrong. | [CLI commands](../cli/commands.md) |
| Cluster is not `Successful` | Sharko cannot reach the cluster. Fix this first. | [Clusters](../user-guide/clusters.md) |
| The add is refused | The chart address or version is wrong, or the Git connection fails. | [Add-ons](../user-guide/addons.md) |
| It never becomes healthy | ArgoCD cannot get the chart or start the pod. Look at the application in ArgoCD. | [Add-ons](../user-guide/addons.md) |
| Something is left | A pull request is still open. Merge it, then run the two commands above. | [Add-ons](../user-guide/addons.md) |
