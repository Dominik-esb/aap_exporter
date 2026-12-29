# Contributing

## Development setup

```bash
git clone https://github.com/Dominik-esb/aap_exporter
cd aap_exporter
go mod download
make test
```

Requires Go 1.26+.

## Adding a collector

1. Create `internal/collector/<name>/<name>.go` with a type that implements `runner.Collector`:
   ```go
   type Collector interface {
       Name() string
       Collect(ctx context.Context, s *snapshot.Snapshot) error
   }
   ```
2. Declare an `API` interface with only the client methods it needs, so tests can use a small fake.
3. Send many requests with `fanout.Run`. It reports partial failures.
4. Test it with `snapshottest.Values`.
5. Add its interval in `internal/config`, construct it in `internal/app`, and add its metrics to the catalogue in `internal/app/app_test.go` and to the README.

## Metric naming rules

Follow the [OpenTelemetry naming guidelines](https://opentelemetry.io/docs/specs/semconv/general/naming/):

- Names are dotted and start with `aap.`. Metrics about the exporter itself start with `aap_exporter.`.
- Put the unit in the metric's unit field (`s`, `By`, `{job}`), not in the name.
- Do not use the unit `1` for gauges: Prometheus backends append `_ratio`.
- Keep IDs and other unbounded values out of attributes.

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
