# Weebo SI - L'env de dev Presque Parfait

![banner](./0.docs/public/banner.png)

Weebo SI est une plateforme de développement sur Kubernetes : un cluster Talos mono-nœud, sur un serveur dédié OVH, déployé par Pulumi puis par Argo CD.
C'est un lab personnel, tenu par une seule personne. Il est `presque` parfait car les choix d'aujourd'hui ne seront pas forcément ceux de demain.

## Composants

- Socle : Talos Linux, Cilium, Argo CD
- Secrets : OpenBao (opéré par bank-vaults) et External Secrets
- SSO : authentik et Dex
- Ingress et certificats : Traefik, cert-manager, trust-manager
- Stockage : Longhorn, local-path, RustFS (S3)
- Bases de données : CloudNativePG
- Registres : angos (OCI) et batlehub (packages)
- Forge : Forgejo
- IDE : Eclipse Che
- Portail : weebo-portail
- Observabilité : ClickStack (ClickHouse + HyperDX) et collecteurs OpenTelemetry
- Règles et durcissement : Kyverno, KubeArmor
- VPN : netbird
- Mail : un chart Stalwart existe (`2.argo/helm/mail`), il n'est pas activé

## Les trois couches

1. `1.pulu-init` : Pulumi installe Talos sur le serveur, puis Cilium.
2. `1.pulu-conf` : Pulumi installe Argo CD et crée l'application racine `main`.
3. `2.argo` : `main` rend `2.argo/app`, une app of apps qui déploie tout le reste. Les charts sont dans `2.argo/helm` et `2.helm`.

`2.terra` contient du Terraform (`vault`, `auth`) lancé dans le cluster par des Jobs PostSync d'Argo CD.

## Documentation

- La [doc vivante](https://batleforc.github.io/weebo-si/docs), écrite depuis `0.docs`.
- La [doc archivée des saisons 1 et 2](https://batleforc.github.io/weebo-si/v2/), figée et reconstruite depuis le tag `v2.0.0`.

## Participating

Please, before contributing, read the [CONTRIBUTING.md](CONTRIBUTING.md) file.

## Want to see the previous versions of the project ?

Vous pourrez retrouver l'état du repo à la fin de la saison 2 au tag [v2.0.0](https://github.com/batleforc/weebo-si/tree/v2.0.0).
