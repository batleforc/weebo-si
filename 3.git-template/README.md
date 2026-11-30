# Modèles de dépôt

Chaque dossier est un modèle de dépôt Forgejo : `3.git-template/<nom>/`
devient le dépôt `weebo-templates/<nom>` sur `git.weebo.poc`, marqué comme
modèle. Le portail propose ces modèles dans l'offre « Créer un dépôt »
(weebo-portail RFC 0011).

- Le `CronJob` `template-sync` (`2.argo/helm/forgejo`) pousse le contenu de
  chaque dossier listé dans `operator.templates.names` vers son dépôt quand
  il a changé. Personne d'autre ne pousse sur leur `main`.
- Ajouter un modèle : créer le dossier, ajouter son nom à
  `operator.templates.names` (`2.argo/helm/forgejo/values.yaml`), à
  `forgejoRepositories.templates` (`2.argo/helm/catalog-teams/values.yaml`)
  et aux `values` du champ « Modèle » de l'offre (`2.argo/helm/portal`).
- Un modèle n'agit qu'à la création d'un dépôt : le changer ne touche pas les
  dépôts déjà créés.

Dans les fichiers listés par `.gitea/template`, Forgejo remplace des
variables à la création : `${REPO_NAME}`, `${REPO_OWNER}`,
`${REPO_DESCRIPTION}`, `${REPO_HTTPS_URL}`… et leurs variantes
(`${REPO_NAME_KEBAB}`, `_SNAKE`, `_LOWER`…).
