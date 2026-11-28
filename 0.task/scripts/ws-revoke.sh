#!/usr/bin/env bash
# Révocation des accès d'un utilisateur de workspace (runbook
# quarantaine-workspace, étape 2). Appelé par `task ws:quarantine REVOKE=1`,
# ou seul :
#
#   task ws:revoke NS=dev-ws-alice                 # sessions, jetons, token Forgejo du workspace, PAT
#   BLOCK=1 task ws:revoke NS=dev-ws-alice         # ... et dit comment bloquer le compte (git)
#   HONEYTOKEN=1 task ws:revoke NS=dev-ws-alice    # ... et refait le token leurre
#
# Décisions du 28/11 : les droits Kubernetes ne sont pas touchés (la
# quarantaine coupe le réseau du workspace) ; seul le token Forgejo du
# workspace est révoqué, pas les tokens personnels ; le blocage du compte est
# une option.
#
# Ce qui reste valable : les JWT déjà émis, que leurs destinataires valident
# sans rappeler Authentik. Le token du kubeconfig (che-cluster) vit 10 h,
# angos et batlehub 12 h, une session Argo CD 8 h. Supprimer les refresh
# tokens empêche seulement d'en obtenir de nouveaux.
set -euo pipefail

ROOT=$(cd -- "$(dirname -- "$0")/../.." && pwd)
export KUBECONFIG=${KUBECONFIG:-$ROOT/0.config/kubeconfig.yaml}
NS=${NS:?NS=dev-ws-<user>}
ACCOUNT=${ACCOUNT:-${NS#dev-ws-}}
k() { kubectl "$@"; }
# Spliced into the Python below: a Kubernetes/Authentik name and nothing else.
[[ $ACCOUNT =~ ^[a-z0-9]([a-z0-9.-]*[a-z0-9])?$ ]] || { echo "compte invalide : $ACCOUNT" >&2; exit 2; }

echo "## Authentik : $ACCOUNT"
W=$(k -n auth get pod -o name | grep worker | head -1)
k -n auth exec "$W" -c worker -- /vault/vault-env ak shell -c "
import sys
from authentik.core.models import User, AuthenticatedSession, Token
from authentik.providers.oauth2.models import AccessToken, RefreshToken
name = '$ACCOUNT'
u = User.objects.filter(username=name).first()
if u is None:
    print('compte introuvable :', name); sys.exit(0)
print('sessions supprimées :', AuthenticatedSession.objects.filter(user=u).delete()[0])
print('jetons d API supprimés :', Token.objects.filter(user=u).delete()[0])
print('refresh tokens OAuth2 supprimés :', RefreshToken.objects.filter(user=u).delete()[0])
print('access tokens OAuth2 oubliés :', AccessToken.objects.filter(user=u).delete()[0])
" 2>&1 | grep -v -E '^(\{|time=|###|[0-9]+ objects imported|$)' || true

echo "## Forgejo : token du workspace"
if k -n "$NS" get forgejoaccesstoken che-workspace >/dev/null 2>&1; then
  # Its finalizer revokes the token; Argo CD (selfHeal) recreates the CR,
  # which issues a new one (Secret and OpenBao users/<user>/forgejo-token).
  k -n "$NS" delete forgejoaccesstoken che-workspace --wait=true
  echo "révoqué ; Argo CD le recrée avec un nouveau token"
else
  echo "aucun ForgejoAccessToken che-workspace dans $NS"
fi

echo "## PAT et credentials git du namespace"
pats=$(k -n "$NS" get secret -l controller.devfile.io/scm-personal-access-token=true -o name)
creds=$(k -n "$NS" get secret -l controller.devfile.io/git-credential=true -o name)
for s in $pats $creds; do
  host=$(k -n "$NS" get "$s" -o jsonpath='{.metadata.annotations.che\.eclipse\.org/scm-url}' 2>/dev/null || true)
  k -n "$NS" delete "$s" >/dev/null
  echo "supprimé $s ${host:+($host)} : À RÉVOQUER CHEZ LE FOURNISSEUR"
done
[ -n "$pats$creds" ] || echo "aucun"

if [ -n "${BLOCK:-}" ]; then
  # Not done here: the Authentik operator reapplies is_active from the
  # AuthentikUser CR within seconds, and Argo CD (selfHeal) reverts a patched
  # CR. Git is the only lasting switch (tested 28/11).
  echo "## Bloquer le compte : par git, rien d'autre ne tient"
  echo "- 2.argo/helm/auth/sub/values.yaml, identity.users.items, entrée $ACCOUNT : isActive: false"
  echo "- commit sur develop, push, synchroniser auth-app (runbook depart-utilisateur, 1.1)"
fi

if [ -n "${HONEYTOKEN:-}" ]; then
  echo "## Honeytoken"
  k -n forgejo delete forgejoaccesstoken honeytoken --ignore-not-found --wait=true
  echo "token leurre révoqué ; Argo CD le recrée, External Secrets le redistribue (refresh 1 h)"
fi

cat <<EOF
## Reste valable jusqu'à expiration (aucun rappel à Authentik)
- token du kubeconfig (che-cluster) : jusqu'à 10 h ; le workspace isolé ne joint pas l'API
- angos, batlehub : jusqu'à 12 h ; session Argo CD : jusqu'à 8 h ; kube-admin : 1 h
- tokens Forgejo personnels : non touchés (Paramètres → Applications)
EOF
