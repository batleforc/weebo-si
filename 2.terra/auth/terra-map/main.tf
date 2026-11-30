terraform {
  # State in a Secret of this namespace (tfstate-default-authentik), locked by a
  # Lease, instead of a file on a local-path volume: nothing to lose with the
  # volume, and it travels with etcd. The Job's ServiceAccount gets the rights
  # in rbac.yaml.
  backend "kubernetes" {
    secret_suffix     = "authentik"
    namespace         = "auth"
    in_cluster_config = true
  }

  required_providers {
    authentik = {
      source  = "goauthentik/authentik"
      version = "2026.8.2"
    }
    vault = {
      source  = "hashicorp/vault"
      version = "5.13.0"
    }
  }
}

locals {
  token_vault = file("/var/run/secrets/kubernetes.io/serviceaccount/token")
}

variable "authentik_url" {
  type        = string
  description = "The URL of the Authentik instance"
  default     = "https://auth.weebo.poc"
}

variable "authentik_token" {
  type        = string
  description = "The API token for Authentik"
  default     = "foo-bar"
}

variable "vault_addr" {
  type        = string
  description = "The address of the Vault instance"
  default     = "https://openbao.vault"
}

provider "authentik" {
  url   = var.authentik_url
  token = var.authentik_token
}

provider "vault" {
  address          = var.vault_addr
  ca_cert_file     = "/etc/ssl/vault/ca.crt"
  skip_child_token = "true"
  auth_login_jwt {
    role  = "auth"
    jwt   = local.token_vault
    mount = "kubernetes"
  }
}
