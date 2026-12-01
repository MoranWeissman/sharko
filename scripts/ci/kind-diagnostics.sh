#!/usr/bin/env bash
# Saves what each kind cluster looked like when a CI job failed, so a failed
# ArgoCD wait can be told apart: slow node, slow image pull, or ArgoCD crash.
# Usage: scripts/ci/kind-diagnostics.sh <output-folder>
# Never reads Secrets or env. Every command may fail without stopping the rest.
set -u
out="${1:?usage: kind-diagnostics.sh <output-folder>}"
mkdir -p "$out"
kind get clusters > "$out/clusters.txt" 2>&1 || true
for c in $(kind get clusters 2>/dev/null); do
  d="$out/$c"
  mkdir -p "$d"
  k() { kubectl --context "kind-$c" "$@"; }
  k get nodes -o wide > "$d/nodes.txt" 2>&1 || true
  k describe nodes > "$d/nodes-describe.txt" 2>&1 || true
  k get pods -A -o wide > "$d/pods.txt" 2>&1 || true
  k get events -A --sort-by=.lastTimestamp > "$d/events.txt" 2>&1 || true
  k -n argocd describe pods > "$d/argocd-pods-describe.txt" 2>&1 || true
  for dep in argocd-server argocd-repo-server argocd-application-controller; do
    # argocd-application-controller is a StatefulSet in current ArgoCD and a
    # Deployment in old ones; try both.
    for kind_name in deploy statefulset; do
      k -n argocd logs "$kind_name/$dep" --all-containers --tail=300 > "$d/$dep.log" 2>&1 && break || true
    done
    for kind_name in deploy statefulset; do
      k -n argocd logs "$kind_name/$dep" --all-containers --previous --tail=300 > "$d/$dep.previous.log" 2>&1 && break || true
    done
  done
  kind export logs "$d/kind-export" --name "$c" > "$d/kind-export.txt" 2>&1 || true
done
exit 0
