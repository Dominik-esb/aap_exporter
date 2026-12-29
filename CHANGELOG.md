# Changelog

The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/).

## [Unreleased]

### Changed

- **Breaking:** the exporter pushes OpenTelemetry metrics over OTLP. The
  Prometheus `/metrics` endpoint is gone, and so are `--web.telemetry-path`
  and `--scrape.timeout`. See "Upgrading" in the README.
- **Breaking:** `aap_scrape_duration_seconds` and `aap_collector_scrape_*` are
  replaced by `aap_exporter.collector.duration` and
  `aap_exporter.collector.last_success.timestamp`.
- **Breaking:** running and pending jobs come from the new collector `queue`.
  Add it if you set `--collectors.enabled`.
- Collectors run in the background, each on its own interval.
- `--collector.jobs.concurrency` limits API requests instead of templates; the
  default is 20.
- The module path is `github.com/Dominik-esb/aap_exporter`.

### Added

- OTLP over gRPC and HTTP, configured with flags or the standard `OTEL_*`
  environment variables.
- `--client.rate-limit`, `--client.burst`, `--client.timeout`,
  `--client.max-retries`, `--aap.ca-file`, `--aap.cluster`, `--log.level`,
  `--log.format`, `--version`.
- `/healthz` and `/readyz`.
- `aap_exporter mock`, a synthetic AAP API, and a Compose stack with Grafana.
- Multi-arch container image and CI.

### Fixed

- The bearer token was sent along when AAP redirected to another host.
- API requests had no timeout of their own and were never retried.
- The `jobs` filters did not apply to the duration histogram.
- Job templates without an organization were dropped; they are now exported as
  `unknown`.
- A `jobs` run in which every count failed was reported as successful.
- The exporter started without a token, and ignored misspelled collectors.
- The Compose health check could never pass: the image has no shell.
