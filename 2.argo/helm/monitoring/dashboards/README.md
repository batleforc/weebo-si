# HyperDX dashboards

Every `*.json` file in this directory is a HyperDX dashboard that the
`clickstack-dashboards` Job keeps in sync with the instance on each ArgoCD sync
of the `monitoring` app. The file name is irrelevant; the dashboard's identity
is its `name` field.

- **Import / update** — add or edit a file, commit, sync.
- **Delete** — remove the file (`clickstack.dashboards.prune`, on by default),
  or, for a dashboard built by hand in the UI, add its name to
  `clickstack.dashboards.delete` in `values.yaml`.

The Job stamps a tag (`clickstack.dashboards.managedTag`, default
`managed-by-argocd`) on everything it creates and only ever updates or prunes
dashboards carrying it. Dashboards you build in the UI are invisible to it
unless you name them in `dashboards.delete`.

## File format

The body of a `POST /dashboards` request, i.e. `DashboardWithoutIdSchema`:

```json
{
  "name": "Cluster overview",
  "tags": [],
  "tiles": [
    {
      "id": "a1b2c3d4",
      "x": 0, "y": 0, "w": 6, "h": 3,
      "config": { "...": "chart config, see below" }
    }
  ]
}
```

`name` and `tiles` are required, `tags` is filled in for you. Server-owned keys
(`_id`, `id`, `team`, `alerts`, `provisioned`, `createdAt`/`createdBy`,
`updatedAt`/`updatedBy`) are stripped on the way in, so an unedited export
works as-is.

**Sources and connections are referenced by name, not id.** HyperDX generates
`Logs` / `Traces` / `Metrics` / `Sessions` and `Local ClickHouse` with fresh
ObjectIds when `setupTeamDefaults()` runs at registration, so no id can be
committed. Write `"source": "Metrics"` / `"connection": "Local ClickHouse"` and
the Job substitutes the real id at apply time (`source`, `connection`,
`sourceId` and `appliesToSourceIds`, anywhere in the document). An id that is
already a 24-char hex string is left alone, so an unedited export still
round-trips on the install it came from; anything else fails the run with the
list of known names.

Tile geometry is a **24-column** grid (`x`+`w` ≤ 24). `tile.config` is a union
of three shapes:

- **builder** — `source`, `select[]`, `where`, `whereLanguage`; the natural fit
  for plotting one metric. Metric series look like
  `{"aggFn": "avg", "aggCondition": "", "aggConditionLanguage": "lucene",
  "valueExpression": "Value", "metricName": "k8s.pod.cpu.usage",
  "metricType": "gauge"}`, with `aggFn: "increase"` + `metricType: "sum"` for
  Prometheus counters. `from`/`metricTables`/`connection` come from the source.
- **raw SQL** — `configType: "sql"` + `sqlTemplate` + `connection`. Needed for
  anything the builder cannot express (counting series, `argMax` over labels).
  Line charts infer their axes from ClickHouse column *types*, so return one
  Date/DateTime column, one numeric column, and optionally a string column per
  series.

  The two macro families are **not** interchangeable, and the Job rejects the
  mistake rather than letting it reach the UI:

  - `$__timeFilter(col)` and friends bind to the selected range and belong in
    every raw SQL tile. A tile without one queries the whole table and silently
    ignores the time picker (the Job warns).
  - `$__timeInterval(col)` and `$__interval_s` resolve from the chart
    *granularity*, which only `line` / `bar` / `stacked_bar` / `heatmap` tiles
    have. Using either on a `number`, `table` or `search` tile fails at render
    with ``Substitution `intervalSeconds` is not set`` — a table or number tile
    should aggregate over the whole range instead of bucketing it.
- **PromQL** — `configType: "promql"` + `promqlExpression`.

`tile.config.onClick` makes a row clickable, which is how a metrics tile hands
over to the logs or traces it cannot show itself:

```json
"onClick": {
  "type": "search",
  "target": { "mode": "template", "template": "Logs" },
  "whereTemplate": "ResourceAttributes['k8s.pod.name'] = '{{Pod}}'",
  "whereLanguage": "sql"
}
```

`whereTemplate` is a Handlebars template over the **clicked row**, so `{{Pod}}`
is the value of the column aliased `"Pod"` — which is why the columns a template
reads are aliased without spaces. The search opens on the dashboard's current
time range.

`target.mode: "template"` resolves the source by **name** at click time, in the
browser, so `"Logs"` / `"Traces"` can be committed as-is. This is a different
mechanism from the `source` / `connection` substitution above and does not go
through it — the Job only rewrites the `source`, `connection`, `sourceId` and
`appliesToSourceIds` keys, none of which appear inside `onClick`. Use
`mode: "template"` rather than `mode: "id"`, whose ObjectId is per install and
would be rewritten by nothing. `type` may also be `dashboard` (same fields) or
`external` (`urlTemplate`, must render to an absolute http(s) URL). Supported
from HyperDX 2.32.

## What is here

- `certificates.json` — every certificate in the cluster, soonest to expire
  first: TLS Secrets and the CAs in their `ca.crt`, the weebo.poc chain,
  webhook / APIService / CRD caBundles and the Talos PKI on the node, read by
  x509-certificate-exporter (`templates/certs`); plus cert-manager's own view
  of its Certificates (Ready, planned renewal) and the exporter's sources.

  Thresholds are a share of each certificate's lifetime (Warning under 10 %,
  Critical under 5 % or 2 days), not a number of days: vault-issuer's 30-day
  certificates sit at ~10 days left by design, the CAs run for 10 years. A
  certificate found in several places is one row, deduplicated on serial,
  subject and issuer. Rows only count if their series was still exported in
  the last 15 minutes of the range, so a deleted Secret drops out. The
  exporter is scraped every 5 minutes; *Sources up* under 4 means part of the
  inventory is missing.

- `argocd.json` — ArgoCD control-plane health: app sync/health counts and the
  per-app table (from `argocd_app_info`), sync outcomes, reconciliation p95 and
  rate, git/redis/k8s-API traffic, per-pod CPU and memory, container restarts,
  and the namespace's error/warning logs.

  The `argocd_*` half needs the Prometheus endpoints to be scraped, which is
  opted into by the pod annotations `otelScrapeAnnotations` adds in
  `1.pulu-conf/main.go` — that is a Pulumi change, so it lands on the next
  `pulumi up`, not on an ArgoCD sync. The CPU/memory/restart/log tiles work
  today, since kubeletstats and filelog already cover every namespace.

- `node.json` — host health: CPU (total and by state), load average, memory by
  state, filesystem fill, disk throughput/IOPS/busy, network
  throughput/packets/errors, TCP connections, pods per namespace, the top pods
  by CPU and memory, container restarts, and node-wide error logs.

  Everything cumulative (`system.cpu.time`, `system.disk.*`,
  `system.network.*`) is diffed between time buckets with `lagInFrame` and the
  first bucket of each series dropped — without that, the first point reports
  the counter's entire lifetime total (eth0 read 21 GB/s before the guard was
  added). Rates then divide by `$__interval_s`, so they stay correct at any
  granularity the time picker chooses.

- `node-health.json` — the same telemetry as `node.json`, reduced to a
  pass/fail. Twelve `colorRules` verdicts (ready, CPU, memory, fullest
  filesystem, load per core, telemetry age, I/O wait, steal, disk busy, NIC
  errors, pods not running, restarts), a row per node, then only the trends
  that back a red number. It answers "is anything wrong?"; `node.json` answers
  "what exactly".

  Two tiles exist here and nowhere else. **Telemetry age** is seconds since the
  last hostmetrics sample — read it first, because if otel-node has stopped,
  every other tile on the page is stale and green means nothing. It also reads
  red whenever the time picker ends in the past, which is not an outage.
  **Steal** separates a node losing CPU to the OVH hypervisor from one that is
  genuinely busy; `node.json` plots neither.

  Mind which tiles are averages. CPU, I/O wait, steal and disk-busy are counter
  deltas over the *whole* selected range, so a 24 h window hides a ten-minute
  spike — narrow the picker. Memory, filesystem and load read the latest
  sample. The thresholds are opinions rather than physics; edit `colorRules`
  when this cluster proves them wrong.

- `app-health.json` — is every workload actually up? An *app* here is a
  Deployment, StatefulSet or DaemonSet in any namespace, platform and business
  alike. Three axes: declared vs actual replicas (`k8s_cluster`), per-container
  liveness and saturation (kubeletstats + `k8s_cluster`), and whether the thing
  answers (OBI server spans and its own logs).

  **The three are deliberately not joined into one table.** Kubernetes exposes
  no pod → Deployment attribute in telemetry: the link runs through a
  ReplicaSet whose hash survives only in the pod name. Rebuilding it with a
  regex would silently mis-attribute every workload whose name contains a dash,
  so the workload table counts replicas and the container table is keyed on
  pod/container. Both are clickable. The one place a name is matched is the
  workload table's `onClick`, which opens `k8s.pod.name LIKE '<workload>-%'` —
  a drill-down that may over-match, not a figure anything is computed from.

  Jobs and CronJobs are excluded from "degraded" on purpose: a finished Job
  sits at `ready < desired` forever and would be permanent noise. A rollout in
  flight does read degraded for a few seconds, which is correct.

  Blank is not zero. A blank RED row means OBI does not instrument that
  workload — *not observed*, never *no traffic*. A blank `% lim` means the
  container declares no limit, i.e. unbounded. **Restarts** counts restarts
  *inside the selected range* (`max - min` per container), which is the figure
  that answers "is this crashing now?"; the lifetime count `kubectl` shows is
  the next column along. The delta is grouped by pod name, so a Deployment pod
  replaced mid-range lands in a new group and cannot inflate the count — but a
  StatefulSet pod, whose name survives recreation, resets its counter to zero
  and would briefly over-report.

  `k8s.container.ready` is read defensively: the container table only calls a
  container "NOT READY" when that metric was actually seen, so the tile degrades
  to blank rather than accusing every container if the metric ever disappears.

- `consumers.json` — who is eating the node, and what that workload has to say
  for itself. One master table ranking containers by CPU with memory, restarts,
  log and span counts side by side, then a section per axis (CPU, memory,
  writable layer and page faults, network, telemetry volume), then four tiles
  restricted to the top ten CPU consumers: their log and span totals, their
  recent errors, and their slowest spans.

  **A consumer here is a container, not a host process**, and that is a data
  constraint rather than a naming choice. kubeletstats measures per container
  (`container.cpu.usage`, `container.memory.working_set`) and every record it
  emits carries `k8s.pod.name` — which is the only reason the drill-down works
  at all. The OS processes on the node are not collected: hostmetrics' `process`
  scraper is off, and turning it on would not help, because its series are keyed
  on `process.pid` / `process.executable.name` with no cgroup or pod attribute,
  so a host PID joins to no log and no trace. The `process.*` attributes that do
  appear in `otel_traces` come from the Node SDK inside `hdx-oss-api`, not from
  the node, and cover that one workload.

  Every table is clickable (`onClick`, documented above): a row opens Search on
  that container's logs or traces over the same time range. Tables that rank
  pods rather than containers — network, telemetry volume — open the whole pod,
  because `k8s.pod.network.io` is a per-pod counter with no container
  dimension; the slowest-spans table opens its own `TraceId`.

  The drill-down tiles resolve their top-ten set in the query, with
  `$__timeFilter` on both halves, so the set follows the time picker instead of
  being a committed list of workloads. They read `otel_logs` through a tuple
  `IN` on the materialised `k8s.pod.name` / `k8s.container.name` columns, which
  is an index lookup rather than a join — the master tile stays under a second
  against a table taking a million rows an hour. A `LEFT JOIN` for the counts is
  what keeps a silent container in the ranking: it shows `0` logs rather than
  dropping out.

  Three figures are easy to misread. `% req` and `% lim` are blank, not zero,
  when a container declares no request or limit — blank means unbounded.
  `Restarts` is the lifetime count `kubectl get pod` shows, matching
  `node.json`'s convention, not restarts within the selected range. And `Lines`
  is not `Rows`: otel-node's `logdedup` processor collapses byte-identical
  records inside `otel.node.dedupInterval` and stamps the survivor with
  `log_count`, so `Rows` counts what ClickHouse stores while `Lines` sums
  `log_count` back up to what the workload printed. Rows written before dedup
  was enabled carry no attribute, the map lookup returns `''`, and
  `greatest(toUInt64OrZero(…), 1)` reads them as the single line they are — so
  the two columns simply agree on older data rather than breaking.

  There is no per-container block-IO counter in kubeletstats, so the disk
  section reads pressure two ways instead: `container.filesystem.usage`, the
  writable layer a container wrote outside any volume, and major page faults,
  the reads that had to reach disk. Claims and volumes live in `storage.json`.

- `egress.json` — everything the cluster calls that is not the cluster: call
  and failure counts, failure rate, p95, the per-host dependency table, who
  calls what, status codes over time, and the recent-failure / slowest-call
  tables.

  Built entirely from OBI's *client* spans (`SpanKind = 'Client'`), which carry
  `server.address` with the real hostname because OBI decodes TLS. Nothing
  needs to be scraped for this to work.

  A peer counts as external when it is neither a private address
  (10/8, 172.16/12, 192.168/16, 127/8, 169.254/16, `fc00::/7`, `fe80::/10`,
  `::1`) nor an in-cluster name. In-cluster names are recognised by suffix:
  `.cluster.local`, `.svc`, `.local`, `.weebo.poc`, or a last label that is a
  namespace in this cluster — that list comes from `otel_logs_kv_rollup_15m`,
  so it covers every namespace that logs, updates itself, and costs nothing
  (reading it out of `otel_traces` instead blew the 4.5 GiB query limit).
  Two consequences worth knowing: **the ingress domain is hardcoded**, so
  renaming `weebo.poc` means editing these queries; and the node's own IP is
  public (OVH), so if a workload ever dials the node IP directly it reads as
  external.

  "Failed" is `StatusCode = 'Error'`, OTel's own verdict, which covers HTTP,
  DB and RPC peers alike. It includes the `401` half of a registry token
  handshake — `ghcr.io` sitting near 33% "failed" with a matching count of
  `200`s is the normal HEAD → 401 → auth → 200 dance, not an outage. The
  "Unanswered calls" tile is the unambiguous one: an errored span with no
  status code at all is a call that got no response.

- `dependencies.json` — the call map: every edge OBI observed, in one place.
  Counts, distinct edges, workloads, external peers and the share of traffic
  that leaves; calls by zone as a pie and over time; the full adjacency table
  (zone → caller → peer → protocol, with calls, failures and latency); fan-out
  per workload beside inbound load per service; every failing edge with the
  status codes it returned; and a search tile of recent failed client spans.

  Peers are bucketed into four zones — `kube-apiserver`, `in-cluster`,
  `loopback`, `external` — by the same rules `egress.json` uses to decide what
  counts as outside, so the two dashboards always agree on the boundary.

  Two tile shapes appear here for the first time. **Markdown** tiles
  (`displayType: "markdown"` + a `markdown` string) carry the legend and the
  section headers; the renderer skips the query for them, but the API's schema
  still rejects a tile with no `source`/`connection`/`sqlTemplate`, hence the
  `SELECT 1 … LIMIT 1` placeholder on each. A **pie** tile carries the zone
  split. Both are supported from HyperDX 2.32.

  The counting tiles use `uniq()` rather than `countDistinct()` on purpose:
  ClickHouse's exact implementation builds the full set of edge strings and
  tips this instance over its 4.5 GiB query limit, while an HLL is exact at
  two-figure cardinality.

- `storage.json` — which pod is using the disks. Fill and growth per
  filesystem with a days-to-full projection, PVC usage per pod, Longhorn's own
  per-volume accounting, pod ephemeral usage, and the SSD's SMART attributes.

  Three sources, deliberately kept apart because they measure different things:
  kubelet's `k8s.volume.*` (what the filesystem inside a claim reports),
  Longhorn's `longhorn_volume_actual_size_bytes` (what a thin-provisioned
  volume actually costs on disk, snapshots included), and
  `k8s.pod.filesystem.usage` (writable layers and emptyDirs, which belong to no
  claim). Only the last one works on a fresh checkout; the other two need the
  enablement below.

  **`local-path` claims are not attributable to a pod, and cannot be made so
  from here.** Kubelet only reports usage for volumes whose driver measures
  them: the four longhorn claims carry a `pvcRef` in `/stats/summary`, the
  hostPath-backed local-path ones carry nothing. Their bytes land in the `/var`
  total and in the *Unattributed on /var* tile, next to the container image
  store. Moving a claim to the `longhorn` class is what makes it visible.

  Two mountpoints are hardcoded in the top-row tiles — `/var` and
  `/var/mnt/staticdisk`, the latter being `defaultDataPath` in the Longhorn
  Application. Change that path and these two tiles need editing; the
  filesystem table below them is generic and needs nothing.

  Enablement, both of which this commit also makes:
  - `metric_groups: [… volume]` + `k8s_api_config` on the kubeletstats
    receiver in `templates/otel/node-collector.yaml`, plus PVC/PV read rules in
    `clusterRole.rules` — the receiver fails at startup without them. ArgoCD
    sync.
  - `annotations` on the Longhorn Application opting longhorn-manager's `:9500`
    into otel-node's discovery. Also an ArgoCD sync, of the `storage` app.

- `network.json` — what gets dropped, in two halves.

  The NIC half (`system.network.dropped`, `system.network.errors`,
  `k8s.pod.network.errors`) works today off otel-node. Same counter handling as
  `node.json`, plus series that never moved are filtered out of the line charts
  so an idle cluster shows an empty chart instead of a legend full of flat
  zeroes.

  The `Hubble ·` half comes from `hubble.metrics.enabled` in
  `1.pulu-init/cilium-values.yaml` — a Pulumi change (`task pulunit:up`), not
  an ArgoCD sync. The agent serves it on 127.0.0.1:9965 only (it is on the
  host network and the node has no firewall), so otel-controlplane scrapes it,
  not otel-node's annotation discovery; only the metric labels and
  `k8s.node.name` are read. It is the only source here for
  *policy* drops and DNS failures: OBI never sees them, because a denied or
  unresolved connection completes no protocol exchange and so produces no span.
  `action = 'dropped'` is the denial (Hubble lowercases the flow verdict).

- `rustfs.json` — the object store: is the tenant up, is it answering S3, is it
  filling up. A verdict row, the pods, the S3 request traffic broken down by
  method, operation and bucket, both views of the disk, and the tenant's own
  logs.

  **Nothing scrapes RustFS, so there is no `rustfs_*` metric anywhere.** The
  Tenant CRD has no annotations field, and the operator copies none onto the
  pod template it builds — the same gap that forced the CA bundle into a
  Kyverno mutation (`2.argo/helm/hook/sub`). Every figure here is therefore
  measured from outside: kubeletstats and `k8s_cluster` for the pods, kubelet
  and Longhorn for the disks, OBI for the requests, filelog for the logs. That
  answers "is it up, is it answering, is it filling up" and cannot answer "is a
  drive offline" or "how many objects are there". Closing that gap means
  RustFS's OTLP export (`RUSTFS_OBS_*`, settable through the Tenant's `env`)
  pointed at the gateway collector with the ingestion key — a change to the
  Tenant, not to this file.

  **The filter is the container name, not the namespace.** The operator's
  Deployment and its console share the `s3` namespace with the tenant, so every
  tile that means *the store* narrows on `k8s.container.name = 'rustfs'` as well
  as the namespace. Only the storage and log-rate tiles widen to the namespace,
  and the section headers say so. Both names are hardcoded, like the mountpoints
  in `storage.json`: renaming the namespace or running a second tenant means
  editing these queries.

  The S3 half reads OBI **server** spans on that container, so it sees what
  actually reached the process — anything the ingress or Cilium refused is
  invisible here. Operation and bucket are parsed out of the request path
  (path-style S3 puts the bucket first and the key in the rest), falling back to
  the span name when OBI reports no `url.path`; `/rustfs/…` is labelled admin
  traffic rather than mistaken for a bucket. `Failed` is `StatusCode = 'Error'`,
  which counts the `404` a client gets probing for an object it has not
  uploaded — read the status-code chart before believing the failure rate, the
  same caveat `egress.json` carries about `ghcr.io`.

  Two tiles are pointed at known failure modes rather than at load. **What the
  tenant calls** is the outbound client-span table, and it is where a broken
  OIDC login shows up: the discovery fetch to `auth.weebo.poc` failing is the
  exact shape of both traps documented on the Tenant (a missing CA bundle, and
  an origin absent from `RUSTFS_OUTBOUND_ALLOW_ORIGINS`). **Telemetry age** is
  seconds since the last kubeletstats sample — read it first, because if
  otel-node stopped, every green number above is stale.

  **Log severity is mostly empty**, and the error tiles work around it. The
  Tenant runs `RUST_LOG=debug` and RustFS prints plain text, so the CRI parser
  fills `SeverityText` for almost nothing. A record counts as an error when its
  severity says so *or*, where severity is empty, when the body matches
  `error|panic|fatal`. That is a heuristic in both directions, so the rate chart
  splits by severity to keep the size of the unset bucket visible. `Log lines`
  sums `log_count` back up the way `consumers.json` does, so it exceeds the row
  count wherever otel-node's `logdedup` collapsed repeats.

  Blank `% lim` is the normal state here, not a gap: the Tenant declares no
  resources, so the containers are unbounded.

- `batlehub.json` — the package proxy: verdict rows, traffic and failures per
  registry, upstream errors and latency, cache hit ratios, the Postgres pool,
  the pods of the namespace, and the server's warnings and errors.

  The `batlehub_*` tiles need the scrape opted into by the pod annotations in
  `2.argo/helm/batlehub/templates/batlehub/app.yaml`, an ArgoCD sync of
  `batlehub`. Pod, route and log tiles work without it.

  **Failures come from the counters only.** OBI's server spans carry no status
  code for this pod: OBI never parsed the response, and such a span can end at
  connection close, so its duration overstates the request. The routes table
  therefore shows call counts only.
  Failed means `listing_error` or `integrity_failed`; `denied` is the age gate
  working and is counted apart.

  **Log levels are read from the ANSI colour in `Body`** (`31mERROR`,
  `33m WARN`), since every line of this format lands with `SeverityText` at
  `info`. Turning off the server's coloured output empties those two tiles.

  Latency tiles read the quantiles the server computes itself, from
  `otel_metrics_summary`, not histogram buckets, so they cannot be re-aggregated
  over time: a bucket shows the worst value seen in it.

- `hardening.json` — weebo-si-hardening: what the operator decided and what
  it *would* decide. A verdict row (telemetry age, would-deny in DryRun,
  denied in Enforce, writes allowed unchecked, Cilium canary, identity API
  errors), the mode of every feature, admission decisions over time and in
  range with p95 latency per feature, then one section per feature (dwocPin,
  policyGuard, imagePolicy, networkProfiles, endpointAuth, identity), the
  operator pods, and the namespace's logs.

  **`outcome = denied` with `mode = dry_run` is the rollout gate.** In DryRun
  the webhook evaluates exactly as under Enforce and throws the verdict away,
  so that count is the writes Enforce would refuse. Drive it to zero (or
  explain every row) before flipping a feature.

  The `weebo_si_*` metrics come from otel-cluster's `weebo-si-hardening`
  scrape job (`otel.cluster.hardeningNamespace`), not from otel-node's
  annotation discovery: neither the operator chart nor the endpoint-gateway
  chart takes pod annotations. The job discovers pods, not the operator's
  `-metrics` Service, because that Service fronts webhook and controller
  alike and would hand each scrape to one of them at random. The pod tiles
  (kubeletstats) and logs (filelog) need nothing extra.

  Counter totals are `last - first` per series within the range, so a series
  that appears mid-range (a new pod) misses whatever it counted before its
  first scrape, and a counter reset reads as zero rather than negative. The
  over-time charts diff consecutive buckets and drop each series' first
  bucket, like `node.json`. No `weebo_si_*` metric carries a namespace or a
  user (the operator's cardinality rule): which workspace was denied is in
  the log tiles, or `kubectl describe weebosiconfig cluster`.

- `probes.json` — failing liveness/readiness probes, and whether it is one
  workload or the whole node. Totals, the worst hour, pods affected, liveness
  failures (the ones that restart containers), the share that are timeouts,
  and **node-wide stalls**: 10 s windows in which probes time out in two
  namespaces or more. Then failures by namespace beside the node's CPU (same
  query as `node-health.json`), a per-pod/container table, the stall table and
  the latest messages.

  Every row is a kubelet `Unhealthy` event: otel-cluster's k8sobjects preset
  already watches Events into `otel_logs`, so nothing new is collected. The
  event sits in `LogAttributes['object']` as JSON and is parsed per query, with
  a `LIKE` on the raw string first so the JSON parse only runs on the few rows
  that can match. A repeated event arrives as a `MODIFIED` row, so counting
  rows counts occurrences; `DELETED` (the event's TTL expiring) is excluded.

  The baseline is not zero: 2–6 failures an hour in October 2026, nearly all
  timeouts on openbao, cnpg, metrics-server, kube-scheduler, vault-webhook and
  longhorn-manager. *Worst hour* is coloured against that baseline. At the
  stalls of 2026-10-17 the node was mostly idle with disks under 1 % busy, and
  kube-scheduler times out on `localhost` too — so the cause is not CPU, disk
  or the pod network; read the stall table against kubelet and host logs.

- `control-plane.json` — etcd, kube-apiserver, kube-scheduler and
  kube-controller-manager: whether each is scraped, etcd leader, DB size
  against quota, fragmentation (what a defrag would give back), WAL fsync and
  backend commit p99, leader changes, failed proposals, API 5xx ratio,
  unschedulable pods, the deepest controller queue, then a row per component
  (uptime, restarts, memory, CPU) and the trends behind each number.

  Fed by **otel-controlplane** (`templates/otel/controlplane-collector.yaml`),
  a host-network collector that reads all four on 127.0.0.1. It is written as
  plain manifests, not the collector chart: the chart binds `health_check` to
  the pod IP, which on the host network is the node's public address, and
  this node has no firewall. etcd only answers once `1.pulu-init` sets
  `listen-metrics-urls` (a `pulumi up` that restarts etcd); until then
  *Components down* reads 1 and the etcd tiles stay empty.

  Each scrape job keeps a short list of metric names: the apiserver alone
  serves ~135k series, 35k of them `apiserver_request_duration_seconds`
  buckets, so API latency is deliberately not collected and disk latency is
  read on the etcd side instead. A metric missing from a keep list never
  reaches ClickHouse: add it there before charting it.

  Histogram percentiles diff each series' buckets over the range (last minus
  first, clamped at 0 across a restart) and interpolate inside the bucket,
  like Prometheus' `histogram_quantile`. Restarts combine
  `k8s.container.restarts` for the three static pods, which catches crashes
  faster than the 30 s scrape, with new `process_start_time_seconds` values
  for etcd, which is a Talos service and not a pod. klog error lines reach
  ClickHouse labelled `info`, so the error tiles match the `E`/`F` prefix of
  the line itself.

- `kubearmor.json` — KubeArmor: is the enforcer up, and what did it catch.
  Health from `k8s_cluster`/kubeletstats in the `kubearmor` namespace (the
  per-node DaemonSet plus relay, controller and operator: desired vs ready,
  restarts, CPU, memory), the daemon's own warnings, and the namespace's
  Kubernetes events.

  Alerts are the JSON lines `kubearmor-relay-server` prints once
  `enableStdOutAlerts: true` is set on the `KubeArmorConfig`
  (`2.argo/helm/kubearmor/main/templates/config.yaml`). The gateway parses
  them into `LogAttributes`, so tiles read `LogAttributes['PolicyName']`,
  `['Action']`, `['Operation']`… and an alert line is recognised by
  `mapContains(LogAttributes, 'Operation')`, which the relay's own zap logs
  never carry. **`Action = Audit` is what `Block` would refuse.** Visibility
  logs (`enableStdOutLogs`) are not shipped on purpose: with `process,network`
  visibility on every pod they would be the largest log source in the cluster.

  `ws-blocked` / `ws-block-log` count and list the `Block`s in `dev-ws-*`
  namespaces, minus the known harmless ones (kubedock reading the SA
  `namespace` file at start, Che's machine-exec trying the token, the
  `hardening-witness` workspace blocking on purpose). `ws-blocked` carries the
  ntfy alert "Workspaces: KubeArmor blocked a process" (values.yaml).

- `weebo-openbao.json` — the OpenBao spaces operator: is every CR in place,
  and what did it write into OpenBao. A verdict row carrying the five alert
  conditions of RFC 0007 §10.1 (failed reconciles, `PermissionDenied`, drift
  rewrites, writes on `OpenbaoNamespace` — where the auth backends live —
  and remote deletes) beside telemetry age, leaders and reconcile p95; then
  reconciles by kind/result/reason, remote writes by kind/cause, the
  operator's Warning and Deleted/Released Events, and the pod.

  The `weebo_openbao_*` metrics come from otel-node's annotation discovery,
  opted into by `podAnnotations` on the `weebo-openbao` Application
  (`2.argo/helm/vault/main`), like weebo-authentik. The RFC's
  `vault_writes_total{object, action}` was shipped as the kit's
  `remote_writes_total{kind, cause}`, so the conditions are mapped: `auth`
  becomes `kind = OpenbaoNamespace`, `delete` becomes `cause = deleted`, and
  a rewrite loop is `cause = drift` that never stops. *Ready=False for
  30 min* has no gauge: a failing CR shows as `result = error` on every
  retry, and its name is in the Warning Events. The CRs are cluster-scoped,
  so their Events land in namespace `default`; the tables match
  `reportingController = weebo-openbao-operator`.

  **Counter totals count a series' birth.** A Prometheus labelset first
  appears already at 1, so `hardening.json`'s `last - first` would drop
  exactly the rare events this page exists for (a first delete, a first
  `PermissionDenied`). A series whose first sample ever falls inside the
  range counts from 0. That lookup reads the metric's whole history, cheap
  under the 7-day TTL. Births within a minute of the oldest retained
  `weebo_openbao_leader` sample are treated as the retention edge and not
  counted, otherwise a 7-day range would report every lifetime total.

- `workspaces.json` — do workspace sidecars survive the hardened pod (uid
  1234, user namespace, PodSecurity `restricted`, RFC 0018)? Six verdicts
  (workspace pods running, sidecar restarts, containers not ready, back-offs,
  pod creations refused, node pods against `maxPods` 250), restarts per
  container and failure events per reason over time, every workspace
  container with its image, the same rolled up *by image* (which sidecar
  image to fix), the refusal and failure events with their cause, and the
  workspace logs that look like a permission problem. Three ntfy alerts sit
  on restarts, refusals and node pods (`clickstack.alerts`).

  Scope is the `dev-ws-*` name prefix: the kubeletstats and k8s_cluster
  metrics carry no namespace label. Refusals come from the Kubernetes events
  (`FailedCreate` on the workspace ReplicaSet), the only place a PodSecurity
  refusal shows up: the apiserver sends its warnings to the client, not to
  events. A restart counted in the first bucket of a series is kept (a
  crash-looping container restarts within minutes of its pod's creation),
  unlike the counter charts elsewhere, because `k8s.container.restarts`
  starts at 0 with the container. *Running* means still reported at the end
  of the range: a deleted pod keeps its last phase.


  `denied-burst` / `denied` read the flows `hubble-export` prints
  (`ServiceName = 'hubble-export'`, attributes `flow.*` parsed by the
  gateway): denied flows leaving workspace pods, DNS names included, the
  witness filtered out. `denied-burst` (worst pod over the range) carries the
  ntfy alert "Workspaces: burst of denied flows", above 20 per 5 min.

  `honeytoken` / `honeytoken-log` read Forgejo's access log for requests
  made as `ci-deploy`, the decoy account whose token every workspace carries
  as `FORGEJO_ADMIN_TOKEN` (templates/honeytoken.yaml). Any request pages at
  priority 5 ("Workspaces: honeytoken used"). The username is hardcoded in
  the tiles: keep it in step with `honeytoken.username`.
- `backups.json` — are the backups healthy? Six verdicts (databases seen,
  oldest backup, failing, oldest WAL archive, WAL archive failures, shortest
  recovery window), a row per CNPG Cluster, a row per backup CronJob, the
  trends behind them, and the errors the backup components logged. Two ntfy
  alerts sit on *Failing* and *Oldest backup* (`clickstack.alerts`).

  Databases are read from the CNPG exporter on 9187, opted into otel-node's
  discovery by `weebo-base.cnpgClusterSpec` (`inheritedMetadata` on the
  Cluster), and from the barman-cloud plugin's
  `barman_cloud_cloudnative_pg_io_*` gauges, which the instance manager
  serves on the same port. The tiles match those names with `LIKE '%…'`, so
  CNPG's own `cnpg_collector_*` twins count too. A Cluster appears as soon as
  `cnpg_collector_up` does, so one that has never been backed up reads
  *9999 h* instead of being missing.

  Files backups are any CronJob whose name contains `backup`, read from the
  k8s_cluster Job metrics: the run time is the Job name's suffix (minutes
  since the epoch, which is how a CronJob names its Jobs), the result its
  succeeded/failed pod counts. Only the Jobs the CronJob still keeps are
  visible, so *Oldest backup* is honest only while a successful Job stays in
  its history (`successfulJobsHistoryLimit: 1` is enough). A Job created by
  hand (`kubectl create job --from=cronjob/…`) has no numeric suffix and is
  ignored.

- `weebo-portail.json` — one verdict, for the alert of weebo-portail RFC 0010
  §10.1: self-service pull requests that Forgejo refused with
  `invalid_client` (`weebo_portal_selfservice_pull_requests_total`, same
  counter arithmetic as `weebo-openbao.json`). The tile carries the ntfy
  alert "weebo-portail: Forgejo OAuth2 client refused" (values.yaml). It
  stays at 0 until the portal pod is scraped: `podAnnotations` of the
  portal chart (>= 0.7.0) in `2.argo/helm/portal`, like weebo-openbao.

## Round trip: build it in the UI, then commit it

There is no export button. Get the JSON from the API with the same credentials
the Job uses:

```sh
kubectl -n monitoring run hdx-export --rm -it --restart=Never \
  --image=curlimages/curl:8.11.1 \
  --env=EMAIL="$(kubectl -n monitoring get secret clickstack-bootstrap -o jsonpath='{.data.ADMIN_EMAIL}' | base64 -d)" \
  --env=PASSWORD="$(kubectl -n monitoring get secret clickstack-bootstrap -o jsonpath='{.data.ADMIN_PASSWORD}' | base64 -d)" \
  -- sh -c 'curl -sS -c /tmp/j -o /dev/null -X POST -H "Content-Type: application/json" \
      -d "{\"email\":\"$EMAIL\",\"password\":\"$PASSWORD\"}" http://clickstack:8000/login/password;
    curl -sS -b /tmp/j http://clickstack:8000/dashboards'
```

Pick the dashboard you want out of the returned `data` array, drop it in a file
here, and commit. Re-importing an export of a *managed* dashboard is a no-op.

## Checking a change before it lands

Set `clickstack.dashboards.dryRun: true` and sync — the Job prints the
create/update/prune/delete it would perform and exits without writing.

An empty directory plus `prune: true` deletes every managed dashboard: that is
the intended meaning of "git is the source of truth", not a bug.
