#!/usr/bin/env bash
#
# scripts/sharko-dev.sh — Sharko maintainer dev-loop tool (V124-8.1)
#
# Single entry point with subcommand dispatch (like git/kubectl). Codifies
# every flow the maintainer has been pasting by hand: kind+ArgoCD bring-up,
# helm install, rebuild, reset, password extraction (smart fallback chain),
# login + token export, password rotation + verification, smoke runs, status
# checks, full teardown.
#
# FIRST LOGIN (LO-24)
#   Sharko makes the first admin, and the admin after `sharko reset-admin`,
#   pick a new password before anything else. `login` (and every subcommand
#   that logs in: install, rotate, smoke, ready) does what the e2e harness
#   does: when Sharko asks, it picks a new random password, changes it, and
#   saves it in the cache file (~/.sharko-dev-pw, or SHARKO_DEV_PW_CACHE).
#   `creds` reads that file FIRST. Sharko deletes sharko-initial-admin-secret
#   after the change, because the password in it no longer works.
#
# USAGE
#   ./scripts/sharko-dev.sh <subcommand> [flags]
#   ./scripts/sharko-dev.sh help              # full subcommand list
#   ./scripts/sharko-dev.sh <subcommand> --help
#
# CLUSTER TARGETING
#   Every cluster-operating kubectl call runs against the kind cluster
#   kind-${KIND_CLUSTER_NAME} via its OWN kubeconfig (fetched once per run with
#   `kind get kubeconfig`). This means rebuild / install / status / creds /
#   logs all work no matter which kubectl context you are currently on (e.g. an
#   EKS context) — and the script NEVER runs `kubectl config use-context`, so
#   your current kubectl context is left exactly as you had it.
#   Override the target cluster with KIND_CLUSTER_NAME, or point at an explicit
#   kubeconfig with SHARKO_KIND_KUBECONFIG (honored verbatim if already set).
#
# SOURCING MODEL
#   Do NOT `source` this script. Use eval-via-pipe instead:
#       eval "$(./scripts/sharko-dev.sh login --export)"
#   This avoids any set -e / set -u leak into the user's interactive shell.
#   The --export flag prints ONLY export lines so eval-via-pipe is clean.
#
# ENV VARS (override defaults)
#   KIND_CLUSTER_NAME      default: sharko-e2e
#   SHARKO_NAMESPACE       default: sharko
#   SHARKO_LOCAL_PORT      default: 8080
#   IMAGE_TAG              default: e2e
#   SHARKO_DEV_PW_CACHE    default: ~/.sharko-dev-pw  (mode 0600; holds the
#                          admin password that works now, read first)
#   SHARKO_KIND_KUBECONFIG (advanced) path to a kubeconfig for the target kind
#                          cluster. Leave unset and the script derives it from
#                          `kind get kubeconfig --name ${KIND_CLUSTER_NAME}`.
#                          If you set it, the script honors it verbatim and does
#                          NOT regenerate or delete it.
#

# Deliberately NO `set -e` at top level. We use explicit error handling per
# subcommand. set -e at the top would (a) make `source`-ing this script leak
# errexit into the user's shell — V124-5 / BUG-026 footgun — and (b) make
# subcommand error handling brittle when curl/kubectl have non-fatal failures
# the dispatcher needs to inspect.

# ---- defaults (overridable via env) ----
KIND_CLUSTER_NAME="${KIND_CLUSTER_NAME:-sharko-e2e}"
SHARKO_NAMESPACE="${SHARKO_NAMESPACE:-sharko}"
SHARKO_LOCAL_PORT="${SHARKO_LOCAL_PORT:-8080}"
SHARKO_REMOTE_PORT="${SHARKO_REMOTE_PORT:-80}"
ARGOCD_LOCAL_PORT="${ARGOCD_LOCAL_PORT:-18080}"
IMAGE_TAG="${IMAGE_TAG:-e2e}"
SHARKO_DEV_PW_CACHE="${SHARKO_DEV_PW_CACHE:-${HOME}/.sharko-dev-pw}"
HOST="http://localhost:${SHARKO_LOCAL_PORT}"

# Repo root — derived from script location so cwd doesn't matter.
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "${SCRIPT_DIR}/.." && pwd)"

# ---- kind-cluster kubeconfig (context-independent targeting) ----
# Every cluster-operating kubectl call goes through kctl(), which forces
# KUBECONFIG to a kubeconfig that points ONLY at kind-${KIND_CLUSTER_NAME}.
# This makes rebuild/install/status/creds/logs work regardless of the user's
# current kubectl context (e.g. an EKS context) WITHOUT ever running
# `kubectl config use-context` — the user's context is never mutated.
#
# The kubeconfig plumbing (ensure_kind_kubeconfig / kctl / khelm /
# kind_cluster_exists + the temp-file cleanup trap) lives in the shared lib so
# every dev-loop script (sharko-dev.sh, dev-rebuild.sh, smoke.sh) targets kind
# the SAME way — one source of truth. Source it relative to this script's dir so
# cwd doesn't matter. SHARKO_KIND_KUBECONFIG is honored verbatim if already set.
# shellcheck source=scripts/lib/sharko-kube.sh disable=SC1091
. "${SCRIPT_DIR}/lib/sharko-kube.sh"
# The admin login, including the new password Sharko asks for at the first
# login (LO-24), lives in a second shared lib that dev-rebuild.sh, smoke.sh,
# smoke/third-party-catalog.sh and eks-live-test.sh source too.
# shellcheck source=scripts/lib/sharko-login.sh disable=SC1091
. "${SCRIPT_DIR}/lib/sharko-login.sh"

# ---- color (TTY-detected) ----
if [ -t 1 ]; then
    RED=$'\033[31m'
    GREEN=$'\033[32m'
    YELLOW=$'\033[33m'
    BLUE=$'\033[34m'
    BOLD=$'\033[1m'
    RESET=$'\033[0m'
else
    RED=""
    GREEN=""
    YELLOW=""
    BLUE=""
    BOLD=""
    RESET=""
fi

OK_MARK="${GREEN}[OK]${RESET}"
INFO_MARK="${BLUE}[INFO]${RESET}"
WARN_MARK="${YELLOW}[WARN]${RESET}"
FAIL_MARK="${RED}[FAIL]${RESET}"

# ---- log helpers ----
log_ok()   { printf '%s %s\n' "$OK_MARK"   "$*" >&2; }
log_info() { printf '%s %s\n' "$INFO_MARK" "$*" >&2; }
log_warn() { printf '%s %s\n' "$WARN_MARK" "$*" >&2; }
log_fail() { printf '%s %s\n' "$FAIL_MARK" "$*" >&2; }

# ---- pre-flight tool check ----
preflight_tools() {
    local missing=()
    local t
    # argocd CLI is required by the argocd-token subcommand (V124-9); included
    # in the global preflight so a missing CLI fails fast with a friendly hint
    # before any kubectl side-effects.
    for t in kubectl kind docker helm python3 curl argocd; do
        command -v "$t" >/dev/null 2>&1 || missing+=("$t")
    done
    if [ ${#missing[@]} -gt 0 ]; then
        log_fail "missing required tools: ${missing[*]}"
        echo "       install hints (macOS):" >&2
        for t in "${missing[@]}"; do
            case "$t" in
                kubectl) echo "         brew install kubernetes-cli" >&2 ;;
                kind)    echo "         brew install kind" >&2 ;;
                docker)  echo "         install Docker Desktop or colima" >&2 ;;
                helm)    echo "         brew install helm" >&2 ;;
                python3) echo "         brew install python3" >&2 ;;
                curl)    echo "         (curl is built-in on macOS / brew install curl)" >&2 ;;
                argocd)  echo "         brew install argocd" >&2 ;;
            esac
        done
        return 1
    fi
    return 0
}

# ---- shared helpers ----
#
# kind_cluster_exists / ensure_kind_kubeconfig / kctl / khelm are provided by
# scripts/lib/sharko-kube.sh (sourced above). They are NOT redefined here so
# there is ONE source of truth across every dev-loop script.

# helm_release_exists: 0 if the sharko helm release is installed in the
# configured namespace, 1 otherwise. Resolves the kind kubeconfig first so the
# check targets the kind cluster regardless of the caller's current context.
helm_release_exists() {
    ensure_kind_kubeconfig || return 1
    khelm list -n "${SHARKO_NAMESPACE}" -q 2>/dev/null | grep -qx "sharko"
}

# port_forward_alive: 0 if something is listening on $SHARKO_LOCAL_PORT.
port_forward_alive() {
    (echo > "/dev/tcp/127.0.0.1/${SHARKO_LOCAL_PORT}") 2>/dev/null
}

# kill_port_forward: best-effort kill of any kubectl port-forward bound to
# our namespace+port. Always returns 0 (no-op if nothing to kill).
kill_port_forward() {
    pkill -f "kubectl port-forward.*${SHARKO_NAMESPACE}.*${SHARKO_LOCAL_PORT}:" 2>/dev/null || true
    sleep 1
}

# start_port_forward: starts a backgrounded kubectl port-forward and waits up
# to 30s for /api/v1/health to return 200. Returns 0 on success, 1 on failure.
start_port_forward() {
    ensure_kind_kubeconfig || return 1
    kill_port_forward
    kctl port-forward -n "${SHARKO_NAMESPACE}" svc/sharko \
        "${SHARKO_LOCAL_PORT}:${SHARKO_REMOTE_PORT}" >/tmp/sharko-dev-pf.log 2>&1 &
    disown 2>/dev/null || true

    local i
    for i in $(seq 1 30); do
        if curl -sS -o /dev/null --max-time 1 "${HOST}/api/v1/health" 2>/dev/null; then
            return 0
        fi
        sleep 1
    done
    log_fail "port-forward did not become reachable on localhost:${SHARKO_LOCAL_PORT}"
    cat /tmp/sharko-dev-pf.log >&2 2>/dev/null || true
    return 1
}

# argocd_pf_alive: 0 if argocd-server port-forward is alive (TCP listener AND
# /healthz responsive). Optional first arg overrides the port (default
# $ARGOCD_LOCAL_PORT). V124-12.2 — shared by argocd-token, port-forward, ready.
argocd_pf_alive() {
    local port="${1:-${ARGOCD_LOCAL_PORT}}"
    nc -z localhost "$port" >/dev/null 2>&1 || return 1
    curl -sS -o /dev/null --connect-timeout 2 -k \
        "https://localhost:${port}/healthz" >/dev/null 2>&1 || return 1
    return 0
}

# kill_argocd_port_forward: best-effort kill of any kubectl port-forward bound
# to argocd-server. V124-12.2 — shared helper.
kill_argocd_port_forward() {
    pkill -f "kubectl port-forward.*argocd-server" >/dev/null 2>&1 || true
    sleep 1
}

# start_argocd_port_forward: kill stale + restart kubectl port-forward to
# argocd-server. Optional first arg overrides the port. Waits up to 15s for
# both TCP listener AND /healthz. Returns 0 on success, 1 on failure.
# V124-12.2 — shared by argocd-token, port-forward, ready.
start_argocd_port_forward() {
    local port="${1:-${ARGOCD_LOCAL_PORT}}"
    ensure_kind_kubeconfig || return 1
    kill_argocd_port_forward
    kctl port-forward -n argocd svc/argocd-server "${port}:443" \
        > /tmp/argocd-pf.log 2>&1 &
    disown 2>/dev/null || true

    local i
    for i in $(seq 1 15); do
        if argocd_pf_alive "$port"; then
            return 0
        fi
        sleep 1
    done
    log_fail "port-forward to argocd-server did not come up on localhost:${port}"
    cat /tmp/argocd-pf.log >&2 2>/dev/null || true
    return 1
}

# Reading the first password from the pod log is sharko_password_from_log in
# lib/sharko-login.sh: Sharko prints it once in a start-up block
# ("password: ..."); the "bootstrap admin generated" log line carries only the
# user name.

# write_pw_cache: persist the password to the cache file with mode 0600.
write_pw_cache() {
    local pw="$1"
    if [ -n "$pw" ]; then
        sharko_save_password "${SHARKO_DEV_PW_CACHE}" "$pw" || true
    fi
}

# confirm_or_abort: prompt for y/N unless --yes is in $@. Returns 0 to
# proceed, 1 to abort.
#
# Usage:  confirm_or_abort <yes_flag> "<prompt>"
#   yes_flag — "1" if --yes was passed (skip prompt), "0" otherwise
confirm_or_abort() {
    local yes_flag="$1"
    local prompt="$2"
    if [ "$yes_flag" = "1" ]; then
        return 0
    fi
    printf '%s [y/N] ' "$prompt"
    local reply=""
    read -r reply
    case "$reply" in
        y|Y|yes|YES) return 0 ;;
        *) echo "aborted."; return 1 ;;
    esac
}

# =====================================================================
# preflight: V126-5.1 (#191) — resource-health check before bring-up.
#
# Runs at the top of `ready` / `up` / `install`. Catches the 2026-05-13
# class of failure where ready failed silently after 5 min of ArgoCD
# apply because of 4 leaked kind clusters + 1 crashlooping control-plane
# starving Docker (15.6 GB used).
#
# Checks (in order):
#   1. Stale kind clusters (other than ${KIND_CLUSTER_NAME}) — interactive
#      cleanup prompt unless --force-clean.
#   2. Docker memory headroom — non-blocking warn if (clusters × 2GB) + 2GB
#      > total Docker memory.
#   3. Orphan k8s_* containers outside any active control-plane — non-blocking
#      warn.
#   4. Existing ${KIND_CLUSTER_NAME} in degraded state (CrashLoopBackOff or
#      ContainerCreating >2 min in kube-system) — interactive prompt to
#      delete+recreate unless --force-clean.
#
# Flag (passed by caller as the SHARKO_FORCE_CLEAN env var, set to "1" when
# --force-clean is on the invocation):
#   SHARKO_FORCE_CLEAN=1   skips all prompts; auto-applies recommended fixes
#                          (delete stale + delete degraded ${KIND_CLUSTER_NAME}).
#
# Side effects:
#   - May `kind delete cluster --name <stale>` per user confirmation.
#   - May `kind delete cluster --name ${KIND_CLUSTER_NAME}` if degraded.
#
# Always returns 0 unless the user declines a blocking prompt (then 1).
# Always prints a one-line summary at the end.
preflight() {
    local force_clean="${SHARKO_FORCE_CLEAN:-0}"
    local warnings=0
    local stale_clusters=()
    local stale_cluster

    log_info "preflight: scanning environment"

    # ---- 1. Stale kind clusters ----
    if command -v kind >/dev/null 2>&1; then
        local c
        while IFS= read -r c; do
            [ -z "$c" ] && continue
            [ "$c" = "${KIND_CLUSTER_NAME}" ] && continue
            stale_clusters+=("$c")
        done < <(kind get clusters 2>/dev/null)
    fi

    if [ "${#stale_clusters[@]}" -gt 0 ]; then
        log_warn "found ${#stale_clusters[@]} stale kind cluster(s) (not '${KIND_CLUSTER_NAME}'):"
        for stale_cluster in "${stale_clusters[@]}"; do
            local age="?"
            local cp_name="${stale_cluster}-control-plane"
            age=$(docker ps --filter "name=^${cp_name}$" --format '{{.RunningFor}}' 2>/dev/null | head -1)
            [ -z "$age" ] && age="not running"
            local cl_status="unknown"
            if docker ps --format '{{.Names}}' 2>/dev/null | grep -qx "$cp_name"; then
                # Cheap CrashLoopBackOff probe in kube-system; skip if kubectl
                # can't reach this context (control-plane may be wedged).
                if KUBECONFIG="$(kind get kubeconfig --name "$stale_cluster" 2>/dev/null > /tmp/sharko-dev-preflight-kc-$$.yaml && echo /tmp/sharko-dev-preflight-kc-$$.yaml)" \
                    kubectl --request-timeout=3s get pods -n kube-system \
                    -o jsonpath='{.items[*].status.containerStatuses[*].state.waiting.reason}' \
                    2>/dev/null | grep -q "CrashLoopBackOff"; then
                    cl_status="${RED}CrashLoopBackOff in kube-system${RESET}"
                else
                    cl_status="reachable"
                fi
                rm -f "/tmp/sharko-dev-preflight-kc-$$.yaml"
            fi
            printf '         - %s (age=%s, status=%s)\n' "$stale_cluster" "$age" "$cl_status" >&2
        done
        warnings=$((warnings + 1))
        if [ "$force_clean" = "1" ]; then
            log_info "preflight: --force-clean set; deleting ${#stale_clusters[@]} stale cluster(s)"
            for stale_cluster in "${stale_clusters[@]}"; do
                kind delete cluster --name "$stale_cluster" >/dev/null 2>&1 || \
                    log_warn "kind delete cluster --name $stale_cluster failed"
            done
        else
            printf '         Delete %d stale cluster(s)? [y/N] ' "${#stale_clusters[@]}" >&2
            local reply=""
            read -r reply
            case "$reply" in
                y|Y|yes|YES)
                    for stale_cluster in "${stale_clusters[@]}"; do
                        log_info "kind delete cluster --name $stale_cluster"
                        kind delete cluster --name "$stale_cluster" >/dev/null 2>&1 || \
                            log_warn "kind delete cluster --name $stale_cluster failed"
                    done
                    ;;
                *)
                    log_info "leaving stale clusters in place (re-run with --force-clean to auto-delete)"
                    ;;
            esac
        fi
    fi

    # ---- 2. Docker memory headroom ----
    if docker info >/dev/null 2>&1; then
        # docker info reports MemTotal in bytes via --format
        local mem_bytes
        mem_bytes=$(docker info --format '{{.MemTotal}}' 2>/dev/null || echo 0)
        if [ -n "$mem_bytes" ] && [ "$mem_bytes" -gt 0 ] 2>/dev/null; then
            # GB integer arithmetic; round down.
            local mem_gb=$(( mem_bytes / 1024 / 1024 / 1024 ))
            # Count currently running kind clusters (incl. the target if up).
            local running_clusters=0
            if command -v kind >/dev/null 2>&1; then
                running_clusters=$(kind get clusters 2>/dev/null | grep -cv '^$')
                [ -n "$running_clusters" ] || running_clusters=0
            fi
            # Each kind control-plane node roughly needs 2 GB headroom; plus
            # 2 GB baseline for Docker itself + system overhead. Heuristic.
            local need_gb=$(( running_clusters * 2 + 2 ))
            if [ "$need_gb" -gt "$mem_gb" ]; then
                log_warn "Docker has ${mem_gb} GB; running ${running_clusters} cluster(s) needs ~${need_gb} GB; ArgoCD apply likely to timeout."
                printf '         Free resources before continuing (close apps, prune containers, or raise Docker memory).\n' >&2
                warnings=$((warnings + 1))
            fi
        fi
    fi

    # ---- 3. Orphan k8s_* containers ----
    if docker ps >/dev/null 2>&1; then
        local orphan_count
        # k8s_* are sandboxed pod containers. With kind they live INSIDE the
        # control-plane container, not at the host docker level, so any k8s_*
        # at host level is almost certainly leaked from a deleted cluster.
        orphan_count=$(docker ps --filter "name=^k8s_" --format '{{.Names}}' 2>/dev/null | grep -c . || true)
        if [ -z "$orphan_count" ] || ! [ "$orphan_count" -ge 0 ] 2>/dev/null; then
            orphan_count=0
        fi
        if [ "$orphan_count" -gt 0 ]; then
            log_warn "found ${orphan_count} orphan k8s_* container(s) (stale pod containers from a deleted cluster)."
            printf '         Run: docker container prune -f   to clean.\n' >&2
            warnings=$((warnings + 1))
        fi
    fi

    # ---- 4. Existing ${KIND_CLUSTER_NAME} in degraded state ----
    if kind_cluster_exists; then
        local degraded=0
        local degraded_reason=""
        local probe_kc="/tmp/sharko-dev-preflight-target-kc-$$.yaml"
        if kind get kubeconfig --name "${KIND_CLUSTER_NAME}" > "$probe_kc" 2>/dev/null; then
            # CrashLoopBackOff anywhere in kube-system?
            if KUBECONFIG="$probe_kc" kubectl --request-timeout=3s get pods -n kube-system \
                -o jsonpath='{.items[*].status.containerStatuses[*].state.waiting.reason}' \
                2>/dev/null | grep -q "CrashLoopBackOff"; then
                degraded=1
                degraded_reason="CrashLoopBackOff in kube-system"
            fi
            # ContainerCreating stuck >2 min? Heuristic: any pod in
            # kube-system with phase=Pending AND start time older than 120s.
            if [ "$degraded" = "0" ]; then
                local now_ts pending_old
                now_ts=$(date +%s)
                # Grab "name startTime" pairs for Pending pods.
                while IFS=$'\t' read -r _pod _start; do
                    [ -z "$_start" ] && continue
                    # date -j -f for BSD (macOS); fall back to GNU.
                    local start_ts=""
                    start_ts=$(date -j -u -f '%Y-%m-%dT%H:%M:%SZ' "$_start" +%s 2>/dev/null \
                        || date -u -d "$_start" +%s 2>/dev/null \
                        || echo "")
                    [ -z "$start_ts" ] && continue
                    pending_old=$(( now_ts - start_ts ))
                    if [ "$pending_old" -gt 120 ]; then
                        degraded=1
                        degraded_reason="kube-system pod stuck Pending/ContainerCreating >2 min"
                        break
                    fi
                done < <(KUBECONFIG="$probe_kc" kubectl --request-timeout=3s get pods -n kube-system \
                            --field-selector=status.phase=Pending \
                            -o jsonpath='{range .items[*]}{.metadata.name}{"\t"}{.status.startTime}{"\n"}{end}' \
                            2>/dev/null || true)
            fi
        else
            # Couldn't get kubeconfig — control-plane is wedged.
            degraded=1
            degraded_reason="unable to fetch kubeconfig (control-plane wedged)"
        fi
        rm -f "$probe_kc"

        if [ "$degraded" = "1" ]; then
            log_warn "existing '${KIND_CLUSTER_NAME}' is unhealthy: ${degraded_reason}"
            warnings=$((warnings + 1))
            if [ "$force_clean" = "1" ]; then
                log_info "preflight: --force-clean set; deleting '${KIND_CLUSTER_NAME}'"
                kind delete cluster --name "${KIND_CLUSTER_NAME}" >/dev/null 2>&1 || \
                    log_warn "kind delete cluster --name ${KIND_CLUSTER_NAME} failed"
            else
                printf '         Delete and recreate ${KIND_CLUSTER_NAME}? [y/N] ' >&2
                local reply2=""
                read -r reply2
                case "$reply2" in
                    y|Y|yes|YES)
                        log_info "kind delete cluster --name ${KIND_CLUSTER_NAME}"
                        if ! kind delete cluster --name "${KIND_CLUSTER_NAME}" >/dev/null 2>&1; then
                            log_fail "kind delete cluster --name ${KIND_CLUSTER_NAME} failed"
                            return 1
                        fi
                        ;;
                    *)
                        log_warn "leaving degraded cluster in place; bring-up may fail"
                        ;;
                esac
            fi
        fi
    fi

    # ---- summary ----
    if [ "$warnings" = "0" ]; then
        log_ok "preflight: OK"
    else
        log_warn "preflight: ${warnings} warning(s)"
    fi
    return 0
}

# preflight_once: run preflight exactly once per invocation, even when one
# subcommand (e.g. do_ready) cascades into another (e.g. do_install). Caller
# may set SHARKO_FORCE_CLEAN=1 to skip prompts. Idempotent.
preflight_once() {
    if [ "${SHARKO_PREFLIGHT_RAN:-0}" = "1" ]; then
        return 0
    fi
    SHARKO_PREFLIGHT_RAN=1
    export SHARKO_PREFLIGHT_RAN
    preflight
}

# =====================================================================
# up_cluster_only / up_argocd_only / argocd_ready
# Factored phases of `up`. V124-12.1 uses these in `do_ready` so each
# bring-up step is a single source of truth.
# =====================================================================

# argocd_ready: 0 if argocd-server deployment exists and has >=1 available replica.
argocd_ready() {
    ensure_kind_kubeconfig || return 1
    local n
    n=$(kctl get deployment -n argocd argocd-server \
        -o jsonpath='{.status.availableReplicas}' 2>/dev/null || true)
    [ -n "$n" ] && [ "$n" -ge 1 ] 2>/dev/null
}

# up_cluster_only: create kind cluster if missing. Idempotent.
up_cluster_only() {
    if kind_cluster_exists; then
        log_ok "kind cluster '${KIND_CLUSTER_NAME}' already exists"
        return 0
    fi
    log_info "creating kind cluster '${KIND_CLUSTER_NAME}'"
    if ! kind create cluster --name "${KIND_CLUSTER_NAME}" --wait 60s; then
        log_fail "kind create cluster failed"
        return 1
    fi
    log_ok "kind cluster created"
    return 0
}

# up_argocd_only: install ArgoCD into the argocd namespace if not yet ready.
# Idempotent. V124-12.1 uses this directly from do_ready.
up_argocd_only() {
    if argocd_ready; then
        log_ok "ArgoCD already installed"
        return 0
    fi
    log_info "installing ArgoCD (server-side apply for large CRDs)"
    kctl create namespace argocd >/dev/null 2>&1 || true
    if ! kctl apply --server-side --force-conflicts -n argocd \
         -f https://raw.githubusercontent.com/argoproj/argo-cd/stable/manifests/install.yaml; then
        log_fail "ArgoCD manifest apply failed"
        return 1
    fi
    log_info "waiting for argocd-server (timeout 180s)"
    if ! kctl wait --for=condition=available --timeout=180s deployment/argocd-server -n argocd; then
        log_fail "argocd-server did not become available within 180s"
        return 1
    fi
    log_ok "ArgoCD ready"
    return 0
}

# =====================================================================
# Subcommand: do_up
# End-to-end "from nothing to running": kind + ArgoCD + Sharko + creds.
# =====================================================================
do_up() {
    local arg
    for arg in "$@"; do
        case "$arg" in
            -h|--help)
                cat <<EOF
sharko-dev.sh up — (low-level) create kind cluster + install ArgoCD + Sharko

Creates kind cluster (if missing), installs ArgoCD (if missing), then
forwards to 'install' to build + load + helm install Sharko.

Idempotent: re-running on a partially-up environment skips work that's
already done. Runs the V126-5.1 preflight resource check first
(set SHARKO_FORCE_CLEAN=1 to skip prompts).

Note: most maintainers should use 'ready' instead — it brings up missing
pieces AND prints a unified credential summary (Sharko + ArgoCD admin
passwords + tokens + URLs + port-forwards).

Usage: ./scripts/sharko-dev.sh up [--help]
EOF
                return 0
                ;;
            --force-clean)
                SHARKO_FORCE_CLEAN=1
                export SHARKO_FORCE_CLEAN
                ;;
        esac
    done

    preflight_once || return $?

    log_info "bringing up dev environment (cluster=${KIND_CLUSTER_NAME}, namespace=${SHARKO_NAMESPACE})"

    up_cluster_only || return $?
    up_argocd_only || return $?
    do_install || return $?

    echo
    log_ok "dev environment is up — verify with: ./scripts/sharko-dev.sh status"
    return 0
}

# =====================================================================
# Subcommand: do_install
# Build, kind-load, helm install on an existing kind cluster.
# =====================================================================
do_install() {
    local arg
    for arg in "$@"; do
        case "$arg" in
            -h|--help)
                cat <<EOF
sharko-dev.sh install — install Sharko on an existing kind cluster

Steps: V126-5.1 preflight resource check, docker daemon check, docker
build, kind load, helm install, rollout wait, port-forward start,
bootstrap password extraction.

Idempotent: if the helm release already exists, exits with a hint to
use 'rebuild' instead.

Set SHARKO_FORCE_CLEAN=1 to skip interactive preflight prompts.

Usage: ./scripts/sharko-dev.sh install [--help]
EOF
                return 0
                ;;
            --force-clean)
                SHARKO_FORCE_CLEAN=1
                export SHARKO_FORCE_CLEAN
                ;;
        esac
    done

    preflight_once || return $?

    # 0. cluster present? (ensure_kind_kubeconfig also verifies this, but keep
    #    the explicit check so the message order matches the original flow.)
    if ! kind_cluster_exists; then
        log_fail "kind cluster '${KIND_CLUSTER_NAME}' not found"
        echo "       Run: ./scripts/sharko-dev.sh up" >&2
        return 1
    fi
    ensure_kind_kubeconfig || return 1

    # 1. docker daemon up?
    if ! docker info >/dev/null 2>&1; then
        log_fail "docker daemon not running (try: open -a Docker / colima start)"
        return 1
    fi

    # 2. already installed?
    if helm_release_exists; then
        log_warn "helm release 'sharko' already exists in namespace '${SHARKO_NAMESPACE}'"
        echo "       To rebuild after a code change: ./scripts/sharko-dev.sh rebuild" >&2
        echo "       To start over: ./scripts/sharko-dev.sh reset && ./scripts/sharko-dev.sh install" >&2
        return 1
    fi

    # 3. docker build
    log_info "docker build -t sharko:${IMAGE_TAG} . (cwd=${REPO_ROOT})"
    if ! (cd "${REPO_ROOT}" && docker build -t "sharko:${IMAGE_TAG}" .) >/tmp/sharko-dev-build.log 2>&1; then
        log_fail "docker build failed (last 20 lines):"
        tail -20 /tmp/sharko-dev-build.log >&2
        return 1
    fi
    log_ok "image built"

    # 4. kind load
    log_info "kind load docker-image sharko:${IMAGE_TAG} --name ${KIND_CLUSTER_NAME}"
    if ! kind load docker-image "sharko:${IMAGE_TAG}" --name "${KIND_CLUSTER_NAME}" >/dev/null 2>&1; then
        log_fail "kind load failed"
        return 1
    fi
    log_ok "image loaded into kind"

    # 5. helm install
    #
    # clusterRegSource.{type,argocdNamespace}=argocd set SHARKO_CLUSTER_REG_TYPE
    # + SHARKO_CLUSTER_REG_ARGOCD_NAMESPACE (charts/sharko/templates/deployment.yaml:88-91).
    # These are a PRECONDITION for the cluster Secret reconciler that turns a
    # registered cluster into a reachable ArgoCD cluster Secret — but they are
    # NOT sufficient on their own. The reconciler in cmd/sharko/serve.go:754 is
    # gated on `credProvider != nil`, and credProvider is resolved from the
    # SAVED ArgoCD connection (or in-cluster auto-default once a connection
    # exists), NOT from these helm flags. So a fresh `ready` env still needs the
    # maintainer to save the ArgoCD connection in the Sharko wizard before the
    # reconciler comes up. (And kubeconfig-pasted creds don't live in any
    # backend, so even a running reconciler can't build their Secret — that's
    # the load-bearing product fix in Story 8.2.) Setting the flags here keeps
    # the dev env honest and ready for that wiring; the `ready` Next steps note
    # spells out the wizard requirement.
    # A fresh install makes a fresh first password, so a password cached from
    # an older install would only be refused (LO-24: the cache is read first).
    rm -f "${SHARKO_DEV_PW_CACHE}" "${SHARKO_DEV_PW_CACHE}.new"
    log_info "helm install sharko in namespace '${SHARKO_NAMESPACE}'"
    if ! khelm install sharko "${REPO_ROOT}/charts/sharko/" \
         --namespace "${SHARKO_NAMESPACE}" --create-namespace \
         --set image.repository=sharko \
         --set image.tag="${IMAGE_TAG}" \
         --set image.pullPolicy=Never \
         --set clusterRegSource.type=argocd \
         --set clusterRegSource.argocdNamespace=argocd >/tmp/sharko-dev-helm.log 2>&1; then
        log_fail "helm install failed (last 20 lines):"
        tail -20 /tmp/sharko-dev-helm.log >&2
        return 1
    fi
    log_ok "helm install complete"

    # 6. rollout wait
    log_info "kubectl rollout status (timeout 120s)"
    if ! kctl rollout status -n "${SHARKO_NAMESPACE}" deployment/sharko --timeout=120s >/dev/null 2>&1; then
        log_fail "deployment/sharko did not become ready within 120s"
        kctl logs -n "${SHARKO_NAMESPACE}" deployment/sharko --tail=20 >&2 || true
        return 1
    fi
    log_ok "deployment ready"

    # 7. start port-forward
    log_info "starting port-forward localhost:${SHARKO_LOCAL_PORT} -> svc/sharko:${SHARKO_REMOTE_PORT}"
    if ! start_port_forward; then
        return 1
    fi
    log_ok "port-forward up; /api/v1/health: 200"

    # 8. first login (best-effort). Sharko asks for a new password at the
    #    first login (LO-24); login picks one and saves it in the cache file.
    log_info "first login as admin (picks the new password Sharko asks for)"
    if do_login --quiet >/dev/null; then
        log_ok "admin password saved in ${SHARKO_DEV_PW_CACHE} (show it: ./scripts/sharko-dev.sh creds)"
    else
        log_warn "could not log in as admin yet — try: ./scripts/sharko-dev.sh login"
    fi

    echo
    log_ok "Sharko installed (image: sharko:${IMAGE_TAG})"
    echo "       Port-forward: ${HOST}"
    echo "       Capture creds: eval \"\$(./scripts/sharko-dev.sh login --export)\""
    return 0
}

# =====================================================================
# Subcommand: do_rebuild
# Forwards to scripts/dev-rebuild.sh; refreshes creds cache after.
# =====================================================================
do_rebuild() {
    local auto_install=0
    local forwarded_args=()
    local arg
    for arg in "$@"; do
        case "$arg" in
            -h|--help)
                cat <<EOF
sharko-dev.sh rebuild — rebuild Sharko after a code change

Forwards to scripts/dev-rebuild.sh (V124-5.1) which does docker build,
kind load, kubectl rollout restart, then port-forward + login.
Refreshes ~/.sharko-dev-pw on success.

Flags:
  --auto-install   if no helm release exists, fall back to 'install'
                   instead of erroring out
  --help           this help

Other flags are passed through to dev-rebuild.sh.

Usage: ./scripts/sharko-dev.sh rebuild [--auto-install]
EOF
                return 0
                ;;
            --auto-install)
                auto_install=1
                ;;
            *)
                forwarded_args+=("$arg")
                ;;
        esac
    done

    # If no helm release, either install or punt to user.
    if ! helm_release_exists; then
        if [ "$auto_install" = "1" ]; then
            log_info "no helm release found — auto-falling back to install"
            do_install || return $?
            return 0
        fi
        log_fail "no helm release 'sharko' found in namespace '${SHARKO_NAMESPACE}'"
        echo "       Run: ./scripts/sharko-dev.sh install" >&2
        echo "       Or:  ./scripts/sharko-dev.sh rebuild --auto-install" >&2
        return 1
    fi

    if [ ! -x "${SCRIPT_DIR}/dev-rebuild.sh" ]; then
        log_fail "dev-rebuild.sh not found or not executable: ${SCRIPT_DIR}/dev-rebuild.sh"
        return 1
    fi

    # Forward. dev-rebuild.sh handles its own pre-flight + error reporting.
    "${SCRIPT_DIR}/dev-rebuild.sh" "${forwarded_args[@]}"
    local rc=$?
    if [ $rc -ne 0 ]; then
        return $rc
    fi

    # Refresh creds cache after a successful rebuild — dev-rebuild.sh logs in
    # and writes ~/.sharko-dev-pw on its own (including a new password when
    # Sharko asks for one), but call do_creds quietly to verify the password
    # is still retrievable through one of the documented paths.
    do_creds --quiet >/dev/null 2>&1 || log_warn "creds refresh after rebuild failed — try: ./scripts/sharko-dev.sh creds"
    return 0
}

# =====================================================================
# Subcommand: do_reset
# Cleanup helm release + secrets but PRESERVE kind cluster + ArgoCD.
# =====================================================================
do_reset() {
    local yes=0
    local arg
    for arg in "$@"; do
        case "$arg" in
            -h|--help)
                cat <<EOF
sharko-dev.sh reset — uninstall Sharko but keep kind + ArgoCD

Removes: helm release 'sharko', secrets (sharko, sharko-connections,
sharko-initial-admin-secret), the password cache, and any stale
port-forward.

Preserves: the kind cluster and the ArgoCD installation.

Flags:
  --yes    skip confirmation prompt
  --help   this help

Usage: ./scripts/sharko-dev.sh reset [--yes]
EOF
                return 0
                ;;
            --yes|-y)
                yes=1
                ;;
        esac
    done

    confirm_or_abort "$yes" \
        "This will uninstall Sharko (helm release + secrets + cache) but keep the kind cluster. Continue?" \
        || return 1

    ensure_kind_kubeconfig || return 1

    log_info "helm uninstall sharko -n ${SHARKO_NAMESPACE}"
    khelm uninstall sharko -n "${SHARKO_NAMESPACE}" >/dev/null 2>&1 || true

    log_info "kubectl delete secrets (sharko, sharko-connections, sharko-initial-admin-secret)"
    kctl delete secret -n "${SHARKO_NAMESPACE}" \
        sharko sharko-connections sharko-initial-admin-secret \
        --ignore-not-found=true >/dev/null 2>&1 || true

    log_info "removing password cache ${SHARKO_DEV_PW_CACHE}"
    rm -f "${SHARKO_DEV_PW_CACHE}"

    log_info "killing any port-forward on localhost:${SHARKO_LOCAL_PORT}"
    kill_port_forward

    echo
    log_ok "reset complete"
    echo "       To bring Sharko back up: ./scripts/sharko-dev.sh install"
    return 0
}

# =====================================================================
# Subcommand: do_creds
# Smart fallback chain: cache -> V124-6.3 secret -> current pod logs ->
# previous pod logs -> error with recovery hints. The cache comes first
# (LO-24): it holds the password the scripts picked when Sharko asked for a
# new one, and Sharko deletes the Secret once the first password is changed.
# =====================================================================
do_creds() {
    local mode="default"   # default | export | quiet
    local arg
    for arg in "$@"; do
        case "$arg" in
            -h|--help)
                cat <<EOF
sharko-dev.sh creds — extract the current admin password

Smart fallback chain:
  1. ~/.sharko-dev-pw cache file (the password that works now: login saves
     the new password here when Sharko asks for one at the first login)
  2. kubectl get secret sharko-initial-admin-secret (the first password;
     Sharko deletes this Secret once that password is changed)
  3. Current pod logs (the start-up block that shows the first password)
  4. Previous pod logs (kubectl logs --previous)
  5. Error with recovery hints

On success the cache file is refreshed (mode 0600).

The first password from the Secret or the logs only lets you pick a new
one. Run 'login' to do that: it picks a new password and saves it in the
cache file, so 'creds' shows the new one afterwards.

Output modes:
  default       human-readable success line + hint
  --export      ONLY 'export ADMIN_PW=...' (for: eval "\$(... --export)")
  -q|--quiet    ONLY the plaintext password (for piping)
  --help        this help

Usage: ./scripts/sharko-dev.sh creds [--export | --quiet]
EOF
                return 0
                ;;
            --export) mode="export" ;;
            -q|--quiet) mode="quiet" ;;
        esac
    done

    local pw=""
    local source=""

    # Path 1: cache file. It needs no cluster access, so it is read before
    # the kubeconfig is fetched; a cluster that is gone does not stop creds
    # when the password is still on disk.
    if [ -r "${SHARKO_DEV_PW_CACHE}" ]; then
        pw=$(cat "${SHARKO_DEV_PW_CACHE}" 2>/dev/null || true)
        if [ -n "$pw" ]; then
            source="cache"
        fi
    fi

    # Target the kind cluster's own kubeconfig for the secret/log lookups.
    if [ -z "$pw" ]; then
        ensure_kind_kubeconfig 2>/dev/null || true
    fi

    # Path 2: V124-6.3 secret (the first password, until it is changed)
    if [ -z "$pw" ]; then
        pw=$(kctl get secret -n "${SHARKO_NAMESPACE}" sharko-initial-admin-secret \
            -o jsonpath='{.data.password}' 2>/dev/null | base64 -d 2>/dev/null || true)
        if [ -n "$pw" ]; then
            source="secret"
        fi
    fi

    # Path 3: current pod logs (the start-up block)
    if [ -z "$pw" ]; then
        pw=$(kctl logs -n "${SHARKO_NAMESPACE}" deployment/sharko 2>/dev/null \
            | sharko_password_from_log || true)
        if [ -n "$pw" ]; then
            source="logs"
        fi
    fi

    # Path 4: previous pod logs
    if [ -z "$pw" ]; then
        pw=$(kctl logs -n "${SHARKO_NAMESPACE}" deployment/sharko --previous 2>/dev/null \
            | sharko_password_from_log || true)
        if [ -n "$pw" ]; then
            source="previous-logs"
        fi
    fi

    # Path 5: failure with recovery hints
    if [ -z "$pw" ]; then
        log_fail "could not retrieve admin password through any of:"
        echo "         1. cache file ${SHARKO_DEV_PW_CACHE}" >&2
        echo "         2. kubectl get secret sharko-initial-admin-secret (V124-6.3)" >&2
        echo "         3. current pod logs (the start-up block with the first password)" >&2
        echo "         4. previous pod logs (kubectl logs --previous)" >&2
        echo "       Recovery options:" >&2
        echo "         ./scripts/sharko-dev.sh rotate              # generate a new password" >&2
        echo "         ./scripts/sharko-dev.sh reset --yes && ./scripts/sharko-dev.sh install   # full reset" >&2
        return 1
    fi

    # Refresh cache unless that's where we got it from.
    if [ "$source" != "cache" ]; then
        write_pw_cache "$pw"
    fi

    case "$mode" in
        export)
            printf 'export ADMIN_PW=%q\n' "$pw"
            ;;
        quiet)
            printf '%s\n' "$pw"
            ;;
        *)
            log_ok "admin password retrieved (path: ${source})"
            printf '       Password: %s\n' "$pw"
            echo "       Capture into your shell:  eval \"\$(./scripts/sharko-dev.sh creds --export)\""
            ;;
    esac
    return 0
}

# =====================================================================
# Subcommand: do_login
# POSTs /api/v1/auth/login, extracts the bearer token. When Sharko asks for
# a new password (first login, or after reset-admin), picks one, changes it
# and saves it in the cache file (LO-24, lib/sharko-login.sh).
# =====================================================================
do_login() {
    local mode="default"
    local arg
    for arg in "$@"; do
        case "$arg" in
            -h|--help)
                cat <<EOF
sharko-dev.sh login — login as admin and extract bearer token

Uses \$ADMIN_PW if set; otherwise calls 'creds' to fetch it. POSTs to
/api/v1/auth/login on localhost:${SHARKO_LOCAL_PORT}, parses the
response, and emits ADMIN_PW + TOKEN.

At the first login (and after 'rotate') Sharko asks for a new password
before it does anything else. login then picks a new random password,
changes it, and saves it in ${SHARKO_DEV_PW_CACHE}; the ADMIN_PW it
emits is that new password. If the password it tried is refused, it tries
once more with the password in the cache file and in
sharko-initial-admin-secret.

Output modes:
  default       human-readable success + hint
  --export      ONLY 'export ADMIN_PW=...; export TOKEN=...' (for eval-via-pipe)
  -q|--quiet    ONLY the token (for piping)
  --help        this help

Usage: ./scripts/sharko-dev.sh login [--export | --quiet]
EOF
                return 0
                ;;
            --export) mode="export" ;;
            -q|--quiet) mode="quiet" ;;
        esac
    done

    # Get the password.
    local pw="${ADMIN_PW:-}"
    if [ -z "$pw" ]; then
        pw=$(do_creds --quiet 2>/dev/null || true)
    fi
    if [ -z "$pw" ]; then
        log_fail "no admin password available"
        echo "       Try: ./scripts/sharko-dev.sh creds   to diagnose" >&2
        return 1
    fi

    # Port-forward up?
    if ! port_forward_alive; then
        log_fail "port-forward to localhost:${SHARKO_LOCAL_PORT} is not alive"
        echo "       Run: ./scripts/sharko-dev.sh install   (or rebuild) to bring it back" >&2
        return 1
    fi

    # POST /api/v1/auth/login, and change the password when Sharko asks.
    local token=""
    if sharko_admin_login "$HOST" "$pw" "$SHARKO_DEV_PW_CACHE"; then
        token="$SHARKO_LOGIN_TOKEN"
    elif [ "$SHARKO_LOGIN_STATUS" = "401" ]; then
        # The password was refused. A stale \$ADMIN_PW, or a cache file left
        # from an older install, is the usual cause: try once with each of
        # the other places that can hold the password.
        local other tried="$pw"
        local cached secret_pw
        cached=$(cat "${SHARKO_DEV_PW_CACHE}" 2>/dev/null || true)
        ensure_kind_kubeconfig 2>/dev/null || true
        secret_pw=$(kctl get secret -n "${SHARKO_NAMESPACE}" sharko-initial-admin-secret \
            -o jsonpath='{.data.password}' 2>/dev/null | base64 -d 2>/dev/null || true)
        for other in "$cached" "$secret_pw"; do
            if [ -z "$other" ] || [ "$other" = "$tried" ]; then
                continue
            fi
            tried="$other"
            log_info "that password was refused; trying the one in ${SHARKO_DEV_PW_CACHE} or sharko-initial-admin-secret"
            if sharko_admin_login "$HOST" "$other" "$SHARKO_DEV_PW_CACHE"; then
                token="$SHARKO_LOGIN_TOKEN"
                break
            fi
            [ "$SHARKO_LOGIN_STATUS" = "401" ] || break
        done
    fi

    if [ -z "$token" ]; then
        log_fail "login failed"
        echo "       Possible causes:" >&2
        echo "         - admin password is wrong (try: ./scripts/sharko-dev.sh rotate)" >&2
        echo "         - rate-limit lockout (wait 60s and retry)" >&2
        echo "         - port-forward returning HTML (try: ./scripts/sharko-dev.sh status)" >&2
        echo "       Raw response (first 200 chars):" >&2
        printf '         %s\n' "${SHARKO_LOGIN_RESPONSE}" >&2
        return 1
    fi

    # The password that works now: the new one when Sharko asked for a
    # change, otherwise the one that was just used. Keep it in the cache so
    # 'creds' (which reads the cache first) gives the same one.
    pw="$SHARKO_LOGIN_PASSWORD"
    if [ "$SHARKO_LOGIN_CHANGED" != "1" ]; then
        write_pw_cache "$pw"
    fi

    case "$mode" in
        export)
            printf 'export ADMIN_PW=%q\n' "$pw"
            printf 'export TOKEN=%q\n' "$token"
            ;;
        quiet)
            printf '%s\n' "$token"
            ;;
        *)
            log_ok "logged in as admin"
            printf '       Token: %s...\n' "${token:0:20}"
            echo "       Capture into your shell:  eval \"\$(./scripts/sharko-dev.sh login --export)\""
            ;;
    esac
    return 0
}

# =====================================================================
# Subcommand: do_rotate
# Rotates admin password via 'sharko reset-admin' and verifies V124-7's
# secret-rotation behavior (the new password should land in the secret).
# =====================================================================
do_rotate() {
    local mode="default"
    local arg
    for arg in "$@"; do
        case "$arg" in
            -h|--help)
                cat <<EOF
sharko-dev.sh rotate — rotate the admin password

Runs 'sharko reset-admin' inside the deployment pod, parses the new
password from stdout, refreshes the cache, asserts the
sharko-initial-admin-secret has been updated to match (V124-7
behavior — secret rotates, not just deletes), then re-logs in.

After reset-admin Sharko asks for a new password at the next login, so
the re-login picks a new random password and saves it in the cache file
(LO-24). The cache file holds that one: the one that works now, not the
one reset-admin printed. The default output does not print it; 'creds'
shows it, and --export prints it for eval.

If the secret/password mismatch is detected after rotation, the
command exits non-zero (V124-7 regression alarm).

Output modes:
  default       human-readable success + hint
  --export      ONLY 'export ADMIN_PW=...; export TOKEN=...'
  -q|--quiet    ONLY the new token
  --help        this help

Usage: ./scripts/sharko-dev.sh rotate [--export | --quiet]
EOF
                return 0
                ;;
            --export) mode="export" ;;
            -q|--quiet) mode="quiet" ;;
        esac
    done

    ensure_kind_kubeconfig || return 1

    if ! kctl get deployment -n "${SHARKO_NAMESPACE}" sharko >/dev/null 2>&1; then
        log_fail "deployment/sharko not found in namespace '${SHARKO_NAMESPACE}'"
        return 1
    fi

    log_info "running 'sharko reset-admin' in deployment/sharko"
    local raw
    raw=$(kctl exec -n "${SHARKO_NAMESPACE}" deployment/sharko -- \
        sharko reset-admin --namespace "${SHARKO_NAMESPACE}" --secret sharko 2>&1)
    local rc=$?
    if [ $rc -ne 0 ]; then
        log_fail "sharko reset-admin returned non-zero ($rc)"
        printf '%s\n' "$raw" >&2
        return 1
    fi

    # Parse the new password. V124-7 prints lines like:
    #   "New password: <plaintext>"  or  "password: <plaintext>"
    # Try the most explicit pattern first, then a couple of fallbacks.
    local new_pw=""
    new_pw=$(printf '%s\n' "$raw" | grep -oE 'New password: [A-Za-z0-9_\-]+' | head -1 | awk '{print $3}')
    if [ -z "$new_pw" ]; then
        new_pw=$(printf '%s\n' "$raw" | grep -oE '[Pp]assword: [A-Za-z0-9_\-]+' | head -1 | awk '{print $2}')
    fi
    if [ -z "$new_pw" ]; then
        # JSON form (slog handler)
        new_pw=$(printf '%s\n' "$raw" | sed -nE 's/.*"password":"([^"]+)".*/\1/p' | head -1)
    fi
    if [ -z "$new_pw" ]; then
        log_fail "could not parse new password from reset-admin output"
        echo "       Raw output (first 30 lines):" >&2
        printf '%s\n' "$raw" | head -30 >&2
        return 1
    fi
    log_ok "new password generated (length ${#new_pw})"

    # Refresh cache.
    write_pw_cache "$new_pw"

    # V124-7 verification: the secret should now contain the new password.
    # Give k8s a brief moment for the secret update to propagate.
    sleep 1
    local secret_pw
    secret_pw=$(kctl get secret -n "${SHARKO_NAMESPACE}" sharko-initial-admin-secret \
        -o jsonpath='{.data.password}' 2>/dev/null | base64 -d 2>/dev/null || true)

    if [ -z "$secret_pw" ]; then
        log_fail "V124-7 regression: sharko-initial-admin-secret has no .data.password after rotation"
        return 1
    fi
    if [ "$secret_pw" != "$new_pw" ]; then
        log_fail "V124-7 regression: secret password does not match rotated password"
        echo "       secret has length ${#secret_pw}, rotated password has length ${#new_pw}" >&2
        return 1
    fi
    log_ok "V124-7 verified: sharko-initial-admin-secret matches new password"

    # Re-login with the new password.
    log_info "re-logging in with new password"
    ADMIN_PW="$new_pw"
    export ADMIN_PW
    local token=""
    token=$(do_login --quiet || true)
    if [ -z "$token" ]; then
        log_fail "login with new password failed"
        return 1
    fi
    log_ok "re-login succeeded (token prefix: ${token:0:20}...)"
    # The re-login ran in a subshell. When Sharko asked for a new password
    # (it does after reset-admin) the new one is in the cache file now.
    new_pw=$(cat "${SHARKO_DEV_PW_CACHE}" 2>/dev/null || printf '%s' "$new_pw")

    case "$mode" in
        export)
            printf 'export ADMIN_PW=%q\n' "$new_pw"
            printf 'export TOKEN=%q\n' "$token"
            ;;
        quiet)
            printf '%s\n' "$token"
            ;;
        *)
            log_ok "rotation complete"
            # The password is not printed here (leftover PRE-AUTH-6).
            if [ "$(cat "${SHARKO_DEV_PW_CACHE}" 2>/dev/null)" = "$new_pw" ]; then
                printf '       New password saved in %s (show it: ./scripts/sharko-dev.sh creds)\n' "${SHARKO_DEV_PW_CACHE}"
            else
                log_warn "the new password could not be saved in ${SHARKO_DEV_PW_CACHE}, so 'creds' cannot show it; next time run: eval \"\$(./scripts/sharko-dev.sh rotate --export)\""
            fi
            printf '       Token: %s...\n' "${token:0:20}"
            echo "       Capture into your shell:  eval \"\$(./scripts/sharko-dev.sh rotate --export)\""
            ;;
    esac
    return 0
}

# =====================================================================
# Subcommand: do_smoke
# Forwards to scripts/smoke.sh after auto-extracting creds if missing.
# =====================================================================
do_smoke() {
    local arg
    for arg in "$@"; do
        case "$arg" in
            -h|--help)
                cat <<EOF
sharko-dev.sh smoke — run the personal-smoke test suite

Forwards to scripts/smoke.sh (V124-5.2). If \$ADMIN_PW or \$TOKEN are
not set in the environment, this command will auto-extract them via
'creds' + 'login' first.

All other flags are passed through to smoke.sh (-v for verbose, etc.).

Usage: ./scripts/sharko-dev.sh smoke [smoke.sh-flags]
EOF
                return 0
                ;;
        esac
    done

    if [ ! -x "${SCRIPT_DIR}/smoke.sh" ]; then
        log_fail "smoke.sh not found or not executable: ${SCRIPT_DIR}/smoke.sh"
        return 1
    fi

    # Auto-extract creds if either is missing.
    if [ -z "${ADMIN_PW:-}" ] || [ -z "${TOKEN:-}" ]; then
        log_info "auto-extracting credentials (ADMIN_PW and/or TOKEN unset)"
        # Only stdout (the export lines) is captured for eval; what login
        # says on stderr (for example the new password it picked at the
        # first login) goes to the terminal, never into eval.
        local creds_export
        creds_export=$(do_login --export)
        local rc=$?
        if [ $rc -ne 0 ]; then
            log_fail "auto-login failed; cannot run smoke without creds"
            return 1
        fi
        # Eval the export lines into our process so smoke.sh inherits them.
        eval "$creds_export"
        export ADMIN_PW TOKEN
    fi

    "${SCRIPT_DIR}/smoke.sh" "$@"
    return $?
}

# =====================================================================
# Subcommand: do_status
# One-shot env state check.
# =====================================================================
do_status() {
    local arg
    for arg in "$@"; do
        case "$arg" in
            -h|--help)
                cat <<EOF
sharko-dev.sh status — show current dev-env state

Reports: kind cluster, Sharko deployment, port-forward, /api/v1/health,
admin password retrievability, current TOKEN validity, ArgoCD readiness.

This command always targets the kind cluster kind-${KIND_CLUSTER_NAME} via
its own kubeconfig, so it works no matter which kubectl context you are
currently on — and it never changes your current context. Your current
context is shown for information only; being on a different context (e.g.
an EKS cluster) does NOT make status report an error.

Exit code: 0 if the kind dev-env is healthy, 1 if a real dev-env piece is
broken (cluster missing, Sharko down, port-forward dead, etc.).

Usage: ./scripts/sharko-dev.sh status
EOF
                return 0
                ;;
        esac
    done

    local exit_rc=0

    echo "${BOLD}Sharko dev environment status${RESET}"
    echo "=============================="

    # Cluster — the script always targets kind-${KIND_CLUSTER_NAME} via its own
    # kubeconfig, independent of the user's current context. Being on a
    # different context is NOT an error; we only fail if the kind cluster is
    # actually missing or unreachable.
    if kind_cluster_exists; then
        if ensure_kind_kubeconfig 2>/dev/null \
           && kctl get namespace "${SHARKO_NAMESPACE}" >/dev/null 2>&1; then
            printf '  cluster:        %skind-%s%s (targeted via its own kubeconfig — reachable)\n' \
                "$GREEN" "${KIND_CLUSTER_NAME}" "$RESET"
        elif ensure_kind_kubeconfig 2>/dev/null && kctl version >/dev/null 2>&1; then
            # API reachable but the sharko namespace isn't there yet (fresh cluster).
            printf '  cluster:        %skind-%s%s (targeted via its own kubeconfig — reachable, ns=%s not present yet)\n' \
                "$GREEN" "${KIND_CLUSTER_NAME}" "$RESET" "${SHARKO_NAMESPACE}"
        else
            printf '  cluster:        %skind-%s exists but is not reachable (control-plane may be wedged)%s\n' \
                "$RED" "${KIND_CLUSTER_NAME}" "$RESET"
            exit_rc=1
        fi
    else
        printf '  cluster:        %skind-%s not found%s\n' "$RED" "${KIND_CLUSTER_NAME}" "$RESET"
        exit_rc=1
    fi

    # Current kubectl context — INFO only. The script does not use this for its
    # own kubectl calls and never changes it.
    local current_ctx
    current_ctx=$(kubectl config current-context 2>/dev/null || echo "?")
    printf '  your context:   %s%s%s (info only — unaffected; script targets kind-%s)\n' \
        "$BLUE" "$current_ctx" "$RESET" "${KIND_CLUSTER_NAME}"

    # Sharko deployment
    local avail
    avail=$(kctl get deployment -n "${SHARKO_NAMESPACE}" sharko \
        -o jsonpath='{.status.availableReplicas}' 2>/dev/null || echo "")
    local desired
    desired=$(kctl get deployment -n "${SHARKO_NAMESPACE}" sharko \
        -o jsonpath='{.spec.replicas}' 2>/dev/null || echo "")
    if [ -n "$avail" ] && [ "$avail" -ge 1 ] 2>/dev/null; then
        local pod
        pod=$(kctl get pod -n "${SHARKO_NAMESPACE}" -l app.kubernetes.io/name=sharko \
            -o jsonpath='{.items[0].metadata.name}' 2>/dev/null || echo "?")
        printf '  Sharko:         %s%s %s/%s ready%s\n' "$GREEN" "$pod" "$avail" "${desired:-?}" "$RESET"
    else
        printf '  Sharko:         %sdeployment not Available in ns=%s%s\n' "$RED" "${SHARKO_NAMESPACE}" "$RESET"
        exit_rc=1
    fi

    # Port-forward
    if port_forward_alive; then
        printf '  port-forward:   %slocalhost:%s (alive)%s\n' "$GREEN" "${SHARKO_LOCAL_PORT}" "$RESET"
    else
        printf '  port-forward:   %sno listener on localhost:%s%s\n' "$RED" "${SHARKO_LOCAL_PORT}" "$RESET"
        exit_rc=1
    fi

    # /api/v1/health
    # Note: curl -w '%{http_code}' always prints a code (000 on connection
    # failure). Don't add `|| echo 000` — that doubles the output.
    local health_code
    health_code=$(curl -sS -o /dev/null -w '%{http_code}' --max-time 5 \
        "${HOST}/api/v1/health" 2>/dev/null)
    [ -z "$health_code" ] && health_code="000"
    if [ "$health_code" = "200" ]; then
        printf '  /api/v1/health: %s200%s\n' "$GREEN" "$RESET"
    else
        printf '  /api/v1/health: %s%s%s\n' "$RED" "$health_code" "$RESET"
        exit_rc=1
    fi

    # Admin password retrievability — repeat the fallback chain logic, in
    # the same order as creds (cache first, LO-24)
    local pw_path=""
    if [ -r "${SHARKO_DEV_PW_CACHE}" ] && [ -s "${SHARKO_DEV_PW_CACHE}" ]; then
        pw_path="cache (${SHARKO_DEV_PW_CACHE})"
    elif kctl get secret -n "${SHARKO_NAMESPACE}" sharko-initial-admin-secret >/dev/null 2>&1 \
       && [ -n "$(kctl get secret -n "${SHARKO_NAMESPACE}" sharko-initial-admin-secret \
            -o jsonpath='{.data.password}' 2>/dev/null)" ]; then
        pw_path="secret (V124-6.3)"
    elif [ -n "$(kctl logs -n "${SHARKO_NAMESPACE}" deployment/sharko 2>/dev/null \
         | sharko_password_from_log)" ]; then
        pw_path="current pod logs"
    elif [ -n "$(kctl logs -n "${SHARKO_NAMESPACE}" deployment/sharko --previous 2>/dev/null \
         | sharko_password_from_log)" ]; then
        pw_path="previous pod logs"
    fi
    if [ -n "$pw_path" ]; then
        printf '  admin password: %sretrievable via %s%s\n' "$GREEN" "$pw_path" "$RESET"
    else
        printf '  admin password: %snot retrievable (run: rotate or reset+install)%s\n' "$RED" "$RESET"
        exit_rc=1
    fi

    # Current TOKEN validity
    if [ -n "${TOKEN:-}" ]; then
        local me_code
        me_code=$(sharko_curl "${TOKEN}" -sS -o /dev/null -w '%{http_code}' --max-time 5 \
            "${HOST}/api/v1/users/me" 2>/dev/null)
        [ -z "$me_code" ] && me_code="000"
        if [ "$me_code" = "200" ]; then
            printf '  current TOKEN:  %svalid (last 20 chars: ...%s)%s\n' "$GREEN" "${TOKEN: -20}" "$RESET"
        elif [ "$me_code" = "401" ]; then
            printf '  current TOKEN:  %sstale (401 — re-run: login)%s\n' "$YELLOW" "$RESET"
        else
            printf '  current TOKEN:  %sunexpected status %s on /users/me%s\n' "$YELLOW" "$me_code" "$RESET"
        fi
    else
        printf '  current TOKEN:  %s$TOKEN unset (run: login --export)%s\n' "$YELLOW" "$RESET"
    fi

    # ArgoCD
    local argo_avail
    argo_avail=$(kctl get deployment -n argocd argocd-server \
        -o jsonpath='{.status.availableReplicas}' 2>/dev/null || echo "")
    if [ -n "$argo_avail" ] && [ "$argo_avail" -ge 1 ] 2>/dev/null; then
        printf '  ArgoCD:         %sargocd-server %s/1 ready%s\n' "$GREEN" "$argo_avail" "$RESET"
    else
        printf '  ArgoCD:         %snot ready (run: up)%s\n' "$YELLOW" "$RESET"
    fi

    echo
    if [ $exit_rc -eq 0 ]; then
        log_ok "all green"
    else
        log_warn "issues detected (see lines marked above)"
    fi
    return $exit_rc
}

# =====================================================================
# Subcommand: do_down
# Full teardown: delete kind cluster + cache + port-forward.
# =====================================================================
do_down() {
    local yes=0
    local arg
    for arg in "$@"; do
        case "$arg" in
            -h|--help)
                cat <<EOF
sharko-dev.sh down — full teardown

Deletes the kind cluster '${KIND_CLUSTER_NAME}' and ALL associated state
(Sharko, ArgoCD, the password cache, any port-forward).

Flags:
  --yes    skip confirmation prompt
  --help   this help

Usage: ./scripts/sharko-dev.sh down [--yes]
EOF
                return 0
                ;;
            --yes|-y)
                yes=1
                ;;
        esac
    done

    confirm_or_abort "$yes" \
        "This will DELETE the kind cluster '${KIND_CLUSTER_NAME}' and ALL state. Continue?" \
        || return 1

    log_info "killing port-forward"
    kill_port_forward

    if kind_cluster_exists; then
        log_info "kind delete cluster --name ${KIND_CLUSTER_NAME}"
        if ! kind delete cluster --name "${KIND_CLUSTER_NAME}"; then
            log_fail "kind delete cluster failed"
            return 1
        fi
    else
        log_info "kind cluster '${KIND_CLUSTER_NAME}' not present (already torn down)"
    fi

    log_info "removing password cache ${SHARKO_DEV_PW_CACHE}"
    rm -f "${SHARKO_DEV_PW_CACHE}"

    echo
    log_ok "teardown complete"
    return 0
}

# =====================================================================
# Subcommand: do_upgrade (V126-5.1 / #190)
# Upgrade Sharko to a specific published OCI chart version. Polls until
# the OCI artifact is available (catches publish-race), runs helm upgrade
# against the published chart (catches values-defaults / image-manifest /
# version-stamping bugs that don't show with the local chart), restarts
# the pod + port-forward, then verifies the reported /api/v1/health
# version matches.
#
# Integrated from .local/scripts-pending/upgrade.sh (87 lines, standalone
# maintainer script) so it lives next to all other lifecycle commands.
# =====================================================================
do_upgrade() {
    local version=""
    local arg
    for arg in "$@"; do
        case "$arg" in
            -h|--help)
                cat <<EOF
sharko-dev.sh upgrade — upgrade Sharko to a published OCI chart version

Polls oci://ghcr.io/moranweissman/sharko/sharko:<version> until available
(handles OCI publish race), runs 'helm upgrade' against the PUBLISHED
chart (NOT the local checkout — that's what 'rebuild' is for), restarts
the pod, restarts the Sharko port-forward, then verifies the version
reported by /api/v1/health matches the requested version.

Why use this instead of 'rebuild':
  Running against the published artifact catches bugs that only surface
  in the real release path — values-defaults regressions, image manifest
  issues, version-stamping bugs, and OCI publish race conditions. After
  cutting a release tag, use 'upgrade' to validate the published
  artifact before declaring the release good.

Usage:
  ./scripts/sharko-dev.sh upgrade <version>    # explicit version (e.g. 1.24.1)
  ./scripts/sharko-dev.sh upgrade              # use charts/sharko/Chart.yaml version
  ./scripts/sharko-dev.sh upgrade --help       # this help

Requirements:
  - kind cluster '${KIND_CLUSTER_NAME}' up
  - helm release 'sharko' installed in namespace '${SHARKO_NAMESPACE}'
  - network access to ghcr.io
EOF
                return 0
                ;;
            -*)
                log_fail "unknown flag: $arg"
                echo "       Try: ./scripts/sharko-dev.sh upgrade --help" >&2
                return 1
                ;;
            *)
                if [ -z "$version" ]; then
                    version="$arg"
                else
                    log_fail "unexpected extra argument: $arg"
                    echo "       Usage: ./scripts/sharko-dev.sh upgrade [<version>]" >&2
                    return 1
                fi
                ;;
        esac
    done

    # Default to Chart.yaml version (same mechanism the original standalone
    # script used — grep + awk is portable across macOS/Linux without a yq
    # dependency).
    if [ -z "$version" ]; then
        local chart_yaml="${REPO_ROOT}/charts/sharko/Chart.yaml"
        if [ ! -r "$chart_yaml" ]; then
            log_fail "charts/sharko/Chart.yaml not readable at $chart_yaml"
            return 1
        fi
        version=$(grep '^version:' "$chart_yaml" | awk '{print $2}' | head -1)
        if [ -z "$version" ]; then
            log_fail "could not parse version from $chart_yaml"
            return 1
        fi
        log_info "no version arg — using charts/sharko/Chart.yaml version: ${version}"
    fi

    # Pre-flight: cluster + release must exist (we're upgrading, not installing).
    if ! kind_cluster_exists; then
        log_fail "kind cluster '${KIND_CLUSTER_NAME}' not found"
        echo "       Run: ./scripts/sharko-dev.sh up" >&2
        return 1
    fi
    if ! helm_release_exists; then
        log_fail "no helm release 'sharko' in namespace '${SHARKO_NAMESPACE}'"
        echo "       Run: ./scripts/sharko-dev.sh install" >&2
        return 1
    fi
    ensure_kind_kubeconfig || return 1

    local chart="oci://ghcr.io/moranweissman/sharko/sharko"

    log_info "upgrading Sharko to v${version}"
    log_info "polling for ${chart}:${version} (up to 5 minutes)"

    # Wait up to 30*10s = 5 min for the OCI artifact to be available.
    local i pulled=0
    for i in $(seq 1 30); do
        if helm pull "$chart" --version "$version" --destination /tmp >/dev/null 2>&1; then
            rm -f "/tmp/sharko-${version}.tgz"
            pulled=1
            log_ok "helm chart v${version} available"
            break
        fi
        sleep 10
        printf '.'
    done
    if [ "$pulled" != "1" ]; then
        echo
        log_fail "timeout waiting for ${chart}:${version} (5 min)"
        echo "       Verify the release tag exists and the OCI publish workflow finished." >&2
        return 1
    fi

    log_info "helm upgrade sharko ${chart} --version ${version} -n ${SHARKO_NAMESPACE}"
    if ! khelm upgrade sharko "$chart" --version "$version" -n "${SHARKO_NAMESPACE}" >/tmp/sharko-dev-upgrade.log 2>&1; then
        log_fail "helm upgrade failed (last 20 lines):"
        tail -20 /tmp/sharko-dev-upgrade.log >&2
        return 1
    fi
    log_ok "helm upgrade complete"

    log_info "kubectl rollout restart deployment/sharko"
    if ! kctl rollout restart deployment/sharko -n "${SHARKO_NAMESPACE}" >/dev/null 2>&1; then
        log_fail "rollout restart failed"
        return 1
    fi
    log_info "kubectl rollout status (timeout 90s)"
    if ! kctl rollout status deployment/sharko -n "${SHARKO_NAMESPACE}" --timeout=90s >/dev/null 2>&1; then
        log_fail "deployment/sharko did not become ready within 90s"
        kctl logs -n "${SHARKO_NAMESPACE}" deployment/sharko --tail=20 >&2 || true
        return 1
    fi
    log_ok "rollout complete"

    # Restart port-forward — reuse the shared helper which already does
    # kill + restart + 30s readiness wait via /api/v1/health.
    log_info "restarting port-forward localhost:${SHARKO_LOCAL_PORT} -> svc/sharko:${SHARKO_REMOTE_PORT}"
    if ! start_port_forward; then
        return 1
    fi
    log_ok "port-forward up; /api/v1/health: 200"

    # Verify reported version matches requested version.
    local actual
    actual=$(curl -sS --max-time 5 "${HOST}/api/v1/health" 2>/dev/null \
        | python3 -c "import sys,json
try:
    print(json.load(sys.stdin).get('version','unknown'))
except Exception:
    pass" 2>/dev/null || true)
    if [ -z "$actual" ]; then
        actual="unreachable"
    fi
    if [ "$actual" = "$version" ]; then
        log_ok "Sharko v${version} running on ${HOST} (reported version matches)"
    else
        log_warn "expected v${version}, got v${actual}"
        echo "       The pod is running but reports a different version — possible version-stamping bug." >&2
        return 1
    fi

    # Print startup logs without health-check noise.
    echo
    log_info "recent startup logs:"
    kctl logs -n "${SHARKO_NAMESPACE}" -l app.kubernetes.io/name=sharko --since=30s 2>/dev/null \
        | grep -v "request completed" | head -20 || true
    echo
    log_ok "upgrade to v${version} complete"
    return 0
}

# =====================================================================
# Subcommand: do_argocd_token (V124-9)
# Generates an ArgoCD API token for use in Sharko's wizard step 3.
# Codifies the 8-command apiKey gauntlet: port-forward, patch argocd-cm,
# restart argocd-server, re-establish port-forward, argocd login, generate.
# =====================================================================
do_argocd_token() {
    local mode="default"           # default | export | quiet
    local service_account=0        # 0 = use admin, 1 = use 'sharko' account
    local local_port="${ARGOCD_LOCAL_PORT}"

    # ArgoCD's in-cluster service URL (what the Sharko wizard step 3 expects;
    # printed verbatim alongside the token so the maintainer can paste both).
    local argocd_url="https://argocd-server.argocd.svc.cluster.local"

    local arg
    while [ $# -gt 0 ]; do
        arg="$1"
        case "$arg" in
            -h|--help)
                cat <<EOF
sharko-dev.sh argocd-token — generate an ArgoCD account token for Sharko

Generates an API token usable in Sharko's wizard step 3 (ArgoCD connection).
Handles the full apiKey-capability dance: argocd-cm patch (if needed),
argocd-server restart, port-forward management, login, token generate.

Usage:
  ./scripts/sharko-dev.sh argocd-token [flags]

Flags:
  --export              Print only \`export ARGOCD_TOKEN=... ARGOCD_URL=...\`
                        for eval-via-pipe: eval "\$(./scripts/sharko-dev.sh argocd-token --export)"
  -q, --quiet           Print only the raw token (for piping)
  --service-account     Use a dedicated 'sharko' ArgoCD account instead of 'admin'
                        (recommended for production-like setups; default uses admin)
  --port <N>            ArgoCD port-forward local port (default 18080)
  -h, --help            This message

Environment:
  ARGOCD_LOCAL_PORT     Default 18080

Notes:
  Leaves the argocd-server port-forward running on localhost:${local_port}
  for subsequent CLI/UI access (the 'ready' subcommand and Sharko wizard
  step 3 depend on it). Clean it up explicitly with:
    ./scripts/sharko-dev.sh down --yes        # full teardown
    ./scripts/sharko-dev.sh reset --yes       # only Sharko, ArgoCD survives
EOF
                return 0
                ;;
            --export) mode="export" ;;
            -q|--quiet) mode="quiet" ;;
            --service-account) service_account=1 ;;
            --port)
                shift
                if [ -z "${1:-}" ]; then
                    log_fail "--port requires a numeric argument"
                    return 1
                fi
                local_port="$1"
                ;;
        esac
        shift
    done

    # Pick which ArgoCD account we'll act on. Single point of branching for
    # everything below (which capability key to patch + which account to login
    # / generate-token against).
    local target_account="admin"
    if [ "$service_account" = "1" ]; then
        target_account="sharko"
    fi

    # Target the kind cluster via its own kubeconfig (all kubectl below).
    ensure_kind_kubeconfig || return 1

    # ---- 1. Port-forward up? ----
    # V124-12.2: delegate to shared helpers (argocd_pf_alive +
    # start_argocd_port_forward) so do_argocd_token, do_port_forward, and
    # do_ready all use the same kill+restart pattern.
    if argocd_pf_alive "$local_port"; then
        [ "$mode" = "default" ] && log_info "reusing existing port-forward on localhost:${local_port}"
    else
        [ "$mode" = "default" ] && log_info "starting port-forward localhost:${local_port} -> svc/argocd-server:443"
        if ! start_argocd_port_forward "$local_port"; then
            return 1
        fi
    fi

    # ---- 2. apiKey capability check + patch ----
    # The capability key depends on the target account:
    #   admin  → "apiKey, login"  (admin still needs to be able to login via UI)
    #   sharko → "apiKey"          (service account, no UI login needed)
    local cap_key="accounts.${target_account}"
    local desired_caps
    if [ "$service_account" = "1" ]; then
        desired_caps="apiKey"
    else
        desired_caps="apiKey, login"
    fi

    # jsonpath traverses on '.', so we must escape the dot in the dotted key
    # (e.g. 'accounts.admin' → 'accounts\.admin') for kubectl to look up the
    # right ConfigMap data field instead of trying to descend into 'accounts'.
    local cap_key_jp="${cap_key/./\\.}"
    local current_caps
    current_caps=$(kctl get configmap argocd-cm -n argocd \
        -o "jsonpath={.data.${cap_key_jp}}" 2>/dev/null || true)

    local patched=0
    if printf '%s' "$current_caps" | grep -q "apiKey"; then
        [ "$mode" = "default" ] && log_info "apiKey capability already enabled for account '${target_account}'"
    else
        [ "$mode" = "default" ] && log_info "patching argocd-cm: ${cap_key}=\"${desired_caps}\""
        if ! kctl patch configmap argocd-cm -n argocd --type merge \
             -p "{\"data\":{\"${cap_key}\":\"${desired_caps}\"}}" >/dev/null 2>&1; then
            log_fail "kubectl patch configmap argocd-cm failed"
            return 1
        fi
        patched=1
    fi

    # ---- 3. Account RBAC grant (always — for whichever account we mint a token for) ----
    # Goal: ensure "g, ${target_account}, role:admin" is in argocd-rbac-cm policy.csv.
    #
    # Why this is needed even for the built-in 'admin' account (V2-cleanup-10):
    # ArgoCD's admin superuser bypass applies ONLY to the password *session*
    # (token sub "admin"). An apiKey token minted for admin has sub
    # "admin:apiKey" and is NOT covered by that bypass — it is subject to
    # argocd-rbac-cm just like any other account. With an empty policy.csv the
    # admin apiKey token gets HTTP 403 on every application read, so Sharko's
    # bootstrap-app probe fails on a fresh 'ready'. Granting the account
    # role:admin here (a group binding, NOT policy.default) gives the apiKey
    # token the access it needs without making anonymous/other users admin.
    # rbac-cm hot-reloads, so no argocd-server restart is required; this runs
    # before the token is generated (step 7) so the grant is in place first.
    #
    # Idempotency caveat: kubectl patch --type merge REPLACES the whole
    # policy.csv string. We avoid that by reading current value, appending
    # only if our line is not already present, then writing the merged
    # value back.
    local current_policy
    current_policy=$(kctl get configmap argocd-rbac-cm -n argocd \
        -o jsonpath='{.data.policy\.csv}' 2>/dev/null || true)

    local account_rule="g, ${target_account}, role:admin"
    if printf '%s' "$current_policy" | grep -qxF "$account_rule"; then
        [ "$mode" = "default" ] && log_info "argocd-rbac-cm already grants ${target_account} role:admin"
    else
        local new_policy
        if [ -z "$current_policy" ]; then
            new_policy="$account_rule"
        else
            # Preserve trailing newline behavior — append our line.
            new_policy="${current_policy}
${account_rule}"
            [ "$mode" = "default" ] && log_warn "argocd-rbac-cm policy.csv had pre-existing rules — appending ${target_account} role:admin (verify with: kubectl get configmap argocd-rbac-cm -n argocd -o jsonpath='{.data.policy\\.csv}')"
        fi

        # Use kubectl patch via stdin to avoid embedding newlines in a
        # one-liner shell-quoted JSON string. python3 (already a preflight
        # tool) renders the JSON safely.
        local patch_json
        patch_json=$(NEW_POLICY="$new_policy" python3 -c '
import json, os
print(json.dumps({"data": {"policy.csv": os.environ["NEW_POLICY"]}}))
' 2>/dev/null)
        if [ -z "$patch_json" ]; then
            log_fail "failed to render argocd-rbac-cm patch JSON"
            return 1
        fi
        if ! printf '%s' "$patch_json" | kctl patch configmap argocd-rbac-cm \
             -n argocd --type merge --patch-file=/dev/stdin >/dev/null 2>&1; then
            log_fail "kubectl patch configmap argocd-rbac-cm failed"
            return 1
        fi
        [ "$mode" = "default" ] && log_ok "patched argocd-rbac-cm to grant ${target_account} role:admin"
    fi

    # ---- 4. Restart argocd-server (only if we patched argocd-cm) ----
    if [ "$patched" = "1" ]; then
        [ "$mode" = "default" ] && log_info "restarting argocd-server (apiKey capability change)"
        if ! kctl rollout restart -n argocd deployment/argocd-server >/dev/null 2>&1; then
            log_fail "kubectl rollout restart deployment/argocd-server failed"
            return 1
        fi
        if ! kctl rollout status -n argocd deployment/argocd-server --timeout=90s >/dev/null 2>&1; then
            log_fail "argocd-server rollout did not complete within 90s"
            return 1
        fi

        # The deployment restart killed our port-forward — re-establish it.
        # V124-12.2: shared helper handles kill+restart+wait.
        [ "$mode" = "default" ] && log_info "re-establishing port-forward after argocd-server restart"
        if ! start_argocd_port_forward "$local_port"; then
            log_fail "port-forward did not recover after argocd-server restart"
            return 1
        fi
        [ "$mode" = "default" ] && log_ok "patched argocd-cm to enable apiKey capability + restarted argocd-server"
    fi

    # ---- 5. Read admin password ----
    local admin_pw
    admin_pw=$(kctl get secret -n argocd argocd-initial-admin-secret \
        -o jsonpath='{.data.password}' 2>/dev/null | base64 -d 2>/dev/null || true)
    if [ -z "$admin_pw" ]; then
        log_fail "argocd-initial-admin-secret not found or empty"
        echo "       Either restore via fresh ArgoCD install OR document the rotated password manually." >&2
        return 1
    fi

    # ---- 6. argocd login ----
    # We always login as admin (admin can always login; sharko service account
    # has only apiKey capability and cannot login via the CLI). To generate a
    # token for the sharko account we use --account on generate-token below.
    [ "$mode" = "default" ] && log_info "argocd login localhost:${local_port} as admin"
    local login_out
    login_out=$(argocd login "localhost:${local_port}" \
        --username admin --password "$admin_pw" \
        --insecure --grpc-web 2>&1)
    local login_rc=$?
    if [ $login_rc -ne 0 ]; then
        log_fail "argocd login failed (rc=${login_rc})"
        printf '%s\n' "$login_out" | head -10 >&2
        return 1
    fi

    # ---- 7. Generate token ----
    [ "$mode" = "default" ] && log_info "argocd account generate-token --account ${target_account}"
    local token
    token=$(argocd account generate-token --account "$target_account" 2>&1)
    local gen_rc=$?
    if [ $gen_rc -ne 0 ] || [ -z "$token" ]; then
        log_fail "argocd account generate-token failed (rc=${gen_rc})"
        printf '%s\n' "$token" | head -10 >&2
        return 1
    fi

    # generate-token sometimes prints leading/trailing whitespace; trim.
    token=$(printf '%s' "$token" | tr -d '[:space:]')
    if [ -z "$token" ]; then
        log_fail "generated token is empty after trim"
        return 1
    fi

    # ---- 8. Output ----
    # V124-12.3: leave port-forward running for ready/UI/CLI access; user
    # explicitly cleans via 'down' or 'reset'. The kubectl port-forward
    # was started with `&` + `disown`, so it persists after this function
    # returns. No explicit kill at end is intentional.
    case "$mode" in
        export)
            printf 'export ARGOCD_TOKEN=%q\n' "$token"
            printf 'export ARGOCD_URL=%q\n' "$argocd_url"
            ;;
        quiet)
            printf '%s\n' "$token"
            ;;
        *)
            log_ok "ArgoCD token generated for account '${target_account}'"
            printf '       Token: %s...\n' "${token:0:20}"
            echo
            echo "       Use eval-via-pipe to export into your shell:"
            echo "         eval \"\$(./scripts/sharko-dev.sh argocd-token --export)\""
            echo
            printf '       ARGOCD_URL: %s\n' "$argocd_url"
            ;;
    esac
    return 0
}

# =====================================================================
# Subcommand: do_port_forward (V124-12.2)
# Restart Sharko + ArgoCD port-forwards together (or one of them) so the
# maintainer never has to remember both kubectl invocations.
# =====================================================================
do_port_forward() {
    local target="both"            # both | sharko | argocd
    local sharko_port="${SHARKO_LOCAL_PORT}"
    local argocd_port="${ARGOCD_LOCAL_PORT}"

    while [ $# -gt 0 ]; do
        case "$1" in
            -h|--help)
                cat <<EOF
sharko-dev.sh port-forward (alias: pf) — restart kubectl port-forwards

Default: kills any existing Sharko AND ArgoCD port-forwards, restarts
both, verifies TCP + health on each. Use the flags below to scope it
to one target.

Flags:
  --sharko              only restart the Sharko port-forward
  --argocd              only restart the ArgoCD port-forward
  --port <N>            override Sharko local port (default ${SHARKO_LOCAL_PORT})
  --argocd-port <N>     override ArgoCD local port (default ${ARGOCD_LOCAL_PORT})
  -h, --help            this message

Environment:
  SHARKO_LOCAL_PORT     default 8080
  ARGOCD_LOCAL_PORT     default 18080

Usage:
  ./scripts/sharko-dev.sh port-forward
  ./scripts/sharko-dev.sh pf --sharko
  ./scripts/sharko-dev.sh pf --argocd
  ./scripts/sharko-dev.sh pf --port 8081 --argocd-port 18081
EOF
                return 0
                ;;
            --sharko) target="sharko" ;;
            --argocd) target="argocd" ;;
            --port)
                shift
                if [ -z "${1:-}" ]; then
                    log_fail "--port requires a numeric argument"
                    return 1
                fi
                sharko_port="$1"
                ;;
            --argocd-port)
                shift
                if [ -z "${1:-}" ]; then
                    log_fail "--argocd-port requires a numeric argument"
                    return 1
                fi
                argocd_port="$1"
                ;;
            *)
                log_fail "unknown flag: $1"
                echo "       Try: ./scripts/sharko-dev.sh port-forward --help" >&2
                return 1
                ;;
        esac
        shift
    done

    ensure_kind_kubeconfig || return 1

    local rc=0

    if [ "$target" = "both" ] || [ "$target" = "sharko" ]; then
        if ! kctl get deployment -n "${SHARKO_NAMESPACE}" sharko >/dev/null 2>&1; then
            log_warn "deployment/sharko not found in namespace '${SHARKO_NAMESPACE}' — skipping Sharko port-forward"
            [ "$target" = "sharko" ] && rc=1
        else
            log_info "restarting Sharko port-forward localhost:${sharko_port} -> svc/sharko:${SHARKO_REMOTE_PORT}"
            # start_port_forward uses $SHARKO_LOCAL_PORT internally; if the
            # caller overrode --port, propagate via env for this call.
            local _saved="${SHARKO_LOCAL_PORT}"
            SHARKO_LOCAL_PORT="$sharko_port"
            HOST="http://localhost:${SHARKO_LOCAL_PORT}"
            if start_port_forward; then
                log_ok "Sharko port-forward: localhost:${sharko_port} (alive)"
            else
                log_fail "Sharko port-forward: localhost:${sharko_port} (failed)"
                rc=1
            fi
            SHARKO_LOCAL_PORT="$_saved"
            HOST="http://localhost:${SHARKO_LOCAL_PORT}"
        fi
    fi

    if [ "$target" = "both" ] || [ "$target" = "argocd" ]; then
        if ! kctl get deployment -n argocd argocd-server >/dev/null 2>&1; then
            log_warn "deployment/argocd-server not found — skipping ArgoCD port-forward"
            [ "$target" = "argocd" ] && rc=1
        else
            log_info "restarting ArgoCD port-forward localhost:${argocd_port} -> svc/argocd-server:443"
            if start_argocd_port_forward "$argocd_port"; then
                log_ok "ArgoCD port-forward: localhost:${argocd_port} (alive)"
            else
                log_fail "ArgoCD port-forward: localhost:${argocd_port} (failed)"
                rc=1
            fi
        fi
    fi

    return $rc
}

# =====================================================================
# Subcommand: do_ready (V124-12.1)
# THE primary maintainer entry point. From any state (no cluster, partial
# install, partial port-forward) brings the dev env to "ready" + prints
# a unified summary of every credential the maintainer needs.
# =====================================================================
do_ready() {
    local mode="default"           # default | export | quiet

    while [ $# -gt 0 ]; do
        case "$1" in
            -h|--help)
                cat <<EOF
sharko-dev.sh ready — one-command dev environment + unified credential summary

THE primary maintainer entry point. From any state (no cluster, partial
install, dead port-forwards) brings everything up to "ready" and prints
every credential the maintainer needs:
  - Sharko URL (local + in-cluster) + admin password + bearer token
  - ArgoCD URL (local + in-cluster) + admin password + account token
  - Both port-forwards live (sharko on ${SHARKO_LOCAL_PORT}, argocd on ${ARGOCD_LOCAL_PORT})

State-aware: each phase only runs if its check fails. Re-running on a
fully-up env is idempotent and finishes in under 2 seconds.

Runs the V126-5.1 preflight resource check first: detects stale kind
clusters, low Docker memory headroom, orphan k8s_* containers, and a
degraded '${KIND_CLUSTER_NAME}' before any bring-up work. Stale-cluster
and degraded-cluster prompts are interactive by default; --force-clean
makes them non-interactive (auto-deletes).

Output modes:
  default       unicode-box human-readable summary (or ASCII if piped)
  --export      export lines for eval-via-pipe:
                  eval "\$(./scripts/sharko-dev.sh ready --export)"
                Exports SHARKO_URL, ADMIN_PW, TOKEN, ARGOCD_URL,
                ARGOCD_LOCAL_URL, ARGOCD_ADMIN_PW, ARGOCD_TOKEN.
  -q|--quiet    one-liner per service (terse but readable)
  --force-clean non-interactive preflight: skip prompts, auto-delete
                stale and degraded kind clusters
  -h|--help     this message

Usage: ./scripts/sharko-dev.sh ready [--export | -q | --quiet] [--force-clean]
EOF
                return 0
                ;;
            --export) mode="export" ;;
            -q|--quiet) mode="quiet" ;;
            --force-clean)
                SHARKO_FORCE_CLEAN=1
                export SHARKO_FORCE_CLEAN
                ;;
            *)
                log_fail "unknown flag: $1"
                echo "       Try: ./scripts/sharko-dev.sh ready --help" >&2
                return 1
                ;;
        esac
        shift
    done

    preflight_once || return $?

    # ---- 1. State detection ----
    local need_cluster=0 need_argocd=0 need_sharko=0
    local need_sharko_pf=0 need_argocd_pf=0

    kind_cluster_exists || need_cluster=1
    if [ "$need_cluster" = "0" ]; then
        argocd_ready || need_argocd=1
        helm_release_exists || need_sharko=1
    else
        # No cluster ⇒ nothing else can be present.
        need_argocd=1
        need_sharko=1
    fi
    port_forward_alive || need_sharko_pf=1
    argocd_pf_alive || need_argocd_pf=1

    # ---- 2. Bring up missing pieces ----
    if [ "$mode" = "default" ]; then
        log_info "ready: state — cluster=${need_cluster}/argocd=${need_argocd}/sharko=${need_sharko}/sharko_pf=${need_sharko_pf}/argocd_pf=${need_argocd_pf} (1=needed)"
    fi

    if [ "$need_cluster" = "1" ]; then
        up_cluster_only || return $?
    fi
    if [ "$need_argocd" = "1" ]; then
        up_argocd_only || return $?
    fi
    if [ "$need_sharko" = "1" ]; then
        # do_install handles docker daemon + build + helm + rollout + pf
        # + creds extraction. After this, Sharko port-forward is alive too.
        do_install || return $?
        need_sharko_pf=0
    fi
    if [ "$need_sharko_pf" = "1" ]; then
        log_info "starting Sharko port-forward"
        if ! start_port_forward; then
            log_fail "Sharko port-forward did not come up"
            return 1
        fi
    fi
    if [ "$need_argocd_pf" = "1" ]; then
        log_info "starting ArgoCD port-forward"
        if ! start_argocd_port_forward; then
            log_fail "ArgoCD port-forward did not come up"
            return 1
        fi
    fi

    # ---- 3. Extract credentials (idempotent — always run) ----
    local sharko_pw=""
    local sharko_token=""
    local argocd_pw=""
    local argocd_token=""

    sharko_pw=$(do_creds --quiet 2>/dev/null || true)
    if [ -z "$sharko_pw" ]; then
        log_fail "could not extract Sharko admin password (try: ./scripts/sharko-dev.sh creds)"
        return 1
    fi

    # If the caller has a valid $TOKEN already, reuse it. This keeps `ready`
    # from hammering /api/v1/auth/login on every re-run — the Sharko backend
    # rate-limits admin logins (V124-3.x) so even though re-extraction is
    # the documented model, blindly re-logging in 5x in 30s blocks the test
    # loop. /api/v1/users/me is a cheap auth-check. It answers 200 even
    # while Sharko still asks for a new password (LO-24), so the token is
    # reused only when the answer does not say must_change_password.
    if [ -n "${TOKEN:-}" ]; then
        local me_answer me_code
        me_answer=$(sharko_curl "${TOKEN}" -sS -w '\n%{http_code}' --max-time 3 \
            "${HOST}/api/v1/users/me" 2>/dev/null || true)
        me_code="${me_answer##*$'\n'}"
        if [ "$me_code" = "200" ] \
           && ! printf '%s' "${me_answer%$'\n'*}" | grep -q '"must_change_password": *true'; then
            sharko_token="$TOKEN"
        fi
    fi

    if [ -z "$sharko_token" ]; then
        # Re-export so do_login picks it up without re-querying creds.
        ADMIN_PW="$sharko_pw"
        export ADMIN_PW
        sharko_token=$(do_login --quiet || true)
        if [ -z "$sharko_token" ]; then
            log_fail "could not log in to Sharko (try: ./scripts/sharko-dev.sh login or wait 60s if rate-limited)"
            return 1
        fi
        # The login ran in a subshell. When Sharko asked for a new password
        # (first login, LO-24) the new one is in the cache file now.
        sharko_pw=$(cat "${SHARKO_DEV_PW_CACHE}" 2>/dev/null || printf '%s' "$sharko_pw")
    fi

    ensure_kind_kubeconfig || return 1
    argocd_pw=$(kctl get secret -n argocd argocd-initial-admin-secret \
        -o jsonpath='{.data.password}' 2>/dev/null | base64 -d 2>/dev/null || true)
    if [ -z "$argocd_pw" ]; then
        log_warn "argocd-initial-admin-secret missing — token generation may have rotated it; password unavailable"
    fi

    argocd_token=$(do_argocd_token --quiet 2>/dev/null || true)
    if [ -z "$argocd_token" ]; then
        log_fail "could not generate ArgoCD token (try: ./scripts/sharko-dev.sh argocd-token)"
        return 1
    fi

    local sharko_local_url="http://localhost:${SHARKO_LOCAL_PORT}"
    local sharko_incluster_url="http://sharko.${SHARKO_NAMESPACE}.svc.cluster.local"
    local argocd_local_url="https://localhost:${ARGOCD_LOCAL_PORT}"
    local argocd_incluster_url="https://argocd-server.argocd.svc.cluster.local"

    # ---- 4. Output ----
    case "$mode" in
        export)
            printf 'export SHARKO_URL=%q\n' "$sharko_local_url"
            printf 'export ADMIN_PW=%q\n' "$sharko_pw"
            printf 'export TOKEN=%q\n' "$sharko_token"
            printf 'export ARGOCD_LOCAL_URL=%q\n' "$argocd_local_url"
            printf 'export ARGOCD_URL=%q\n' "$argocd_incluster_url"
            printf 'export ARGOCD_ADMIN_PW=%q\n' "$argocd_pw"
            printf 'export ARGOCD_TOKEN=%q\n' "$argocd_token"
            return 0
            ;;
        quiet)
            printf 'Sharko: %s  pw=%s  token=%s\n' \
                "$sharko_local_url" "$sharko_pw" "$sharko_token"
            printf 'ArgoCD: %s  pw=%s  token=%s\n' \
                "$argocd_local_url" "$argocd_pw" "$argocd_token"
            return 0
            ;;
    esac

    # ---- default: unicode-box (TTY) or ASCII (pipe) summary ----
    # Picking simple character constants keeps the layout readable and easy
    # to audit. We don't right-pad lines; modern terminals handle ragged
    # right edges fine and the ASCII fallback would otherwise need careful
    # width math.
    local TL TR BL BR HZ VT MID_L MID_R
    if [ -t 1 ]; then
        TL=$'╔'; TR=$'╗'; BL=$'╚'; BR=$'╝'
        HZ=$'═'; VT=$'║'
        MID_L=$'╠'; MID_R=$'╣'
    else
        TL='+'; TR='+'; BL='+'; BR='+'
        HZ='-'; VT='|'
        MID_L='+'; MID_R='+'
    fi
    # Build the horizontal rule: 66 HZ chars between the corners.
    local rule=""
    local i
    for i in $(seq 1 66); do rule="${rule}${HZ}"; done

    echo
    printf '%s%s%s\n' "$TL" "$rule" "$TR"
    printf '%s  %sSharko dev environment - READY%s\n' "$VT" "$BOLD" "$RESET"
    # Inner rows: left-VT only. Right-edge alignment intentionally relaxed
    # because credential strings vary in width. Tokens are printed in full
    # (V124-13.1) so the maintainer can copy-paste without a re-extraction
    # round-trip; this is a local kind-cluster summary so masking is not in
    # scope.
    printf '%s%s%s\n' "$MID_L" "$rule" "$MID_R"
    printf '%s\n' "$VT"
    printf '%s  %sSharko%s\n' "$VT" "$BOLD" "$RESET"
    printf '%s    URL (local):       %s\n'             "$VT" "$sharko_local_url"
    printf '%s    URL (in-cluster):  %s\n'             "$VT" "$sharko_incluster_url"
    printf '%s    Admin password:    %s\n'             "$VT" "$sharko_pw"
    printf '%s    Bearer token:      %s\n'             "$VT" "$sharko_token"
    printf '%s\n' "$VT"
    printf '%s  %sArgoCD%s\n' "$VT" "$BOLD" "$RESET"
    printf '%s    URL (local):       %s\n'             "$VT" "$argocd_local_url"
    printf '%s    URL (in-cluster):  %s\n'             "$VT" "$argocd_incluster_url"
    printf '%s    Admin password:    %s\n'             "$VT" "$argocd_pw"
    printf '%s    Account token:     %s\n'             "$VT" "$argocd_token"
    printf '%s\n' "$VT"
    printf '%s  Port-forwards: %sBOTH running (sharko %s, argocd %s)%s\n' \
        "$VT" "$GREEN" "$SHARKO_LOCAL_PORT" "$ARGOCD_LOCAL_PORT" "$RESET"
    printf '%s\n' "$VT"
    printf '%s%s%s\n' "$MID_L" "$rule" "$MID_R"
    printf '%s  %sNext steps%s\n' "$VT" "$BOLD" "$RESET"
    printf '%s    1. Open Sharko:   %shttp://localhost:%s%s  (admin / password above)\n' \
        "$VT" "$BOLD" "$SHARKO_LOCAL_PORT" "$RESET"
    printf '%s    2. Add a cluster for Sharko to manage:\n' "$VT"
    printf '%s         %s./scripts/sharko-dev.sh kind-target create 1%s\n' \
        "$VT" "$BOLD" "$RESET"
    printf '%s    3. Register it in the UI:\n' "$VT"
    printf '%s         Clusters -> Register -> Generic K8s (kubeconfig),\n' "$VT"
    printf '%s         then paste the kubeconfig file the command above prints.\n' "$VT"
    printf '%s         (The cluster Secret reconciler only activates after you\n' "$VT"
    printf '%s          save the ArgoCD connection in the Sharko wizard.)\n' "$VT"
    printf '%s\n' "$VT"
    printf '%s%s%s\n' "$MID_L" "$rule" "$MID_R"
    printf '%s  Eval-via-pipe to export into your shell:\n' "$VT"
    printf '%s    %seval "$(./scripts/sharko-dev.sh ready --export)"%s\n' \
        "$VT" "$BOLD" "$RESET"
    printf '%s%s%s\n' "$BL" "$rule" "$BR"

    return 0
}

# =====================================================================
# Subcommand: do_argocd_reset (V124-17 / BUG-043)
# Wipe the ArgoCD bootstrap state — cluster-addons-bootstrap Application +
# cluster-addons AppProject + any AppSets the bootstrap created — without
# tearing down the kind cluster or the Sharko helm release. Lets the
# maintainer re-test the wizard end-to-end after wiping Sharko config +
# repo state, where `down` is too heavy and re-running the wizard
# otherwise hits "already exists" on the leftover ArgoCD objects.
#
# Names match templates/bootstrap/root-app.yaml:
#   - Application: cluster-addons-bootstrap (namespace: argocd)
#   - AppProject:  cluster-addons (namespace: argocd)
# (Verified at write-time — drift in the template would break this script,
# but templates_test.go pins the Application name, and the AppProject
# rarely changes.)
#
# Idempotent: every kubectl call uses --ignore-not-found so re-running on
# a clean cluster is a no-op. Cascade-foreground on the Application waits
# for the resources-finalizer to clean up child AppSets before returning,
# so subsequent `argocd-reset` invocations or wizard runs can't race the
# finalizer.
# =====================================================================
do_argocd_reset() {
    local yes_flag=0
    local arg
    for arg in "$@"; do
        case "$arg" in
            -h|--help)
                cat <<EOF
sharko-dev.sh argocd-reset — wipe ArgoCD bootstrap state for wizard re-test

Deletes (in order):
  1. Application/cluster-addons-bootstrap   (namespace argocd, cascade=foreground)
  2. AppProject/cluster-addons              (namespace argocd)
  3. ApplicationSets labelled
       app.kubernetes.io/managed-by=cluster-addons-bootstrap
     in any namespace (defensive — finalizer should have caught these).

Use this between wizard test runs when you've wiped Sharko config + repo
state but the kind cluster is still healthy. \`down\` is the nuclear
alternative — tears down the whole kind cluster.

Idempotent: every kubectl op is --ignore-not-found, so re-running on a
clean cluster is a no-op.

Flags:
  -y|--yes      skip confirmation prompt
  -h|--help     this message

Usage: ./scripts/sharko-dev.sh argocd-reset [-y|--yes]
EOF
                return 0
                ;;
            -y|--yes) yes_flag=1 ;;
            *)
                log_fail "unknown flag: $arg"
                echo "       Try: ./scripts/sharko-dev.sh argocd-reset --help" >&2
                return 1
                ;;
        esac
    done

    log_info "This deletes the ArgoCD bootstrap state (cluster-addons-bootstrap"
    log_info "Application + cluster-addons AppProject + any AppSets it created)."
    confirm_or_abort "$yes_flag" "Proceed?" || return 0

    ensure_kind_kubeconfig || return 1

    # 1. Delete the root Application with cascade=foreground so the
    #    resources-finalizer fully cleans up before we move on. The 60s
    #    timeout is generous — finalizer cleanup of child AppSets is
    #    usually well under 10s on a kind cluster.
    log_info "deleting Application/cluster-addons-bootstrap (cascade=foreground)"
    if ! kctl -n argocd delete application cluster-addons-bootstrap \
            --cascade=foreground --ignore-not-found --timeout=60s; then
        log_warn "Application delete returned non-zero (may be a slow finalizer)"
    fi

    # 2. Delete the AppProject. Has no finalizer; should be instant.
    log_info "deleting AppProject/cluster-addons"
    if ! kctl -n argocd delete appproject cluster-addons --ignore-not-found; then
        log_warn "AppProject delete returned non-zero"
    fi

    # 3. Sweep any orphaned ApplicationSets the bootstrap created. Should
    #    be empty after step 1's finalizer ran, but covers the edge case
    #    where the finalizer was bypassed (--cascade=orphan run elsewhere,
    #    manual kubectl edit, etc.).
    log_info "sweeping ApplicationSets labelled managed-by=cluster-addons-bootstrap"
    if ! kctl delete applicationset --all-namespaces \
            -l app.kubernetes.io/managed-by=cluster-addons-bootstrap \
            --ignore-not-found; then
        log_warn "ApplicationSet sweep returned non-zero"
    fi

    log_ok "ArgoCD bootstrap state cleared. Wizard step 4 will succeed on next init."
    return 0
}

# =====================================================================
# Subcommand: do_kind_target (V125-3.12)
# Spin up N kind clusters as Sharko-managed-cluster targets, generate a
# serviceaccount + non-expiring SA token secret + Docker-network-internal kubeconfig
# per cluster, and write each kubeconfig to ./.local/kubeconfigs/ (gitignored)
# ready to paste into the wizard's V125-1.1 kubeconfig form.
#
# Three actions: create (default 1, max 5), delete, list. All scoped by
# --prefix (default sharko-target).
# =====================================================================
do_kind_target() {
    local action="${1:-}"
    if [ -z "$action" ]; then
        log_fail "kind-target requires an action: create | delete | list"
        echo "       Try: ./scripts/sharko-dev.sh kind-target --help" >&2
        return 1
    fi

    case "$action" in
        -h|--help)
            cat <<EOF
sharko-dev.sh kind-target — manage kind clusters as Sharko-managed targets (V125-3.12)

Wraps the multi-step flow for creating kind clusters that Sharko can
register as managed targets via V125-1.1's kubeconfig path. Each target
gets a serviceaccount, ClusterRoleBinding, a non-expiring token secret, and a
kubeconfig file with the Docker-network-internal API server URL so the
in-cluster sharko + argocd controllers can reach the target's API server
over the kind Docker bridge.

Usage:
  ./scripts/sharko-dev.sh kind-target create [count] [--prefix NAME]
  ./scripts/sharko-dev.sh kind-target delete [--prefix NAME]
  ./scripts/sharko-dev.sh kind-target list   [--prefix NAME]
  ./scripts/sharko-dev.sh kind-target --help

Defaults:
  count    1 (max 5)
  --prefix sharko-target  (clusters: sharko-target-1, sharko-target-2, ...)

Files:
  ./.local/kubeconfigs/<name>.kubeconfig.yaml   (mode 0600, gitignored)

Notes:
  The token does not expire — safe for throwaway LOCAL DEV kind clusters
  (do NOT use this pattern for real clusters). Re-run 'kind-target create'
  only when you need fresh kubeconfig files (e.g. Docker reassigned
  container IPs) or to upgrade targets created before this change (their
  old 24h tokens may have expired; the SA + binding already exist, the
  new secret mechanism takes over in place). Idempotent — existing
  clusters are reused.
  Requires the main 'sharko-e2e' kind cluster to exist first (run 'up')
  so the shared 'kind' Docker network is present.
EOF
            return 0
            ;;
        create|delete|list)
            ;;
        *)
            log_fail "unknown kind-target action: $action"
            echo "       Valid actions: create | delete | list" >&2
            echo "       Try: ./scripts/sharko-dev.sh kind-target --help" >&2
            return 1
            ;;
    esac
    shift  # consume action

    # ---- parse remaining args ----
    local prefix="sharko-target"
    local count=""
    local arg
    while [ $# -gt 0 ]; do
        arg="$1"
        case "$arg" in
            --prefix)
                shift
                if [ -z "${1:-}" ]; then
                    log_fail "--prefix requires a name argument"
                    return 1
                fi
                prefix="$1"
                ;;
            -h|--help)
                # Defer to top-level help — same content.
                do_kind_target --help
                return 0
                ;;
            -*)
                log_fail "unknown flag: $arg"
                echo "       Try: ./scripts/sharko-dev.sh kind-target --help" >&2
                return 1
                ;;
            *)
                # Positional — only 'create' accepts a count.
                if [ "$action" = "create" ] && [ -z "$count" ]; then
                    count="$arg"
                else
                    log_fail "unexpected positional argument: $arg"
                    return 1
                fi
                ;;
        esac
        shift
    done

    case "$action" in
        create)
            # Default + range check on count.
            if [ -z "$count" ]; then
                count=1
            fi
            if ! printf '%s' "$count" | grep -qxE '[0-9]+'; then
                log_fail "count must be a positive integer (got: $count)"
                return 1
            fi
            if [ "$count" -lt 1 ]; then
                log_fail "count must be >= 1 (got: $count)"
                return 1
            fi
            if [ "$count" -gt 5 ]; then
                log_fail "count must be <= 5 (got: $count) — refusing to spin up that many kind clusters"
                echo "       (Maintainer guard. Edit the script if you really mean it.)" >&2
                return 1
            fi
            _kind_target_create "$prefix" "$count"
            return $?
            ;;
        delete)
            _kind_target_delete "$prefix"
            return $?
            ;;
        list)
            _kind_target_list "$prefix"
            return $?
            ;;
    esac
}

# Internal: create N kind clusters as Sharko-managed targets.
_kind_target_create() {
    local prefix="$1"
    local count="$2"

    local kc_dir="${REPO_ROOT}/.local/kubeconfigs"
    mkdir -p "$kc_dir"

    # Snapshot existing kind clusters once (avoid re-shelling per loop iter).
    local existing
    existing=$(kind get clusters 2>/dev/null || true)

    local i
    local name
    local kc_path
    local results=()
    for i in $(seq 1 "$count"); do
        name="${prefix}-${i}"
        kc_path="${kc_dir}/${name}.kubeconfig.yaml"

        # ---- 1. Skip cluster create if it already exists (idempotent) ----
        if printf '%s\n' "$existing" | grep -qx "$name"; then
            log_info "target ${name} already exists, regenerating kubeconfig..."
        else
            # ---- 2. Create cluster ----
            log_info "creating kind cluster ${name}"
            if ! kind create cluster --name "$name" --wait 60s; then
                local rc=$?
                log_fail "kind create cluster --name ${name} failed (rc=${rc})"
                return 1
            fi
        fi

        # ---- 3. Verify Docker network membership ----
        # The 'kind' Docker network is created by the first kind cluster on the
        # host (typically sharko-e2e via 'up'). All later clusters land on it
        # automatically so in-cluster pods can reach each other by IP.
        local on_network
        on_network=$(docker network inspect kind \
            --format '{{range .Containers}}{{.Name}} {{end}}' 2>/dev/null || true)
        if ! printf '%s' "$on_network" | grep -q "${name}-control-plane"; then
            log_fail "target cluster ${name} is not on the 'kind' Docker network — did you create sharko-e2e first via './scripts/sharko-dev.sh up'?"
            return 1
        fi

        local ctx="kind-${name}"

        # ---- 4. Create / re-apply serviceaccount + ClusterRoleBinding ----
        # Pipe through 'kubectl apply -f -' so it's idempotent across reruns.
        if ! kubectl --context "$ctx" -n default create serviceaccount sharko-target-sa \
                --dry-run=client -o yaml | \
                kubectl --context "$ctx" apply -f - >/dev/null; then
            log_fail "failed to apply serviceaccount on ${name}"
            return 1
        fi
        if ! kubectl --context "$ctx" create clusterrolebinding sharko-target-sa-admin \
                --clusterrole=cluster-admin \
                --serviceaccount=default:sharko-target-sa \
                --dry-run=client -o yaml | \
                kubectl --context "$ctx" apply -f - >/dev/null; then
            log_fail "failed to apply clusterrolebinding on ${name}"
            return 1
        fi

        # ---- 5. Ensure non-expiring SA token secret + extract token ----
        # Uses the legacy kubernetes.io/service-account-token Secret type, which
        # the token controller populates with a JWT that has no exp claim — the
        # token stays valid as long as the Secret and SA exist. This is still
        # fully supported in all current Kubernetes when created explicitly.
        # Appropriate for throwaway LOCAL DEV kind clusters only.
        if ! kubectl --context "$ctx" -n default apply -f - >/dev/null <<EOF
apiVersion: v1
kind: Secret
metadata:
  name: sharko-target-sa-token
  namespace: default
  annotations:
    kubernetes.io/service-account.name: sharko-target-sa
type: kubernetes.io/service-account-token
EOF
        then
            log_fail "failed to apply SA token secret on ${name}"
            return 1
        fi
        # Wait for the token controller to populate data.token (up to ~15s).
        local token=""
        local _attempts=0
        while [ "$_attempts" -lt 15 ]; do
            local raw
            raw=$(kubectl --context "$ctx" -n default get secret sharko-target-sa-token \
                -o jsonpath='{.data.token}' 2>/dev/null || true)
            if [ -n "$raw" ]; then
                token=$(printf '%s' "$raw" | base64 -d)
                break
            fi
            _attempts=$((_attempts + 1))
            sleep 1
        done
        if [ -z "$token" ]; then
            log_fail "SA token secret on ${name} was never populated by the token controller — re-run 'kind-target create' to retry"
            return 1
        fi

        # ---- 6. Get Docker-network-internal API server URL ----
        # This is the critical bit: Sharko + ArgoCD controllers run inside the
        # sharko-e2e kind cluster and reach the target via the shared 'kind'
        # bridge. 127.0.0.1:<random> from `kubectl config view` would only work
        # from the host, not from inside another container.
        local server_ip
        server_ip=$(docker inspect "${name}-control-plane" \
            --format '{{ .NetworkSettings.Networks.kind.IPAddress }}' 2>/dev/null || true)
        if [ -z "$server_ip" ]; then
            log_fail "could not extract Docker-network IP for ${name}; is the cluster running?"
            return 1
        fi
        local server="https://${server_ip}:6443"

        # ---- 7. Get CA cert (raw, in-cluster form) ----
        local ca
        ca=$(kubectl --context "$ctx" config view --raw --minify \
            -o jsonpath='{.clusters[0].cluster.certificate-authority-data}' 2>/dev/null || true)
        if [ -z "$ca" ]; then
            log_fail "failed to extract certificate-authority-data for ${name}"
            return 1
        fi

        # ---- 8 + 9. Build kubeconfig + write to file (mode 0600) ----
        cat > "$kc_path" <<EOF
apiVersion: v1
kind: Config
current-context: ${name}
clusters:
- name: ${name}
  cluster:
    server: ${server}
    certificate-authority-data: ${ca}
contexts:
- name: ${name}
  context:
    cluster: ${name}
    user: ${name}
users:
- name: ${name}
  user:
    token: ${token}
EOF
        chmod 600 "$kc_path"

        # ---- 10. Per-cluster confirmation ----
        log_ok "${name} → ./.local/kubeconfigs/${name}.kubeconfig.yaml"
        results+=("${name}|./.local/kubeconfigs/${name}.kubeconfig.yaml")
    done

    # ---- Summary ----
    echo
    echo "Created/refreshed ${count} kind targets:"
    local entry
    for entry in "${results[@]}"; do
        local n="${entry%%|*}"
        local p="${entry##*|}"
        printf '  %-20s %s\n' "$n" "$p"
    done
    echo
    echo "Open the wizard → Register Cluster → Provider: Generic K8s (kubeconfig)"
    echo "Paste the contents of any of the files above into the kubeconfig textarea."
    echo
    echo "Tokens do not expire (non-expiring SA secret — LOCAL DEV only, not for real clusters)."
    echo "Re-run \`kind-target create\` only when Docker reassigns container IPs or to upgrade"
    echo "targets created before this change (old 24h tokens may have expired; the new secret"
    echo "mechanism takes over in place without recreating clusters)."
    return 0
}

# Internal: delete all kind clusters matching the prefix + their kubeconfig files.
_kind_target_delete() {
    local prefix="$1"
    local kc_dir="${REPO_ROOT}/.local/kubeconfigs"

    local clusters
    clusters=$(kind get clusters 2>/dev/null | grep "^${prefix}-" || true)
    if [ -z "$clusters" ]; then
        echo "No kind targets matching prefix '${prefix}' found."
        return 0
    fi

    local c
    for c in $clusters; do
        if ! kind delete cluster --name "$c"; then
            log_warn "kind delete cluster --name ${c} returned non-zero"
        fi
        rm -f "${kc_dir}/${c}.kubeconfig.yaml"
        log_ok "deleted ${c} + kubeconfig file"
    done
    return 0
}

# Internal: list kind clusters matching the prefix and their kubeconfig file
# state (present / missing).
_kind_target_list() {
    local prefix="$1"
    local kc_dir="${REPO_ROOT}/.local/kubeconfigs"

    local clusters
    clusters=$(kind get clusters 2>/dev/null | grep "^${prefix}-" || true)
    if [ -z "$clusters" ]; then
        echo "No kind targets matching prefix '${prefix}' found."
        return 0
    fi

    echo "Kind targets:"
    local c
    local kc
    for c in $clusters; do
        kc="${kc_dir}/${c}.kubeconfig.yaml"
        if [ -f "$kc" ]; then
            printf '  %-20s %s\n' "$c" "./.local/kubeconfigs/${c}.kubeconfig.yaml"
        else
            printf '  %-20s %s\n' "$c" "(no kubeconfig file — run 'kind-target create' to generate)"
        fi
    done
    return 0
}

# =====================================================================
# usage / help
# =====================================================================
usage() {
    cat <<EOF
${BOLD}Sharko maintainer dev-loop tool${RESET}

Usage: ./scripts/sharko-dev.sh <subcommand> [flags]

${BOLD}Lifecycle${RESET} (use 'ready' for one-command end-to-end)
  ready         ${BOLD}PRIMARY ENTRY${RESET} — bring env to ready state + print all credentials
  up            (low-level) Create kind cluster + install ArgoCD + Sharko
  install       (low-level) Install Sharko on existing kind cluster (build, load, helm install)
  rebuild       Rebuild Sharko after a code change (existing install required)
  upgrade       Upgrade Sharko to a published OCI chart version (validates real release path)
  reset         Cleanup helm release + secrets (preserves kind cluster + ArgoCD)
  down          Full teardown (deletes kind cluster)

${BOLD}Credentials${RESET}
  creds         Get current admin password (smart fallback chain)
  login         Login + extract bearer token
  rotate        Rotate admin password (also verifies V124-7 secret rotation)
  argocd-token  Generate ArgoCD account token (for wizard step 3)

${BOLD}Operations${RESET}
  port-forward / pf    Restart Sharko + ArgoCD port-forwards (--sharko / --argocd to scope)
  smoke         Run smoke tests (auto-extracts creds if missing)
  status        Show current env state (cluster, Sharko, creds, token)
  argocd-reset  Wipe ArgoCD bootstrap state (Application + AppProject + AppSets) for wizard re-test
  kind-target   Create/list/delete N kind clusters as Sharko-managed targets (kubeconfig files in ./.local/)

${BOLD}Help${RESET}
  help          this message
  <subcmd> --help    per-subcommand help

${BOLD}Sourcing model${RESET} — avoid \`source\`. Use eval-via-pipe:

  eval "\$(./scripts/sharko-dev.sh login --export)"
  # exports ADMIN_PW and TOKEN into your shell, no set-e leak risk

${BOLD}Configuration${RESET} (env vars; defaults shown)
  KIND_CLUSTER_NAME    ${KIND_CLUSTER_NAME}
  SHARKO_NAMESPACE     ${SHARKO_NAMESPACE}
  SHARKO_LOCAL_PORT    ${SHARKO_LOCAL_PORT}
  IMAGE_TAG            ${IMAGE_TAG}
  SHARKO_DEV_PW_CACHE  ${SHARKO_DEV_PW_CACHE}
EOF
}

# =====================================================================
# Dispatcher
# =====================================================================
main() {
    local cmd="${1:-help}"
    case "$cmd" in
        up|install|rebuild|reset|creds|login|rotate|smoke|status|down|ready|upgrade)
            shift
            preflight_tools || return 1
            "do_${cmd}" "$@"
            return $?
            ;;
        argocd-token)
            shift
            preflight_tools || return 1
            do_argocd_token "$@"
            return $?
            ;;
        argocd-reset)
            shift
            preflight_tools || return 1
            do_argocd_reset "$@"
            return $?
            ;;
        port-forward|pf)
            shift
            preflight_tools || return 1
            do_port_forward "$@"
            return $?
            ;;
        kind-target)
            shift
            preflight_tools || return 1
            do_kind_target "$@"
            return $?
            ;;
        help|--help|-h|"")
            usage
            return 0
            ;;
        *)
            log_fail "unknown subcommand: $cmd"
            echo >&2
            usage >&2
            return 1
            ;;
    esac
}

main "$@"
