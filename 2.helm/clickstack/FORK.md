# Fork of the ClickStack chart

Upstream: <https://github.com/ClickHouse/ClickStack-helm-charts>, chart `clickstack`.
This copy follows upstream **3.7.0** (`Chart.yaml`). It exists for one reason:
the credentials come from OpenBao through an ExternalSecret, and upstream
always renders its own Secret.

Compared with upstream 3.7.0 on 2026-11-30. `README.md`, `RELEASE_NOTES.md` and
`.helmignore` are not copied.

## Patches to the templates

Two files, eight lines. Both add the same condition, `hyperdx.existingSecret`:

| File | Change | Why |
|---|---|---|
| `templates/hyperdx/secret.yaml` | the `clickstack-secret` Secret is not rendered when `hyperdx.existingSecret` is set | the Secret is written by an ExternalSecret; two owners would fight over it |
| `templates/mongodb/password-secret.yaml` | the MongoDB password Secret is not rendered when `hyperdx.existingSecret` is set | `mongodb.spec.users[].passwordSecretRef.name` points at the external Secret directly |

## Changes to `values.yaml`

Defaults only, no new key read by a template:

- storage on `longhorn` for the ClickHouse server and its keeper
  (`dataVolumeClaimSpec.storageClassName`), and for MongoDB through an
  explicit `statefulSet.spec.volumeClaimTemplates`;
- `podDisruptionBudget.policy: Disabled` on the server and the keeper: with
  one replica a PDB pins `disruptionsAllowed` at 0 and blocks every node drain;
- ClickHouse and keeper images on the `26.8-alpine` tag instead of an exact
  patch release;
- the ClickHouse server's resource requests and limits removed;
- `settings.extraUsersConfig` (the `app` and `otelcollector` users, with
  passwords templated from `hyperdx.secrets`) removed: the passwords are not
  in values here;
- the TTL of ClickHouse's own log tables (`query_log`, `part_log`,
  `text_log`, `metric_log`, `asynchronous_metric_log`) at 7 days instead of 30;
- a `CLICKHOUSE_ADMIN_PASSWORD` placeholder among `hyperdx.secrets`;
- `kiwigrid/k8s-sidecar` on a newer tag.

## Bumping to a new upstream version

```sh
helm pull https://github.com/ClickHouse/ClickStack-helm-charts/releases/download/clickstack-<version>/clickstack-<version>.tgz --untar -d /tmp/clickstack-up
diff -ru /tmp/clickstack-up/clickstack 2.helm/clickstack -x charts -x '*.tgz' -x Chart.lock -x FORK.md
```

Copy the new upstream over this directory, put the two template conditions
back, replay the `values.yaml` list above, then update this file. The
`charts/opentelemetry-collector` directory is the output of
`helm dependency update` (Renovate ignores it): regenerate it, do not edit it.
