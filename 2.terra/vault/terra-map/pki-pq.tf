# Post-quantum twin of pki.tf: an ML-DSA-65 intermediate under the ML-DSA-87
# root bank-vaults generates in pki_pq (2.argo/helm/vault/sub, externalConfig).
# Its chain rides in the weebo.poc Bundle (pq_fullcert_chain below) before any
# certificate is issued from it, so services move to vault-pq-issuer
# (2.argo/helm/ingress/sub) one at a time, once their clients verify ML-DSA.
# Same rotation as pki.tf, see the comments there.

resource "vault_mount" "pki_pq_int" {
  path        = "pki_pq_int"
  type        = "pki"
  description = "Post-quantum (ML-DSA) intermediary pki cert"

  default_lease_ttl_seconds = 86400
  max_lease_ttl_seconds     = 157680000
}

resource "time_rotating" "pki_pq_intermediate" {
  rotation_days = 120
}

# A generic write rather than vault_pki_secret_backend_intermediate_cert_request:
# the hashicorp provider only accepts Vault Enterprise's "ml-dsa" key type,
# OpenBao spells it "mldsa" with the parameter set in key_bits.
resource "vault_generic_endpoint" "pki_pq_csr" {
  path           = "${vault_mount.pki_pq_int.path}/intermediate/generate/internal"
  disable_read   = true
  disable_delete = true
  write_fields   = ["csr"]
  data_json = jsonencode({
    common_name = "weebo.poc ML-DSA Intermediate Authority"
    key_type    = "mldsa"
    key_bits    = 65
  })

  lifecycle {
    replace_triggered_by = [time_rotating.pki_pq_intermediate]
  }
}

resource "vault_pki_secret_backend_root_sign_intermediate" "pq_intermediate" {
  backend     = "pki_pq"
  common_name = "weebo.poc ML-DSA Intermediate Authority"
  csr         = vault_generic_endpoint.pki_pq_csr.write_data["csr"]
  format      = "pem_bundle"
  ttl         = 15480000

  lifecycle {
    replace_triggered_by = [time_rotating.pki_pq_intermediate]
  }
}

resource "vault_pki_secret_backend_intermediate_set_signed" "pq_intermediate" {
  backend     = vault_mount.pki_pq_int.path
  certificate = vault_pki_secret_backend_root_sign_intermediate.pq_intermediate.certificate
}

resource "vault_pki_secret_backend_config_issuers" "pki_pq_int" {
  backend                       = vault_mount.pki_pq_int.path
  default                       = vault_pki_secret_backend_intermediate_set_signed.pq_intermediate.imported_issuers[0]
  default_follows_latest_issuer = true
}

resource "vault_pki_secret_backend_role" "pq_role" {
  backend    = vault_mount.pki_pq_int.path
  issuer_ref = "default"
  depends_on = [vault_pki_secret_backend_config_issuers.pki_pq_int]
  name       = "weebo-poc"
  ttl        = 86400
  max_ttl    = 2592000
  # cert-manager only generates RSA, ECDSA or Ed25519 keys: the chain is
  # ML-DSA, the leaf key follows once cert-manager can make one.
  key_type         = "any"
  allow_ip_sans    = true
  allowed_domains  = ["weebo.poc", "mail.svc.cluster.local"]
  allow_subdomains = true
  require_cn       = false
}
