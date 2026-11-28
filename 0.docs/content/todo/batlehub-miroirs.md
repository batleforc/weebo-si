# BatleHub : miroirs encore manquants pour les workspaces

Relevé du 28/11/2026, pour en tirer les RFC BatleHub correspondantes.

Les workspaces Che de weebo-si ne résolvent aucun registre public : le profil réseau `weebo-net-base` ne laisse sortir que vers `*.pkg.weebo.poc` (BatleHub), `git` et `cde`. Tout ce qu'un outil télécharge doit donc passer par BatleHub. La configuration côté client est le travail de `batlehub-cli setup apply|env`, livrée dans l'image che-min-mise. La plateforme ne pose aucune variable de client, sauf `MISE_URL_REPLACEMENTS`, dont mise a besoin pour installer la CLI.

## Ce qui marche déjà (testé le 28/11 dans un workspace)

| Outil | Par | Résultat |
|---|---|---|
| mise, backend `github` (fzf) | registre `github` (releases) | OK, une fois les attestations GitHub coupées (voir 1) |
| mise, backend `aqua` (jq) | registre `github`, SLSA et cosign actifs | OK, une fois les attestations GitHub coupées |
| mise, go | `go-dist` | OK |
| mise, node | `node` (`settings.node.mirror_url`) | OK |
| mise, rust | `rustup` (`RUSTUP_DIST_SERVER`, `RUSTUP_UPDATE_ROOT`) | OK |
| cargo | `cargo`, index sparse `sparse+https://cargo.pkg.weebo.poc/registry/` | `cargo fetch` OK |
| maven, pypi | registres `maven` et `pypi`, hybrides depuis le 28/11 | les endpoints répondent (`maven-metadata.xml`, `/simple/`) ; pas de vrai `mvn` testé |

Côté serveur, `upstreams:read` est désormais accordé en lecture (anonyme et `user`). Sans lui, `setup apply` ne sait pas ce que chaque registre proxie et n'écrit aucune règle mise.

## 0. Coexistence avec le `MISE_URL_REPLACEMENTS` de la plateforme

**Constat** : la plateforme pose `MISE_URL_REPLACEMENTS={"https://mise-versions.jdx.dev/": "https://pkg.weebo.poc/proxy/mise-versions/generic/"}` dans tous les conteneurs, parce que mise en a besoin avant que la CLI ait tourné. `setup apply --only mise` voit alors un conflit et saute mise entièrement :

```
warning: mise: conflict, skipped — $MISE_URL_REPLACEMENTS is set and overrides /home/user/.config/mise/conf.d/batlehub.toml
```

mise garde la table `url_replacements` *entière* depuis la source la plus prioritaire, et la variable d'environnement passe avant les fichiers. Les 13 règles que la CLI sait générer (GitHub, crates, open-vsx, les arbres go/helm/k8s…) ne s'appliquent donc jamais.

**À trancher dans la RFC** :
- **A** : `setup env` émet un `export MISE_URL_REPLACEMENTS=…` qui fusionne les règles de la plateforme et celles du serveur, à sourcer dans le shell (comme `RUSTUP_*`). Simple, mais seuls les processus lancés depuis un shell qui a sourcé `env.sh` en profitent.
- **B** : `setup apply` écrit la table dans `conf.d/batlehub.toml` en y reprenant la règle de la variable, et la doc demande à la plateforme de ne pas poser la variable une fois la CLI passée. Impossible tant que la CLI s'installe elle-même par mise.
- **C** : la CLI reconnaît une variable « bootstrap » qu'elle a le droit de remplacer : une règle unique vers son propre serveur, qu'elle sait englober.

Recommandation : A, ou C si l'on veut que les processus hors shell (IDE, tâches) en profitent.

## 1. Attestations GitHub (choix du 28/11 : les servir par BatleHub)

**Constat** : mise vérifie par défaut les *artifact attestations* GitHub des outils `github:` et `aqua:` (`github.github_attestations`, `aqua.github_attestations`, `github_attestations`). Le téléchargement de l'archive passe bien par BatleHub, mais la vérification échoue :

```
GitHub artifact attestations verification error for github:junegunn/fzf@0.75.0:
HTTP error: error sending request for url (https://api.github.com/repos/junegunn/fzf/attestations/sha256:0d66…)
```

D'après le code de mise (`crates/mise-util/src/github/sigstore.rs`), mise applique `url_replacements` à l'**URL de base** de l'API (`https://api.github.com`), puis y ajoute `/repos/<owner>/<repo>/attestations/<digest>`. La règle générée aujourd'hui (`regex:^https://api\.github\.com/repos/(.+)`) ne correspond pas à la base nue : l'appel part donc directement chez GitHub, et le workspace ne le résout pas. Sur BatleHub, `https://github.pkg.weebo.poc/<o>/<r>/attestations/sha256:…` répond 404.

**À faire** :
- **Serveur** : le registre `github` sert `GET …/repos/<owner>/<repo>/attestations/<digest>` en proxy de l'API GitHub, avec la même réponse JSON (bundles sigstore), en cache. Il faudra le token GitHub en amont (`batlehub.githubToken`) : l'anonyme est limité à 60 requêtes par heure.
- **CLI** : générer une règle pour la base nue, `"https://api.github.com" = "<route API du registre github>"`, en plus de la règle `/repos/…` existante. Vérifier que les deux règles ne se masquent pas (la première qui change l'URL gagne).
- **À vérifier** : que la version de mise des images (2026.11.12) contient déjà ce routage de l'URL de base. Une version plus ancienne appellerait `api.github.com` en dur.
- **Hors périmètre ici** : SLSA, cosign et minisign passent déjà (testé avec aqua:jq).

**Contournement en attendant** : `MISE_GITHUB_ATTESTATIONS=false`, `MISE_GITHUB_GITHUB_ATTESTATIONS=false`, `MISE_AQUA_GITHUB_ATTESTATIONS=false`. À éviter dans la durée : c'est une vérification de la chaîne d'approvisionnement en moins.

## 2. Le catalogue Java de mise

**Constat** : `mise install java@temurin-21` échoue avant tout téléchargement, sur une erreur DNS. Le plugin java de mise lit son catalogue sur `https://mise-java.jdx.dev/jvm/<release_type>/<os>/<arch>.json` (`src/plugins/core/java.rs`) : un JSON qui liste chaque build avec l'URL du binaire et sa somme de contrôle.

**À faire** :
- **Serveur** : un registre `generic` `mise-java`, upstream `https://mise-java.jdx.dev`, `path_allow: ["jvm/**"]`, sur le modèle de `mise-versions`.
- **CLI** : la règle mise correspondante, générée comme les autres dès que le registre existe (`upstreams:read`).
- **À trancher** : la date du catalogue. Le release age gate ne peut pas dater un fichier `generic` ; le catalogue évolue en continu.

## 3. Les binaires des JDK (choix à faire)

Le catalogue renvoie vers le site de chaque éditeur :

| Éditeur | Hôte | Couvert ? |
|---|---|---|
| Temurin (Adoptium) | `github.com/adoptium/temurin<N>-binaries/releases` | oui, registre `github` |
| Zulu (Azul) | `cdn.azul.com` | non |
| Corretto (AWS) | `corretto.aws` | non |
| Autres (Liberica, Microsoft, Oracle…) | un hôte chacun | non |

**Options** :
- **A, recommandée pour commencer** : Temurin seul. Rien à ajouter après le catalogue (2). Documenter `java@temurin-<N>` comme le choix supporté.
- **B** : un registre `generic` par éditeur demandé (`zulu-dist`, `corretto-dist`…), chacun avec ses règles mise.
- Alternative : sdkman, que la CLI connaît déjà en mode environnement (`SDKMAN_*`). Il demande lui aussi ses propres hôtes (`api.sdkman.io`, `broker.sdkman.io`).

## 4. Maven installé par mise (choix à faire)

**Constat** : mise résout `maven` vers `aqua:apache/maven`, de type `http`, qui télécharge depuis `https://archive.apache.org/dist/maven/maven-<M>/<V>/binaries/apache-maven-<V>-bin.tar.gz`, avec le `.sha512` à côté (aqua-registry, `pkgs/apache/maven/registry.yaml`). Ce n'est ni GitHub ni Maven Central : `mise install maven@3.9.9` échoue sur une erreur DNS.

**Options** :
- **A** : un registre `generic` `apache-dist`, upstream `https://archive.apache.org/dist`, `path_allow: ["maven/**"]` (à élargir plus tard si besoin, pour ant ou d'autres). La CLI génère la règle mise. Simple et générique.
- **B** : réutiliser le registre `maven`. La même archive est publiée sur Maven Central (`org/apache/maven/apache-maven/<V>/apache-maven-<V>-bin.tar.gz`, avec `.sha512`). Il faut une règle mise dédiée, `archive.apache.org/dist/maven/maven-<M>/<V>/binaries/apache-maven-<V>-bin.tar.gz` vers `maven.pkg…/maven2/org/apache/maven/apache-maven/<V>/apache-maven-<V>-bin.tar.gz`. Aucun nouveau registre, et l'age gate de Maven Central s'applique, mais la CLI porte une règle spécifique à un outil.

À noter : le Maven Wrapper (`mvnw`) télécharge déjà sa distribution depuis Maven Central, donc via le registre `maven` une fois maven configuré par la CLI (`settings.xml`, `mirrorOf central`).

## Critères de recette, à rejouer dans un workspace

```sh
batlehub-cli setup apply --yes && eval "$(batlehub-cli setup env)"
mise exec github:junegunn/fzf@latest -- fzf --version          # avec github_attestations actif (1)
mise exec aqua:jqlang/jq@1.7.1 -- jq --version                   # idem
mise exec java@temurin-21 -- java -version                      # (2), (3)
mise exec java@temurin-21 maven@3.9.9 -- mvn -v                 # (4)
mise exec java@temurin-21 maven@3.9.9 -- mvn -q dependency:get -Dartifact=junit:junit:4.13.2
```

Chaque commande doit passer sans autre accès réseau que `*.pkg.weebo.poc`. Le dashboard *Workspaces & sidecars* (flux refusés) de weebo-si sert de contrôle : aucun refus DNS ni egress pendant la recette.
