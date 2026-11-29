---
title: "RFC 0008 — Catalogue étendu : interfaces, technologies, santé des projets et accès par onglet"
description: "L'opérateur de catalogue écrit pour chaque projet ses technologies, ses interfaces, l'état de sa CI et des contrôles de santé ; le portail les range en cinq onglets, et la team règle par le RBAC qui lit les onglets sensibles"
rfc: 0008
status: Accepted
authors: [batleforc]
created: 2026-11-28
updated: 2026-11-29
decided: 2026-11-29
brick: github.com/batleforc/weebo-portail, 2.argo/helm/portal
supersedes: []
superseded-by: []
---

# RFC 0008 — Catalogue étendu : interfaces, technologies, santé des projets et accès par onglet

**Acceptée le 2026-11-29, et transmise au dépôt `weebo-portail`**, qui en est
le propriétaire (décision Q6 de la RFC 0007). Le texte complet est là-bas :
[`docs/rfc/0008-catalogue-etendu-sante.md`](https://github.com/batleforc/weebo-portail/blob/main/docs/rfc/0008-catalogue-etendu-sante.md).

L'opérateur de catalogue écrit pour chaque projet ses technologies, ses interfaces, l'état de sa CI et des contrôles de santé ; le portail les range en cinq onglets, et la team règle par le RBAC qui lit les onglets sensibles.

Ce qui reste dans weebo-si pour cette RFC :

- deux permissions de plus sur la GitHub App de l'opérateur ;
- une règle de sortie FQDN vers la source de fin de vie ;
- le label `catalog.weebo.io/component` sur les `IngressRoute` des charts.

Les règles qu'elle applique sont dans les [bonnes pratiques](/docs/platform).
