# AAP OpenTelemetry Exporter

`aap_exporter` exports metrics of [Ansible Automation Platform (AAP)](https://www.redhat.com/en/technologies/management/ansible) as native OpenTelemetry metrics: job counts and durations, resources per organization, node capacity and license status. It polls the AAP REST API (`/api/controller/v2/`) in the background and pushes the results over OTLP (gRPC or HTTP) to an OpenTelemetry Collector, Grafana Alloy or any other OTLP endpoint.

- **Read-only.** It only sends `GET` requests, and only to the configured AAP host.
- **Gentle on AAP.** All collectors share one rate limiter. HTTP 429 and `Retry-After` are honoured.
- **No stale data.** Results are pushed until the next run replaces them. If runs keep failing, they expire after 3 intervals (at least 15 minutes).

There is no Prometheus `/metrics` endpoint. Prometheus-compatible backends get the metrics through OTLP.

---

## Quick start

### Try it without an AAP

```bash
make up-mock
```

This starts a mock AAP, the exporter and [grafana/otel-lgtm](https://github.com/grafana/docker-otel-lgtm). Open <http://localhost:3000> and query `aap_jobs`. Stop it with `make down`.

### Against a real AAP

```bash
export AAP_URL="https://your-aap-host/api/controller/v2/"
export AAP_TOKEN="your-bearer-token"
export OTEL_EXPORTER_OTLP_ENDPOINT="http://your-collector:4317"
./aap_exporter
```

A read-scope token is enough.

### Container

```bash
make docker-build IMAGE=aap_exporter

docker run --rm \
  -e AAP_URL="https://your-aap-host/api/controller/v2/" \
  -e OTEL_EXPORTER_OTLP_ENDPOINT="http://your-collector:4317" \
  -v /path/to/token.txt:/run/secrets/aap_token:ro \
  -e AAP_TOKEN_FILE=/run/secrets/aap_token \
  aap_exporter:latest
```

With Compose: copy `.env.example` to `.env`, edit it, then run `docker compose --profile real up -d --build`.

---

## Metrics

The second column is the name in a Prometheus-compatible backend with the default OTLP translation.

### `jobs` collector (every 5m)

| Metric | In Prometheus | Type | Unit | Attributes | Description |
|---|---|---|---|---|---|
| `aap.jobs` | `aap_jobs` | Gauge | `{job}` | `organization`, `job_template`, `status` | Jobs in the AAP database by status (`successful`, `failed`, `canceled`, `error`); decreases when AAP purges old jobs |
| `aap.job.duration` | `aap_job_duration_seconds` | Histogram | `s` | `organization`, `job_template` | Duration of the jobs that finished within the lookback window |

The histogram covers a sliding window and is recalculated on every run. Read it directly, without `rate()`:

```promql
histogram_quantile(0.9, sum by (le, job_template) (aap_job_duration_seconds_bucket))
```

### `queue` collector (every 1m)

| Metric | In Prometheus | Type | Unit | Description |
|---|---|---|---|---|
| `aap.jobs.running` | `aap_jobs_running` | Gauge | `{job}` | Running jobs |
| `aap.jobs.pending` | `aap_jobs_pending` | Gauge | `{job}` | Pending jobs |

### `platform` collector (every 15m)

| Metric | In Prometheus | Type | Unit | Attributes | Description |
|---|---|---|---|---|---|
| `aap.job_templates` | `aap_job_templates` | Gauge | `{job_template}` | `organization` | Job templates |
| `aap.workflow_job_templates` | `aap_workflow_job_templates` | Gauge | `{workflow_job_template}` | `organization` | Workflow job templates |
| `aap.projects` | `aap_projects` | Gauge | `{project}` | `organization` | Projects |
| `aap.inventories` | `aap_inventories` | Gauge | `{inventory}` | `organization` | Inventories |
| `aap.hosts` | `aap_hosts` | Gauge | `{host}` | `organization` | Hosts |
| `aap.schedules` | `aap_schedules` | Gauge | `{schedule}` | `organization` | Schedules |
| `aap.info` | `aap_info` | Gauge | | `version`, `license_type` | Platform info (always 1) |
| `aap.license.expiry` | `aap_license_expiry_seconds` | Gauge | `s` | | Time until the license expires |
| `aap.license.instances.limit` | `aap_license_instances_limit` | Gauge | `{host}` | | Managed hosts allowed by the license |
| `aap.license.instances.free` | `aap_license_instances_free` | Gauge | `{host}` | | Managed hosts left |
| `aap.license.instances.current` | `aap_license_instances_current` | Gauge | `{host}` | | Managed hosts in use |

### `instances` collector (every 1m)

| Metric | In Prometheus | Type | Unit | Attributes | Description |
|---|---|---|---|---|---|
| `aap.instance.capacity` | `aap_instance_capacity` | Gauge | `{fork}` | `hostname`, `node_type` | Node capacity |
| `aap.instance.consumed_capacity` | `aap_instance_consumed_capacity` | Gauge | `{fork}` | `hostname`, `node_type` | Consumed capacity |
| `aap.instance.cpu.cores` | `aap_instance_cpu_cores` | Gauge | `{core}` | `hostname` | CPU cores |
| `aap.instance.memory` | `aap_instance_memory_bytes` | Gauge | `By` | `hostname` | Memory |
| `aap.instance.info` | `aap_instance_info` | Gauge | | `hostname`, `node_type`, `version`, `enabled` | Node info (always 1) |

### About the exporter itself

| Metric | Type | Unit | Attributes | Description |
|---|---|---|---|---|
| `aap_exporter.collector.duration` | Histogram | `s` | `collector`, `result`, `error.type` | Collector runs; `result` is `success`, `partial` (some requests failed) or `error` |
| `aap_exporter.collector.last_success.timestamp` | Gauge | `s` | `collector` | Unix time of the last run that delivered data |
| `http.client.request.duration` | Histogram | `s` | `url.template`, `http.response.status_code`, `error.type`, `server.address`, ... | AAP API requests ([semantic conventions](https://opentelemetry.io/docs/specs/semconv/http/http-metrics/)) |

### Resource attributes

`service.name` (`aap_exporter`), `service.version`, `service.instance.id` and `aap.cluster` (both the host of `--aap.url`, or `--aap.cluster`). `OTEL_SERVICE_NAME` and `OTEL_RESOURCE_ATTRIBUTES` win over these.

---

## Configuration

### AAP

| Flag | Env | Default | Description |
|---|---|---|---|
| `--aap.url` | `AAP_URL` | required | API base URL, ends with `/api/controller/v2/` |
| `--aap.token` | `AAP_TOKEN` | | Bearer token |
| `--aap.token-file` | `AAP_TOKEN_FILE` | | File containing the token |
| `--aap.ca-file` | `AAP_CA_FILE` | | PEM CA bundle to verify the AAP certificate |
| `--aap.tls-skip-verify` | | `false` | Skip TLS certificate verification |
| `--aap.cluster` | `AAP_CLUSTER` | host of the URL | Name of this AAP in the resource attributes |
| `--client.rate-limit` | | `20` | API requests per second, all collectors together (0 = no limit) |
| `--client.burst` | | `20` | Burst of the rate limiter |
| `--client.timeout` | | `30s` | Timeout of one request |
| `--client.max-retries` | | `3` | Retries for HTTP 429, 5xx and network errors |

### OTLP

Flags win over the environment.

| Flag | Env | Default | Description |
|---|---|---|---|
| `--otlp.endpoint` | `OTEL_EXPORTER_OTLP_ENDPOINT` | localhost | Base URL, or `host:port` (flag only) |
| `--otlp.protocol` | `OTEL_EXPORTER_OTLP_PROTOCOL` | `grpc` | `grpc` or `http/protobuf` |
| `--otlp.insecure` | `OTEL_EXPORTER_OTLP_INSECURE` | `false` | No TLS for a `host:port` endpoint; `http://` URLs never use TLS |
| `--otlp.interval` | `OTEL_METRIC_EXPORT_INTERVAL` (ms) | `60s` | Push interval |
| `--otlp.max-batch-size` | `OTEL_METRIC_EXPORT_MAX_BATCH_SIZE` | `5000` | Data points per request; larger exports are split |
| | `OTEL_EXPORTER_OTLP_HEADERS` | | Headers, e.g. for authentication |

The other [OTLP exporter variables](https://opentelemetry.io/docs/languages/sdk-configuration/otlp-exporter/) work as well. For Grafana Cloud, set `OTEL_EXPORTER_OTLP_PROTOCOL=http/protobuf` and copy the endpoint and headers from the OpenTelemetry page of your stack.

### Collectors

| Flag | Default | Description |
|---|---|---|
| `--collectors.enabled` | `jobs,queue,platform,instances` | Collectors to run |
| `--collector.<name>.interval` | see [Metrics](#metrics) | Poll interval, also the time limit of a run |
| `--collector.jobs.include-templates` | `.+` | Regexp of template names to include |
| `--collector.jobs.exclude-templates` | | Regexp of template names to exclude |
| `--collector.jobs.include-orgs` | `.+` | Regexp of organization names to include |
| `--collector.jobs.exclude-orgs` | | Regexp of organization names to exclude |
| `--collector.jobs.concurrency` | `20` | Maximum concurrent API requests |
| `--collector.jobs.duration-lookback` | `24h` | Window of the duration histogram |
| `--collector.platform.include-orgs` | `.+` | Regexp of organization names to include |
| `--collector.platform.exclude-orgs` | | Regexp of organization names to exclude |

Regexps must match the whole name.

### Other

| Flag | Default | Description |
|---|---|---|
| `--web.listen-address` | `:9269` | Address of `/healthz` and `/readyz`; empty disables them |
| `--log.level` | `info` | `debug`, `info`, `warn` or `error` |
| `--log.format` | `json` | `json` or `text` |

### Sizing

The `jobs` collector sends 4 requests per job template. 175 templates are about 700 requests, or 35 seconds at the default rate limit. With more than about 1,500 templates a run does not fit into the default 5 minutes: raise `--collector.jobs.interval` or `--client.rate-limit`, or select fewer templates.

---

## Upgrading from the Prometheus version

1. Point the exporter to an OTLP endpoint and remove its scrape job.
2. Remove `--web.telemetry-path` and `--scrape.timeout`.
3. If you set `--collectors.enabled`, add `queue` to keep the running and pending job counts.
4. Metric names stay the same in Prometheus-compatible backends, but `job` and `instance` now come from `service.name` and `service.instance.id`.
5. Replace `aap_collector_scrape_success` in alerts, for example:

```promql
time() - aap_exporter_collector_last_success_timestamp_seconds > 1800
```

---

## Development

```bash
make build        # bin/aap_exporter
make test         # go test ./... -race
make lint         # go vet ./...
make up-mock      # Grafana + mock AAP + exporter
```

```
cmd/aap_exporter/        # Entry point, "mock" command
internal/
  app/                   # Wiring, health endpoints
  client/                # AAP HTTP client (auth, pagination, retries, rate limit)
  collector/             # jobs, queue, platform, instances
  config/                # Flags and environment
  fanout/, filter/       # Helpers of the collectors
  mock/                  # Synthetic AAP API
  runner/                # Schedules collectors, self metrics
  snapshot/              # Latest results, as an OpenTelemetry producer
  telemetry/             # OTLP pipeline
```

---

## License

[MIT](LICENSE)
