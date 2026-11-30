resource "vault_policy" "s3_policy" {
  name = "s3_policy"

  policy = <<EOT
path "${vault_mount.main-vault.path}/data/{{identity.entity.aliases.${data.vault_auth_backend.kubernetes.accessor}.metadata.service_account_namespace}}/*" {
  capabilities = ["read","list"]
}
path "${vault_mount.main-vault.path}/data/+/s3" {
  capabilities = ["read", "list"]
}
path "${vault_mount.main-vault.path}/data/+/backup" {
  capabilities = ["read", "list"]
}
EOT
}

resource "vault_kubernetes_auth_backend_role" "s3_policy" {
  role_name                        = "s3"
  bound_service_account_names      = ["default", "authentik-weebo-authentik"]
  bound_service_account_namespaces = ["s3"]
  token_ttl                        = 3600
  token_policies                   = [vault_policy.s3_policy.name]
}

resource "random_string" "batlehub-accessKey" {
  length  = 42
  special = false
}

resource "random_string" "batlehub-secretKey" {
  length  = 42
  special = false
}

resource "vault_kv_secret_v2" "batlehub-s3" {
  mount = "mv"
  name  = "batlehub/s3"
  data_json = jsonencode(
    {
      accesskey = random_string.batlehub-accessKey.result
      secretkey = random_string.batlehub-secretKey.result
    }
  )
}

resource "random_string" "angos-accessKey" {
  length  = 42
  special = false
}

resource "random_string" "angos-secretKey" {
  length  = 42
  special = false
}

resource "vault_kv_secret_v2" "angos-s3" {
  mount = "mv"
  name  = "angos/s3"
  data_json = jsonencode(
    {
      accesskey = random_string.angos-accessKey.result
      secretkey = random_string.angos-secretKey.result
    }
  )
}

resource "random_string" "forgejo-accessKey" {
  length  = 42
  special = false
}

resource "random_string" "forgejo-secretKey" {
  length  = 42
  special = false
}

resource "vault_kv_secret_v2" "forgejo-s3" {
  mount = "mv"
  name  = "forgejo/s3"
  data_json = jsonencode(
    {
      accesskey = random_string.forgejo-accessKey.result
      secretkey = random_string.forgejo-secretKey.result
    }
  )
}

# Les sauvegardes des bases CNPG (weebo-base.cnpgBackup) : bucket, user et
# policy `<app>-backup` de 2.argo/helm/database/sub (s3.mainInstance.creds,
# entree `vaultKey`). La clef vit sous mv/<namespace>/backup : c'est le seul
# endroit que le namespace de l'application sait lire (mv_reader_policy).
locals {
  backup_buckets = {
    forgejo  = "forgejo"
    batlehub = "batlehub"
    auth     = "authentik"
    mail     = "mail"
  }
}

resource "random_string" "backup-accessKey" {
  for_each = local.backup_buckets
  length   = 42
  special  = false
}

resource "random_string" "backup-secretKey" {
  for_each = local.backup_buckets
  length   = 42
  special  = false
}

resource "vault_kv_secret_v2" "backup-s3" {
  for_each = local.backup_buckets
  mount    = "mv"
  name     = "${each.key}/backup"
  data_json = jsonencode(
    {
      accesskey = random_string.backup-accessKey[each.key].result
      secretkey = random_string.backup-secretKey[each.key].result
    }
  )
}

resource "random_string" "main-accessKey" {
  length  = 42
  special = false
}

resource "random_string" "main-secretKey" {
  length  = 42
  special = false
}

resource "vault_kv_secret_v2" "main-s3" {
  mount = "mv"
  name  = "s3/s3"
  data_json = jsonencode(
    {
      accesskey = random_string.main-accessKey.result
      secretkey = random_string.main-secretKey.result
    }
  )
}
# Le BlobStore S3 de Stalwart (2.argo/helm/mail) : bucket, user et policy
# `mail` de l'entree `- name: mail` de 2.argo/helm/database/sub
# (s3.mainInstance.creds), lue par le tenant ET par le StatefulSet stalwart.
resource "random_string" "mail-accessKey" {
  length  = 42
  special = false
}

resource "random_string" "mail-secretKey" {
  length  = 42
  special = false
}

resource "vault_kv_secret_v2" "mail-s3" {
  mount = "mv"
  name  = "mail/s3"
  data_json = jsonencode(
    {
      accesskey = random_string.mail-accessKey.result
      secretkey = random_string.mail-secretKey.result
    }
  )
}
