resource "vault_mount" "main-vault" {
  path        = "mv"
  type        = "kv"
  options     = { version = "2" }
  description = "main vault"
}

resource "vault_kv_secret_backend_v2" "example" {
  mount = vault_mount.main-vault.path
}

resource "vault_policy" "mv_policy" {
  name = "mv_policy"

  policy = <<EOT
path "${vault_mount.main-vault.path}/*" {
  capabilities = ["create", "read", "update", "delete", "list"]
}
path "sys/auth/*" { capabilities = ["create", "update", "delete", "sudo"] }
path "sys/auth" { capabilities = ["read", "list"] }
path "sys/policies/acl/*" { capabilities = ["create", "update", "delete", "sudo"] }
path "sys/policies/acl" { capabilities = ["read", "list"] }
path "auth/token/create" { capabilities = ["create", "read", "list"] }
path "auth/token/lookup-self" { capabilities = ["read", "list", "create"] }
path "auth/token/renew-self" { capabilities = ["update", "read"] }
path "sys/mounts" { capabilities = ["read","list"] }
path "sys/mounts/*" { capabilities = ["read","list"] }
path "sys/mounts/auth/*" { capabilities = ["read", "list", "update"] }
path "auth/*" { capabilities = ["read","list", "update", "create", "delete", "sudo"] }
path "identity/*" { capabilities = ["read","list", "update", "create", "delete", "sudo"] }
EOT
}

resource "vault_policy" "mv_reader_policy" {
  name = "mv_reader_policy"

  policy = <<EOT
path "${vault_mount.main-vault.path}/data/{{identity.entity.aliases.${data.vault_auth_backend.kubernetes.accessor}.metadata.service_account_namespace}}/*" {
  capabilities = ["read","list"]
}
path "${vault_mount.main-vault.path}/data/{{identity.entity.aliases.${data.vault_auth_backend.kubernetes.accessor}.metadata.service_account_namespace}}/config" {
  capabilities = ["create", "read", "update", "delete", "list"]
}
path "${vault_mount.main-vault.path}/data/{{identity.entity.aliases.${data.vault_auth_backend.kubernetes.accessor}.metadata.service_account_namespace}}/sub" {
  capabilities = ["create", "read", "update", "delete", "list"]
}
path "${vault_mount.main-vault.path}/metadata/{{identity.entity.aliases.${data.vault_auth_backend.kubernetes.accessor}.metadata.service_account_namespace}}/sub" {
  capabilities = ["read","list"]
}
path "${vault_mount.main-vault.path}/data/{{identity.entity.aliases.${data.vault_auth_backend.kubernetes.accessor}.metadata.service_account_namespace}}/monitoring" {
  capabilities = ["read","list"]
}
path "${vault_mount.main-vault.path}/metadata/{{identity.entity.aliases.${data.vault_auth_backend.kubernetes.accessor}.metadata.service_account_namespace}}/monitoring" {
  capabilities = ["read","list"]
}
path "${vault_mount.main-vault.path}/data/{{identity.entity.aliases.${data.vault_auth_backend.kubernetes.accessor}.metadata.service_account_namespace}}/vpn-exit-node" {
  capabilities = ["read","list"]
}
path "${vault_mount.main-vault.path}/metadata/{{identity.entity.aliases.${data.vault_auth_backend.kubernetes.accessor}.metadata.service_account_namespace}}/vpn-exit-node" {
  capabilities = ["read","list"]
}

EOT
}

# mv_reader_policy is templated on the caller's namespace, so a workload in
# "obi" can only ever read mv/obi/*. That forced the ClickStack ingestion key to
# be duplicated into a per-namespace path. This policy is the escape hatch: a
# single shared, read-only path holding nothing but the ingestion key, so one
# ClusterSecretStore can fan it out to every telemetry producer.
resource "vault_policy" "otel_ingest_reader_policy" {
  name = "otel_ingest_reader_policy"

  policy = <<EOT
path "${vault_mount.main-vault.path}/data/monitoring/otel" {
  capabilities = ["read"]
}
path "${vault_mount.main-vault.path}/metadata/monitoring/otel" {
  capabilities = ["read","list"]
}
EOT
}

# Bound to the External Secrets controller itself rather than to the consuming
# workloads: a ClusterSecretStore authenticates as ESO, not as the namespace it
# writes the Secret into.
resource "vault_kubernetes_auth_backend_role" "otel-ingest" {
  role_name                        = "otel-ingest"
  bound_service_account_names      = ["external-secrets"]
  bound_service_account_namespaces = ["external-secrets"]
  token_ttl                        = 3600
  token_policies                   = [vault_policy.otel_ingest_reader_policy.name]
}

resource "vault_kubernetes_auth_backend_role" "auth-write" {
  role_name                        = "auth"
  bound_service_account_names      = ["authentik", "default", "authentik-weebo-authentik", "terra-job-authentik"]
  bound_service_account_namespaces = ["auth"]
  token_ttl                        = 3600
  token_policies                   = [vault_policy.mv_policy.name]
}

resource "vault_kubernetes_auth_backend_role" "auth-read" {
  role_name                        = "auth-read"
  bound_service_account_names      = ["authentik", "default", "vaultwarden-svc", "dex", "obi-opentelemetry-ebpf-instrumentation"]
  bound_service_account_namespaces = ["auth", "argocd", "dex", "netbird", "cert-manager", "monitoring", "obi", "angos", "batlehub", "forgejo", "eclipse-che", "weebo-si-hardening", "weebo-openbao", "portal"]
  token_ttl                        = 3600
  token_policies                   = [vault_policy.mv_reader_policy.name]
}
