# AAP Prometheus Exporter — Design Spec

**Date:** 2026-05-07  
**Status:** Approved

---

## Overview

A standalone Go binary that exposes Prometheus metrics for Ansible Automation Platform (AAP) by polling the AAP REST API (`/api/controller/v2/`). Metrics cover job run counts by status/template/org, job duration distributions, per-org resource counts, and node instance state.

The exporter follows the architectural pattern of `prometheus-community/windows_exporter`: a pluggable collector interface, concurrent collection with per-collector timeouts, and CLI flag-driven include/exclude filters on every label dimension that could drive cardinality.

---

## Project Layout

```
aap_exporter/
├── cmd/aap_exporter/
│   └── main.go                    # flags, HTTP server, wires collectors
├── internal/
│   ├── client/
│   │   ├── client.go              # rate-limited, retrying AAP HTTP client
│   │   └── types.go               # API response structs
│   └── collector/
│       ├── collector.go           # Collector interface + Collection orchestrator
│       ├── jobs/
│       │   └── jobs.go
│       ├── platform/
│       │   └── platform.go
│       └── instances/
│           └── instances.go
├── go.mod                         # module: github.com/eisenbergd/aap_exporter
└── Makefile
```

---

## Collectors

### `jobs`

Queries `/jobs/?job_template=<id>&status=<s>&page_size=1` concurrently for every included template, reading only the `count` field (zero pagination). Separately fetches recent completed jobs (configurable lookback) for the duration histogram.

| Metric | Type | Labels | Source |
|---|---|---|---|
| `aap_jobs_total` | Gauge | `organization`, `job_template`, `status` | Per-template filtered count; statuses: `successful`, `failed`, `canceled`, `error` |
| `aap_jobs_running` | Gauge | — | `/jobs/?status=running&page_size=1` |
| `aap_jobs_pending` | Gauge | — | `/jobs/?status=pending&page_size=1` |
| `aap_job_duration_seconds` | Histogram | `organization`, `job_template` | Recent jobs within `--collector.jobs.duration-lookback`; buckets: 30s, 1m, 5m, 15m, 30m, 1h, 2h, 4h |

**Cardinality:** 173 templates × 4 statuses ≈ 692 `aap_jobs_total` series. Templates each belong to one org so `organization` does not multiply. Duration histogram adds ≈173 × 8 bucket series. Total jobs collector: ~2,000 series worst case.

### `platform`

One call per org to each list endpoint using `?page_size=1` for the `count` field.

| Metric | Type | Labels | Source |
|---|---|---|---|
| `aap_job_templates_total` | Gauge | `organization` | `/organizations/<id>/job_templates/?page_size=1` |
| `aap_workflow_job_templates_total` | Gauge | `organization` | `/organizations/<id>/workflow_job_templates/?page_size=1` |
| `aap_projects_total` | Gauge | `organization` | `/organizations/<id>/projects/?page_size=1` |
| `aap_inventories_total` | Gauge | `organization` | `/organizations/<id>/inventories/?page_size=1` |
| `aap_schedules_total` | Gauge | `organization` | `/schedules/?unified_job_template__organization=<id>&page_size=1` |
| `aap_hosts_total` | Gauge | `organization` | `/hosts/?inventory__organization=<id>&page_size=1` |
| `aap_info` | Gauge (1) | `version`, `license_type` | `/config/` — constant 1, version/type as labels |
| `aap_license_expiry_seconds` | Gauge | — | `license_info.time_remaining` (seconds until expiry) |
| `aap_license_instances_total` | Gauge | — | `license_info.instance_count` (total allowed managed hosts) |
| `aap_license_instances_free` | Gauge | — | `license_info.free_instances` |
| `aap_license_instances_current` | Gauge | — | `license_info.current_instances` |

### `instances`

Fetches `/instances/` (small result set, no include/exclude needed).

| Metric | Type | Labels | Source |
|---|---|---|---|
| `aap_instance_capacity` | Gauge | `hostname`, `node_type` | `capacity` field |
| `aap_instance_consumed_capacity` | Gauge | `hostname`, `node_type` | `consumed_capacity` field |
| `aap_instance_cpu_cores` | Gauge | `hostname` | `cpu` field |
| `aap_instance_memory_bytes` | Gauge | `hostname` | `memory` field |
| `aap_instance_info` | Gauge (1) | `hostname`, `node_type`, `version`, `enabled` | Info metric |

---

## Cardinality Controls

Every label dimension that could grow unbounded is gated behind CLI include/exclude regexp flags. Filters are compiled once at startup and checked before any API call is made for that resource.

### Global flags

```
--aap.url                          AAP base URL (https://host/api/controller/v2/)
--aap.token                        Bearer token
--aap.token-file                   Path to token file (alternative to --aap.token)
--aap.tls-skip-verify              Skip TLS cert verification (default: false)
--web.listen-address               :9269
--web.telemetry-path               /metrics
--scrape.timeout                   30s
--collectors.enabled               Comma-separated list (default: jobs,platform,instances)
```

### `jobs` collector flags

```
--collector.jobs.include-templates   Regexp, template names to include (default: .+)
--collector.jobs.exclude-templates   Regexp, template names to exclude (default: empty)
--collector.jobs.include-orgs        Regexp, org names to include (default: .+)
--collector.jobs.exclude-orgs        Regexp, org names to exclude (default: empty)
--collector.jobs.concurrency         Parallel API calls for fan-out (default: 10)
--collector.jobs.duration-lookback   Window for duration histogram (default: 24h)
```

### `platform` collector flags

```
--collector.platform.include-orgs    Regexp, org names to include (default: .+)
--collector.platform.exclude-orgs    Regexp, org names to exclude (default: empty)
```

Example — reduce scrape cost from ~692 to ~24 API calls:
```
--collector.jobs.include-templates="^(deploy_prod|rollback|health_check)$"
--collector.jobs.include-orgs="^(CCI|Platform)$"
```

---

## API Client

`internal/client/client.go` wraps `*http.Client` with:

- Bearer token injected via a custom `http.RoundTripper` — token never appears in logs
- Optional TLS skip-verify via `tls.Config`
- Automatic pagination: all list methods accept a context and return `[]T`; the client follows `next` links internally
- Optional rate limiter (`--aap.rate-limit`, req/s) using `time.Ticker`
- Context cancellation propagated to all in-flight requests — scrape timeout aborts cleanly

Key methods:
```go
GetJobTemplates(ctx context.Context) ([]JobTemplate, error)
GetJobCount(ctx context.Context, templateID int, status string) (int, error)
GetOrganizations(ctx context.Context) ([]Organization, error)
GetOrgResourceCount(ctx context.Context, orgID int, resource string) (int, error)
GetRecentJobs(ctx context.Context, since time.Time) ([]Job, error)
GetInstances(ctx context.Context) ([]Instance, error)
GetRunningJobCount(ctx context.Context) (int, error)
GetPendingJobCount(ctx context.Context) (int, error)
GetConfig(ctx context.Context) (*Config, error)
GetScheduleCount(ctx context.Context, orgID int) (int, error)
```

---

## Collection Orchestrator

`internal/collector/collector.go` mirrors the windows_exporter pattern:

```go
type Collector interface {
    GetName() string
    Build(logger *slog.Logger, client *client.Client) error
    Collect(ctx context.Context, ch chan<- prometheus.Metric) error
    Close() error
}
```

`Collection.Collect()`:
1. Runs all enabled collectors concurrently via goroutines
2. Each collector receives a `context.WithTimeout` derived from `--scrape.timeout`
3. Panics are recovered and logged per collector; one failing collector does not abort others
4. Emits per-collector meta-metrics automatically:
   - `aap_collector_scrape_duration_seconds{collector}`
   - `aap_collector_scrape_success{collector}` — 1 on success, 0 on error
   - `aap_collector_scrape_timeout{collector}` — 1 if timeout was hit

### `jobs` collector fan-out

1. Fetch all job templates (paginated, one round trip per page)
2. Apply include/exclude regexps → filtered template list
3. Launch goroutines bounded by a semaphore (`--collector.jobs.concurrency`)
4. Each goroutine fires 4 count calls in series (`successful`, `failed`, `canceled`, `error`)
5. Separately: fetch recent jobs once via `GetRecentJobs`, aggregate `elapsed` values into per-template histograms in-memory, emit as `aap_job_duration_seconds`

---

## Go Module

```
module github.com/eisenbergd/aap_exporter

go 1.22

require (
    github.com/alecthomas/kingpin/v2 v2.4.0
    github.com/prometheus/client_golang v1.20.0
    github.com/prometheus/common v0.55.0
)
```

No Windows-only dependencies. Builds on Linux/macOS/Windows without build tags.

---

## Non-Goals

- Does not proxy or re-expose the AAP built-in `/metrics` endpoint
- Does not store historical data (Prometheus handles retention)
- Does not support OAuth — bearer token only
- No background cache; all data fetched synchronously per scrape
