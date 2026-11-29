# Le portail weebo-portail (RFC 0007 §6.4, 2.argo/helm/portal) et son client
# Dex `portal` (2.argo/helm/auth/main, templates/dex/dex.yaml).
#
# Dex ne lit dans Vault que mv/dex/* (role `auth-read`, policy templatee sur le
# namespace) : le secret du client est donc ecrit a DEUX chemins, mv/dex/portal
# pour Dex, mv/portal/oidc pour l'ExternalSecret du portail. Une seule valeur,
# les deux ne divergent jamais. `special = false` : elle passe par une variable
# d'environnement de Dex et un fichier monte.
#
# Le namespace `portal` est dans `auth-read` (auth-base.tf) : il lit mv/portal/*
# et rien d'autre.
resource "random_password" "portal-oidc" {
  length  = 48
  special = false
}

resource "vault_kv_secret_v2" "dex-portal" {
  mount = "mv"
  name  = "dex/portal"
  data_json = jsonencode(
    {
      client_secret = random_password.portal-oidc.result
    }
  )
}

resource "vault_kv_secret_v2" "portal-oidc" {
  mount = "mv"
  name  = "portal/oidc"
  data_json = jsonencode(
    {
      client_secret = random_password.portal-oidc.result
    }
  )
}

# La cle de session du portail (secret `portal-session`, cle `key`) : 64 octets
# au moins, exiges par le portail. 96 caracteres ASCII = 96 octets.
resource "random_password" "portal-session" {
  length  = 96
  special = false
}

resource "vault_kv_secret_v2" "portal-session" {
  mount = "mv"
  name  = "portal/session"
  data_json = jsonencode(
    {
      key = random_password.portal-session.result
    }
  )
}
