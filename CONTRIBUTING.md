# Contributing

## Development setup

```bash
git clone https://github.com/Dominik-esb/aap_exporter
cd aap_exporter
go mod download
make test
```

Requires Go 1.22+.

## Adding a collector

1. Create `internal/collector/<name>/<name>.go` implementing the `collector.Collector` interface:
   ```go
   type Collector interface {
       GetName() string
       Build(logger *slog.Logger, client client.Client) error
       Collect(ctx context.Context, ch chan<- prometheus.Metric) error
       Close() error
   }
   ```
2. Expose `New()`, `NewWithConfig(Config)`, and `NewWithFlags(*kingpin.Application)` constructors.
3. Write a test file using a mock client and `testutil.CollectAndCompare`.
4. Register the collector in `cmd/aap_exporter/main.go` (`buildCollectors`).

## Metric naming rules

Follow the [Prometheus exporter best practices](https://prometheus.io/docs/instrumenting/writing_exporters/):

- All metrics must be prefixed with `aap_`.
- Use base units: `_seconds` for time, `_bytes` for memory.
- Use `_total` **only** for true monotonic Counters. Resource counts that can go up or down are Gauges without `_total`.
- Use `prometheus.MustNewConstMetric` inside `Collect()` — no package-level metric variables.
- Do not set timestamps on emitted metrics.
- Do not expose CPU, memory, or disk metrics for the exporter process itself.

## Pull requests

- Keep PRs focused on a single change.
- Run `make test` and `make lint` before opening a PR.
- Add or update tests for any changed behavior.
- Follow [Conventional Commits](https://www.conventionalcommits.org/) for commit messages (`feat:`, `fix:`, `chore:`, `docs:`).

## Reporting issues

Open a GitHub issue with:
- AAP version
- Exporter version / commit
- Flags used (redact token)
- The error or unexpected metric output
