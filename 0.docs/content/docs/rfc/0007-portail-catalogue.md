---
title: "RFC 0007 — Le portail de plateforme : un catalogue des briques et des projets"
description: "Un portail Rust + Vue sans aucun privilège, qui agit avec le jeton de l'utilisateur, et un opérateur de catalogue qui lit les briques et les forges et écrit le catalogue en objets Kubernetes, protégés par le RBAC"
rfc: 0007
status: Accepted
authors: [batleforc]
created: 2026-11-28
updated: 2026-11-29
decided: 2026-11-29
brick: github.com/batleforc/weebo-portail (nouveau), 2.argo/helm/portal (nouveau), 2.argo/helm/auth, 2.argo/app, Dex
supersedes: []
superseded-by: []
---

# RFC 0007 — Le portail de plateforme : un catalogue des briques et des projets

**Acceptée le 2026-11-29, et transmise au dépôt `weebo-portail`**, qui en est
le propriétaire (décision Q6 de la RFC 0007). Le texte complet est là-bas :
[`docs/rfc/0007-portail-catalogue.md`](https://github.com/batleforc/weebo-portail/blob/main/docs/rfc/0007-portail-catalogue.md).

Un portail Rust + Vue sans aucun privilège, qui lit le cluster avec le jeton de l'utilisateur connecté, et un opérateur de catalogue qui écrit le catalogue en objets Kubernetes (`Component`, `Resource`) protégés par le RBAC.

Ce qui reste dans weebo-si pour cette RFC :

- le chart `2.argo/helm/portal` et son Application ;
- le client Dex `portal` dans `2.argo/helm/auth/main/templates/dex/dex.yaml` ;
- les namespaces de team, leur dépôt de déclaration et leur `AppProject`, posés à la main tant que weebo-si-hardening ne les crée pas (sa RFC 0016) ;
- les labels `catalog.weebo.io/*` sur les Applications.

Les règles qu'elle applique sont dans les [bonnes pratiques](/docs/platform).
