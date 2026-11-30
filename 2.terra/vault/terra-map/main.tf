terraform {
  # State in a Secret of this namespace (tfstate-default-vault), locked by a
  # Lease, instead of a file on a local-path volume: nothing to lose with the
  # volume, and it travels with etcd. The Job's ServiceAccount gets the rights
  # in rbac.yaml.
  backend "kubernetes" {
    secret_suffix     = "vault"
    namespace         = "vault"
    in_cluster_config = true
  }

  required_providers {
    vault = {
      source  = "hashicorp/vault"
      version = "5.13.0"
    }
    # Drives the PKI intermediate rotation clock in pki.tf. Vault does not
    # rotate issuers on its own -- it only refuses to issue leaves that would
    # outlive one -- so the schedule has to come from somewhere, and this is
    # the piece that gives terraform a reason to re-sign.
    time = {
      source  = "hashicorp/time"
      version = "~> 0.14"
    }
    # Hashes the angos scanner's pull password: the registry stores that
    # credential as an argon2id hash while the scanner presents it in clear, so
    # angos.tf has to write both. It is the only provider here that is not
    # hashicorp-published, and it is a v0.0.1 with no track record, so it is
    # pinned exactly rather than with a range: a version it gains is a version
    # someone reads first.
    password = {
      source  = "Endevops/password"
      version = "0.0.1"
    }
    # The generated passwords and tokens. Pinned exactly: a provider that
    # changes how it reads its own state could regenerate every one of them.
    random = {
      source  = "hashicorp/random"
      version = "3.9.1"
    }
  }
}

locals {
  token_vault = file("/var/run/secrets/kubernetes.io/serviceaccount/token")
}

data "vault_auth_backend" "kubernetes" {
  path = "kubernetes"
}


# Logs in as the Job's own ServiceAccount, on the `terraform` role that
# bank-vaults lays down with its policy (2.argo/helm/vault/sub, externalConfig):
# a one-hour token the audit device can name, where this used to read the root
# token from the unseal Secret.
provider "vault" {
  address          = "https://openbao.vault:8200"
  ca_cert_file     = "/etc/ssl/vault/ca.crt"
  skip_child_token = "true"
  auth_login_jwt {
    role  = "terraform"
    jwt   = local.token_vault
    mount = "kubernetes"
  }
}
