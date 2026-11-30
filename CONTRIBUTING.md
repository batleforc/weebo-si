# Contributing

Le dépôt est un lab tenu par une seule personne. Cette page décrit l'outillage tel qu'il est configuré dans le dépôt.

## Outils

Les outils sont déclarés dans `mise.toml` (kubectl, pulumi, task, talosctl, helm, cocogitto, gitleaks, fnox, terraform...).

```bash
mise install
```

## Secrets

`fnox.toml` déclare les secrets attendus en variables d'environnement (DNS, OVH, netbird, OIDC). Ils sont lus par `fnox` dans un Vault, avec une connexion OIDC (`vault login`). Aucun secret n'est dans le dépôt.

## Tâches

Les tâches sont dans `Taskfile.yml`, qui inclut `1.pulu-init/Taskfile.yaml`, `1.pulu-conf/Taskfile.yaml` et les fichiers de `0.task/`.

```bash
task --list
```

## Hooks git

```bash
task init
```

`task init` lance `cog install-hook -a -o`, qui installe les deux hooks définis dans `cog.toml` :

- `commit-msg` : `cog verify` refuse un message qui ne suit pas [Conventional Commits](https://www.conventionalcommits.org/) (`feat(portal): ...`, `fix(auth): ...`). `cog.toml` ne déclare aucun type en plus de ceux de cocogitto.
- `pre-commit` : `gitleaks` cherche des secrets dans ce qui est indexé. Si le commit touche `2.argo/`, `2.helm/` ou les scripts de génération, `task docs:netflow` redessine les flux réseau de la doc ; avec en plus `1.pulu-init/main.go`, `1.pulu-conf/main.go` ou `0.config/kubeconfig.oidc-template.yaml`, `task docs:authflow` redessine la chaîne d'authentification. Le résultat est ajouté au même commit.

Le changelog est écrit dans `CHANGELOG.md`.
