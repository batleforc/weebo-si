---
title: "RFC 0009 — Le tableau de bord : mes workspaces, mes projets, mes CI"
description: "La page d'accueil du portail : l'état de ses workspaces Che avec ce que le dashboard Che ne montre pas, ce qu'il y a à faire sur ses projets, les CI en échec, et un diagnostic des pannes lu dans les logs avec le jeton de l'utilisateur"
rfc: 0009
status: Accepted
authors: [batleforc]
created: 2026-11-29
updated: 2026-11-29
decided: 2026-11-29
brick: github.com/batleforc/weebo-portail, 2.argo/helm/portal, weebo-si-hardening (prérequis)
supersedes: []
superseded-by: []
---

# RFC 0009 — Le tableau de bord : mes workspaces, mes projets, mes CI

**Acceptée le 2026-11-29, et transmise au dépôt `weebo-portail`**, qui en est
le propriétaire (décision Q6 de la RFC 0007). Le texte complet est là-bas :
[`docs/rfc/0009-tableau-de-bord.md`](https://github.com/batleforc/weebo-portail/blob/main/docs/rfc/0009-tableau-de-bord.md).

La page d'accueil du portail : ses workspaces Che avec ce que le dashboard Che ne montre pas, ce qu'il y a à faire sur ses projets, les CI en échec, et un diagnostic lu dans les logs avec le jeton de l'utilisateur.

Ce qui reste dans weebo-si pour cette RFC :

- le changement à demander à weebo-si-hardening : écrire sur le `DevWorkspace` les avertissements d'admission et ce qui est accordé ;
- la page du User Guide « Mon workspace ne démarre pas ».

Les règles qu'elle applique sont dans les [bonnes pratiques](/docs/platform).
