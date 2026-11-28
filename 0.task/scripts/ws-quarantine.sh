#!/usr/bin/env bash
# Quarantaine d'un workspace (runbook quarantaine-workspace) : coupe tout son
# réseau, garde ses preuves, l'arrête sur demande. Le PVC n'est jamais touché.
#
#   task ws:quarantine NS=dev-ws-alice DW=mon-workspace           # isole + preuves
#   STOP=1 task ws:quarantine NS=dev-ws-alice DW=mon-workspace    # ... puis arrête
#   REVOKE=1 task ws:quarantine NS=dev-ws-alice DW=mon-workspace  # ... et révoque (ws-revoke.sh)
#   task ws:release NS=dev-ws-alice DW=mon-workspace              # lève l'isolement
#
# Une CiliumClusterwideNetworkPolicy : le webhook weebo-si refuse à admin toute
# CNP dans un namespace de workspace. Deny l'emporte sur toutes les règles
# allow du workspace, dans les deux sens. `kubectl exec` passe par le kubelet,
# pas par le réseau du pod : la collecte des preuves marche pendant
# l'isolement. Preuves dans 0.config/quarantine/ (ignoré par git).
set -euo pipefail

ROOT=$(cd -- "$(dirname -- "$0")/../.." && pwd)
export KUBECONFIG=${KUBECONFIG:-$ROOT/0.config/kubeconfig.yaml}
ACTION=${1:?on|off}
NS=${NS:?NS=dev-ws-<user>}
DW=${DW:?DW=<devworkspace>}
k() { kubectl "$@"; }

DWID=$(k -n "$NS" get dw "$DW" -o jsonpath='{.status.devworkspaceId}')
[ -n "$DWID" ] || { echo "DevWorkspace $NS/$DW sans devworkspaceId" >&2; exit 1; }
POLICY=quarantine-$DWID

case "$ACTION" in
on)
  k apply -f - <<EOF
apiVersion: cilium.io/v2
kind: CiliumClusterwideNetworkPolicy
metadata:
  name: $POLICY
  labels:
    weebo.io/quarantine: "true"
  annotations:
    weebo.io/quarantine-target: "$NS/$DW"
spec:
  endpointSelector:
    matchLabels:
      k8s:io.kubernetes.pod.namespace: $NS
      controller.devfile.io/devworkspace_id: $DWID
  egressDeny:
    - toEntities: [all]
  ingressDeny:
    - fromEntities: [all]
EOF
  OUT=$ROOT/0.config/quarantine/$NS-$DW-$(date -u +%Y%m%dT%H%M%SZ)
  mkdir -p "$OUT"
  k -n "$NS" get dw "$DW" -o yaml >"$OUT/devworkspace.yaml"
  k -n "$NS" get pods,pvc,secrets,configmaps -o wide >"$OUT/namespace-objects.txt" 2>&1 || true
  k -n "$NS" get events --sort-by=.lastTimestamp >"$OUT/events.txt" 2>&1 || true
  for pod in $(k -n "$NS" get pods -l controller.devfile.io/devworkspace_id="$DWID" -o name); do
    p=${pod#pod/}
    k -n "$NS" get "$pod" -o yaml >"$OUT/$p.yaml"
    for c in $(k -n "$NS" get "$pod" -o jsonpath='{.spec.containers[*].name}'); do
      # What runs, what it holds open, what changed lately: before any stop.
      k -n "$NS" exec "$pod" -c "$c" -- sh -c '
        echo "## ps"; ps -eo pid,ppid,user,etime,args 2>/dev/null || ls /proc | grep -E "^[0-9]+$"
        echo "## connexions (/proc/net/tcp*)"; cat /proc/net/tcp /proc/net/tcp6 2>/dev/null
        echo "## fichiers modifiés depuis 24 h (home, /tmp, /projects)"
        find "$HOME" /tmp /projects -xdev -type f -mmin -1440 2>/dev/null | head -500
      ' >"$OUT/$p-$c.txt" 2>&1 </dev/null || true
      k -n "$NS" logs "$pod" -c "$c" --timestamps >"$OUT/$p-$c.log" 2>&1 || true
    done
  done
  echo "isolé : ccnp/$POLICY ; preuves : $OUT"
  # REVOKE=1: the user's sessions and tokens, after the evidence (BLOCK and
  # HONEYTOKEN pass through, see ws-revoke.sh).
  [ -z "${REVOKE:-}" ] || NS=$NS "$ROOT/0.task/scripts/ws-revoke.sh"
  if [ -n "${STOP:-}" ]; then
    k -n "$NS" patch dw "$DW" --type merge -p '{"spec":{"started":false}}' >/dev/null
    echo "workspace arrêté (PVC gardé) ; la quarantaine reste posée pour un redémarrage"
  fi
  ;;
off)
  k delete ccnp "$POLICY" --ignore-not-found
  echo "isolement levé pour $NS/$DW"
  ;;
*)
  echo "usage: $0 on|off" >&2
  exit 2
  ;;
esac
