#!/usr/bin/env bash
#
# scripts/dev-rebuild.sh — kind + local-build dev rebuild with credential auto-extract
#
# THIS IS NOT scripts/upgrade.sh. The two scripts target different flows:
#   * scripts/upgrade.sh   — released-Helm-chart flow (helm upgrade from OCI registry,
#                            for verifying a published version against your cluster).
#   * scripts/dev-rebuild.sh (this file) — local-build flow (docker build → kind load →
#                            kubectl rollout restart) for the maintainer's inner-loop
#                            personal-smoke runbook (Track B).
#
# Use this script when you want to rebuild the working-tree code into the kind
# cluster's pod and re-extract the bootstrap admin credential + a fresh login
# token. After it runs, $ADMIN_PW and $TOKEN are ready for scripts/smoke.sh.
#
# USAGE
#   source scripts/dev-rebuild.sh    # exports $ADMIN_PW and $TOKEN into your shell
#                                    # (bash or zsh)
#   ./scripts/dev-rebuild.sh         # prints the export commands for you to copy;
#                                    # the password is read from the cache file,
#                                    # never printed
#   ./scripts/dev-rebuild.sh -h      # show this help
#
# ENV VARS (override defaults)
#   KIND_CLUSTER_NAME    (default: sharko-e2e)        — kind cluster name
#   SHARKO_NAMESPACE     (default: sharko)            — k8s namespace running Sharko
#   SHARKO_LOCAL_PORT    (default: 8080)              — host port for the kubectl port-forward
#   IMAGE_TAG            (default: e2e)               — docker image tag to build/load
#   SHARKO_DEV_PW_CACHE  (default: ~/.sharko-dev-pw)  — file holding the admin password that works now
#
# WHAT IT DOES
#   1. Pre-flight: docker daemon up, kind cluster exists, helm release exists
#   2. docker build -t sharko:$IMAGE_TAG .
#   3. kind load docker-image sharko:$IMAGE_TAG --name $KIND_CLUSTER_NAME
#   4. kubectl rollout restart -n $SHARKO_NAMESPACE deployment/sharko
#   5. kubectl rollout status (wait until new pod ready)
#   6. Obtain the admin password. The script tries, in order:
#           (a) the cache file ($SHARKO_DEV_PW_CACHE, default ~/.sharko-dev-pw):
#               the password the dev scripts picked when Sharko asked for a
#               new one at the first login (LO-24)
#           (b) the sharko-initial-admin-secret Secret (the first password;
#               Sharko deletes it once that password is changed)
#           (c) the new pod's logs (first install case; V124-3.8: the first
#               password is printed ONCE, on first install only)
#           (d) the previous pod's logs (kubectl logs --previous)
#         To start fresh: helm uninstall + reinstall.
#   7. Restart the localhost:$SHARKO_LOCAL_PORT port-forward (kill any old one)
#   8. POST /api/v1/auth/login → extract bearer token (also verifies the password).
#      When Sharko asks for a new password (first login, or after
#      `sharko reset-admin`), pick a new random one, change it, and save it in
#      the cache file (lib/sharko-login.sh). ADMIN_PW is that new password.
#   9. Either export ADMIN_PW + TOKEN (sourced) or print the export commands
#
# CLUSTER TARGETING
#   Every cluster-operating kubectl call goes through kctl() (from
#   scripts/lib/sharko-kube.sh), which forces KUBECONFIG to a kubeconfig pointing
#   ONLY at kind-${KIND_CLUSTER_NAME}. So rebuild works no matter which kubectl
#   context you are currently on (e.g. an EKS context), and it NEVER runs
#   `kubectl config use-context` — your current context is left untouched.
#   Override with KIND_CLUSTER_NAME, or point at an explicit kubeconfig with
#   SHARKO_KIND_KUBECONFIG (honored verbatim if already set).
#
# IDEMPOTENT: rerun safely. Existing port-forwards are killed before being restarted.
#
# FLAGS
#   --auto-install   if deployment/sharko is missing, fall back to running
#                    `./scripts/sharko-dev.sh install` instead of erroring out
#   -h | --help      show this help and exit
#

# IMPORTANT — V124-8.2 / BUG-026 fix:
# Do NOT `set -e` at the top level. When a user runs `source dev-rebuild.sh`,
# `set -e` leaks errexit into their interactive shell — any subsequent
# non-zero command (e.g. `grep` finding no match) closes the terminal.
# Error handling is done explicitly per-command via `_exit_or_return $?` (see
# below) so we don't need errexit at all.

# ---- this file's own path, and sourced vs direct invocation ----
# bash keeps the path of a sourced file in BASH_SOURCE; zsh has no
# BASH_SOURCE and gives it as ${(%):-%x}, which bash cannot even parse, so
# it is behind eval (leftover PRE-AUTH-7).
if [ -n "${BASH_SOURCE[0]:-}" ]; then
    _DEV_REBUILD_SELF="${BASH_SOURCE[0]}"
elif [ -n "${ZSH_VERSION:-}" ]; then
    eval '_DEV_REBUILD_SELF="${(%):-%x}"'
else
    _DEV_REBUILD_SELF="$0"
fi
# bash: when sourced, BASH_SOURCE[0] != $0. zsh: ZSH_EVAL_CONTEXT ends in
# ":file" while a sourced file runs.
if [ -n "${ZSH_VERSION:-}" ]; then
    case "${ZSH_EVAL_CONTEXT:-}" in
        *:file*) SOURCED=1 ;;
        *) SOURCED=0 ;;
    esac
elif [[ "${BASH_SOURCE[0]}" != "${0}" ]]; then
    SOURCED=1
else
    SOURCED=0
fi

# Helper: exit-or-return depending on invocation mode. Sourced scripts must
# NOT call `exit` because that would kill the user's interactive shell.
#
# V124-8.2 note: an earlier version called `kill -INT $$` as a fallback when
# `return` failed (i.e., when sourced from outside a function). That fallback
# was removed because it's strictly more dangerous than the failure mode it
# tried to prevent — it can SIGINT the user's interactive shell. Callers are
# expected to chain `_exit_or_return $?` with `return $code 2>/dev/null` so
# the sourced flow propagates the failure naturally.
_exit_or_return() {
    local code="${1:-1}"
    if [ "$SOURCED" = "1" ]; then
        return "$code" 2>/dev/null || true
        # If `return` failed (we're not in a function context), the caller's
        # subsequent `return $code 2>/dev/null || exit $code` chain handles it.
    else
        exit "$code"
    fi
}

# ---- arg handling ----
AUTO_INSTALL=0
for arg in "$@"; do
    case "$arg" in
        -h|--help)
            # The whole header: line 2 up to the first line that is not a
            # comment.
            awk 'NR == 1 { next } !/^#/ { exit } { sub(/^# ?/, ""); print }' "$_DEV_REBUILD_SELF"
            _exit_or_return 0
            return 0 2>/dev/null || true
            ;;
        --auto-install)
            AUTO_INSTALL=1
            ;;
    esac
done

# ---- defaults ----
KIND_CLUSTER_NAME="${KIND_CLUSTER_NAME:-sharko-e2e}"
SHARKO_NAMESPACE="${SHARKO_NAMESPACE:-sharko}"
SHARKO_LOCAL_PORT="${SHARKO_LOCAL_PORT:-8080}"
IMAGE_TAG="${IMAGE_TAG:-e2e}"
SHARKO_REMOTE_PORT="${SHARKO_REMOTE_PORT:-80}"

# ---- shared kind-kubeconfig targeting (kctl/khelm/ensure_kind_kubeconfig) ----
# Source relative to this script's own dir so cwd doesn't matter. This is the
# ONE source of truth that makes every dev-loop script talk to kind via its own
# kubeconfig instead of the user's current kubectl context.
_DEV_REBUILD_SCRIPT_DIR="$(cd "$(dirname "$_DEV_REBUILD_SELF")" && pwd)"
# shellcheck source=scripts/lib/sharko-kube.sh disable=SC1091
. "${_DEV_REBUILD_SCRIPT_DIR}/lib/sharko-kube.sh"
# The admin login, including the new password Sharko asks for at the first
# login (LO-24). Functions only, so it is safe when this script is sourced.
# shellcheck source=scripts/lib/sharko-login.sh disable=SC1091
. "${_DEV_REBUILD_SCRIPT_DIR}/lib/sharko-login.sh"

echo "Sharko dev-rebuild"
echo "  cluster:    ${KIND_CLUSTER_NAME}"
echo "  namespace:  ${SHARKO_NAMESPACE}"
echo "  port:       localhost:${SHARKO_LOCAL_PORT}"
echo "  image tag:  sharko:${IMAGE_TAG}"
echo

# ---- pre-flight checks ----
if ! command -v docker >/dev/null 2>&1; then
    echo "[FAIL] docker not in PATH" >&2
    _exit_or_return 1
    return 1 2>/dev/null || exit 1
fi
if ! docker info >/dev/null 2>&1; then
    echo "[FAIL] docker daemon not running (try: open -a Docker  /  colima start)" >&2
    _exit_or_return 1
    return 1 2>/dev/null || exit 1
fi
if ! command -v kind >/dev/null 2>&1; then
    echo "[FAIL] kind not in PATH (brew install kind)" >&2
    _exit_or_return 1
    return 1 2>/dev/null || exit 1
fi
if ! kind get clusters 2>/dev/null | grep -qx "${KIND_CLUSTER_NAME}"; then
    echo "[FAIL] kind cluster '${KIND_CLUSTER_NAME}' not found." >&2
    echo "       Bring it up first: bash tests/e2e/setup.sh" >&2
    _exit_or_return 1
    return 1 2>/dev/null || exit 1
fi
if ! command -v kubectl >/dev/null 2>&1; then
    echo "[FAIL] kubectl not in PATH" >&2
    _exit_or_return 1
    return 1 2>/dev/null || exit 1
fi

# Resolve the kind cluster's own kubeconfig so every cluster call below targets
# kind-${KIND_CLUSTER_NAME} regardless of the user's current context. Must run
# before the first kctl() call.
if ! ensure_kind_kubeconfig; then
    _exit_or_return 1
    return 1 2>/dev/null || exit 1
fi

if ! kctl get deployment -n "${SHARKO_NAMESPACE}" sharko >/dev/null 2>&1; then
    if [ "$AUTO_INSTALL" = "1" ]; then
        # V124-8.2: auto-install fallback. Forward to sharko-dev.sh install,
        # which knows how to docker build, kind load, helm install, and start
        # the port-forward. This makes `dev-rebuild.sh --auto-install` a
        # one-shot "get me back to a running env" recovery command.
        echo "[INFO] deployment/sharko missing — --auto-install requested" >&2
        script_dir_local="$_DEV_REBUILD_SCRIPT_DIR"
        if [ ! -x "${script_dir_local}/sharko-dev.sh" ]; then
            echo "[FAIL] --auto-install needs ${script_dir_local}/sharko-dev.sh (not found/executable)" >&2
            _exit_or_return 1
            return 1 2>/dev/null || exit 1
        fi
        if ! "${script_dir_local}/sharko-dev.sh" install; then
            echo "[FAIL] auto-install failed; cannot continue with rebuild" >&2
            _exit_or_return 1
            return 1 2>/dev/null || exit 1
        fi
        # After install, the deployment exists and the image was just built.
        # We can either stop here (install already did the heavy lifting) or
        # continue with the normal rebuild flow which would just re-do the
        # docker build + rollout restart. Stop here to save time.
        echo "[OK] auto-install complete; deployment/sharko is now ready."
        echo "     For a code-change rebuild from here, re-run dev-rebuild.sh."
        _exit_or_return 0
        return 0 2>/dev/null || exit 0
    fi
    echo "[FAIL] deployment/sharko not found in namespace '${SHARKO_NAMESPACE}'." >&2
    echo "       Install first: ./scripts/sharko-dev.sh install" >&2
    echo "       Or pass --auto-install to fall back automatically." >&2
    echo "       Manual install:" >&2
    echo "         helm install sharko charts/sharko/ \\" >&2
    echo "           --namespace ${SHARKO_NAMESPACE} --create-namespace \\" >&2
    echo "           --set image.repository=sharko --set image.tag=${IMAGE_TAG} \\" >&2
    echo "           --set image.pullPolicy=Never" >&2
    _exit_or_return 1
    return 1 2>/dev/null || exit 1
fi

# ---- 1. docker build ----
echo "[1/6] docker build -t sharko:${IMAGE_TAG} ."
if ! docker build -t "sharko:${IMAGE_TAG}" . >/tmp/sharko-dev-rebuild-build.log 2>&1; then
    echo "[FAIL] docker build failed. Last 20 lines:" >&2
    tail -20 /tmp/sharko-dev-rebuild-build.log >&2
    _exit_or_return 1
    return 1 2>/dev/null || exit 1
fi
echo "      ok"

# ---- 2. kind load ----
echo "[2/6] kind load docker-image sharko:${IMAGE_TAG} --name ${KIND_CLUSTER_NAME}"
if ! kind load docker-image "sharko:${IMAGE_TAG}" --name "${KIND_CLUSTER_NAME}" >/dev/null 2>&1; then
    echo "[FAIL] kind load failed" >&2
    _exit_or_return 1
    return 1 2>/dev/null || exit 1
fi
echo "      ok"

# ---- 3. rollout restart ----
# V124-8.2: explicit error check (was implicit via `set -e` before).
echo "[3/6] kubectl rollout restart -n ${SHARKO_NAMESPACE} deployment/sharko"
if ! kctl rollout restart -n "${SHARKO_NAMESPACE}" deployment/sharko >/dev/null 2>&1; then
    echo "[FAIL] kubectl rollout restart failed" >&2
    _exit_or_return 1
    return 1 2>/dev/null || exit 1
fi

# ---- 4. wait for rollout ----
echo "[4/6] kubectl rollout status (timeout 120s)"
if ! kctl rollout status -n "${SHARKO_NAMESPACE}" deployment/sharko --timeout=120s >/dev/null 2>&1; then
    echo "[FAIL] rollout did not finish within 120s. Recent pod logs:" >&2
    kctl logs -n "${SHARKO_NAMESPACE}" deployment/sharko --tail=20 >&2 || true
    _exit_or_return 1
    return 1 2>/dev/null || exit 1
fi
echo "      ok"

# ---- 5. find the admin password ----
# Order (LO-24): the cache file first, because it holds the password the dev
# scripts picked when Sharko asked for a new one at the first login. Then the
# sharko-initial-admin-secret Secret, which holds the first password until it
# is changed (Sharko deletes it then). Then the pod logs: Sharko prints the
# first password ONCE, in a start-up block, on first install only (V124-3.8);
# a `kubectl rollout restart` pod does not print it again. The structured
# "bootstrap admin generated" line carries only the user name;
# sharko_password_from_log reads the start-up block.

PW_CACHE="${SHARKO_DEV_PW_CACHE:-${HOME}/.sharko-dev-pw}"

echo "[5/6] finding the admin password"
admin_pw=""
admin_pw_source=""

# (a) The cache file
if [ -r "$PW_CACHE" ]; then
    admin_pw=$(cat "$PW_CACHE" 2>/dev/null || true)
    if [ -n "$admin_pw" ]; then
        admin_pw_source="cache"
        echo "      ok (from cache ${PW_CACHE}, length ${#admin_pw} — will verify with login below)"
    fi
fi

# (b) The first-password Secret
if [ -z "$admin_pw" ]; then
    admin_pw=$(kctl get secret -n "${SHARKO_NAMESPACE}" sharko-initial-admin-secret \
        -o jsonpath='{.data.password}' 2>/dev/null | base64 -d 2>/dev/null || true)
    if [ -n "$admin_pw" ]; then
        admin_pw_source="secret"
        echo "      ok (from sharko-initial-admin-secret, length ${#admin_pw})"
    fi
fi

# (c) Poll the current pod's logs (first-install case)
if [ -z "$admin_pw" ]; then
    for _ in $(seq 1 8); do
        admin_pw=$(kctl logs -n "${SHARKO_NAMESPACE}" deployment/sharko 2>/dev/null \
            | sharko_password_from_log || true)
        if [ -n "$admin_pw" ]; then
            admin_pw_source="logs"
            echo "      ok (from current pod logs, length ${#admin_pw})"
            break
        fi
        sleep 2
    done
fi

# (d) Try the previous pod's logs
if [ -z "$admin_pw" ]; then
    admin_pw=$(kctl logs -n "${SHARKO_NAMESPACE}" deployment/sharko --previous 2>/dev/null \
        | sharko_password_from_log || true)
    if [ -n "$admin_pw" ]; then
        admin_pw_source="previous-logs"
        echo "      ok (from previous pod logs, length ${#admin_pw})"
    fi
fi

# (e) Give up
if [ -z "$admin_pw" ]; then
    echo "[FAIL] could not obtain bootstrap admin password." >&2
    echo "       V124-3.8 logs the credential ONCE on first install only;" >&2
    echo "       subsequent pod restarts do NOT re-emit it." >&2
    echo "       Recovery options:" >&2
    echo "         (1) helm uninstall sharko -n ${SHARKO_NAMESPACE} && bash tests/e2e/setup.sh" >&2
    echo "         (2) Set the password manually: echo '<pw>' > ${PW_CACHE} && chmod 600 ${PW_CACHE}" >&2
    echo "       Recent log tail (current pod):" >&2
    kctl logs -n "${SHARKO_NAMESPACE}" deployment/sharko --tail=15 >&2 || true
    _exit_or_return 1
    return 1 2>/dev/null || exit 1
fi

# ---- 6. restart port-forward + login ----
echo "[6/6] port-forward + login"

# Kill any existing kubectl port-forward bound to our namespace+port. Use a
# pattern that matches both `kubectl port-forward svc/sharko 8080:80` and the
# port-only spelling.
pkill -f "kubectl port-forward.*${SHARKO_NAMESPACE}.*${SHARKO_LOCAL_PORT}:" 2>/dev/null || true
sleep 1

kctl port-forward -n "${SHARKO_NAMESPACE}" svc/sharko \
    "${SHARKO_LOCAL_PORT}:${SHARKO_REMOTE_PORT}" >/tmp/sharko-dev-rebuild-pf.log 2>&1 &
PF_PID=$!
disown 2>/dev/null || true

# Wait until the port is actually accepting connections (max 10s)
ready=0
for _ in $(seq 1 10); do
    if curl -sS -o /dev/null --max-time 1 "http://localhost:${SHARKO_LOCAL_PORT}/api/v1/health" 2>/dev/null; then
        ready=1
        break
    fi
    sleep 1
done
if [ "$ready" = "0" ]; then
    echo "[FAIL] port-forward did not become reachable on localhost:${SHARKO_LOCAL_PORT}" >&2
    echo "       port-forward log:" >&2
    cat /tmp/sharko-dev-rebuild-pf.log >&2 || true
    _exit_or_return 1
    return 1 2>/dev/null || exit 1
fi

# Login. When Sharko asks for a new password (first login, LO-24), the lib
# picks one, changes it and saves it in the cache file.
token=""
if sharko_admin_login "http://localhost:${SHARKO_LOCAL_PORT}" "$admin_pw" "$PW_CACHE"; then
    token="$SHARKO_LOGIN_TOKEN"
elif [ "$SHARKO_LOGIN_STATUS" = "401" ] && [ "$admin_pw_source" = "cache" ]; then
    # A cache file left from an older install: try the first-password
    # Secret once.
    secret_pw=$(kctl get secret -n "${SHARKO_NAMESPACE}" sharko-initial-admin-secret \
        -o jsonpath='{.data.password}' 2>/dev/null | base64 -d 2>/dev/null || true)
    if [ -n "$secret_pw" ] && [ "$secret_pw" != "$admin_pw" ]; then
        echo "      the cached password was refused; trying sharko-initial-admin-secret"
        if sharko_admin_login "http://localhost:${SHARKO_LOCAL_PORT}" "$secret_pw" "$PW_CACHE"; then
            token="$SHARKO_LOGIN_TOKEN"
        fi
    fi
    unset secret_pw
fi

if [ -z "$token" ]; then
    echo "[FAIL] login failed — admin password may be wrong, or /api/v1/auth/login is unreachable" >&2
    _exit_or_return 1
    return 1 2>/dev/null || exit 1
fi
# The password that works now: the new one when Sharko asked for a change.
admin_pw="$SHARKO_LOGIN_PASSWORD"
if [ "$SHARKO_LOGIN_CHANGED" != "1" ]; then
    sharko_save_password "$PW_CACHE" "$admin_pw" || true
fi
echo "      login ok (token prefix: ${token:0:24}...)"

# ---- emit creds ----
echo
if [ "$SOURCED" = "1" ]; then
    export ADMIN_PW="$admin_pw"
    export TOKEN="$token"
    echo "[done] \$ADMIN_PW and \$TOKEN exported into your shell."
    echo "       Next: ./scripts/smoke.sh"
else
    # The password is never printed: the export line reads it from the cache
    # file (leftover PRE-AUTH-6). %q quotes every value so the lines are safe
    # to paste (leftover PRE-BL-1).
    echo "[done] Run these in your shell to export the credentials:"
    echo
    if [ "$(cat "$PW_CACHE" 2>/dev/null)" = "$admin_pw" ]; then
        # shellcheck disable=SC2016 # $(cat ...) is for the shell the line is pasted into
        printf '  export ADMIN_PW="$(cat %q)"\n' "$PW_CACHE"
    else
        echo "  The admin password could not be saved in ${PW_CACHE}, so there is no line for it."
        echo "  Run 'source scripts/dev-rebuild.sh' to get \$ADMIN_PW in your shell."
    fi
    printf '  export TOKEN=%q\n' "$token"
    echo
    echo "Then: ./scripts/smoke.sh"
fi
