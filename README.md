# Switchyard Go service kit

**What every Switchyard Go service is built from.** One copy of the plumbing that [llm-gateway](https://github.com/switchyard-hq/llm-gateway), [team-manager](https://github.com/switchyard-hq/team-manager) and [usage-ledger](https://github.com/switchyard-hq/usage-ledger) share, so a fix reaches all of them.

[![Quality checks](https://github.com/switchyard-hq/go-service-kit/actions/workflows/quality-checks.yml/badge.svg)](https://github.com/switchyard-hq/go-service-kit/actions/workflows/quality-checks.yml)
[![Quality Gate](https://sonarcloud.io/api/project_badges/measure?project=switchyard-hq_go-service-kit&metric=alert_status)](https://sonarcloud.io/summary/new_code?id=switchyard-hq_go-service-kit)
[![License](https://img.shields.io/badge/license-Apache--2.0-blue)](LICENSE)

## Packages

| Package | What it gives a service |
|---|---|
| `config` | Loads `configuration-<profile>.yaml` and checks the blocks every service has: name, log, telemetry, server |
| `secret` | Credentials from env vars or Docker secret files, never printed |
| `logging` | The JSON logger: trace IDs added, sensitive values redacted |
| `telemetry` | Traces and logs exported over OTLP/HTTP |
| `prometheusmetrics` | The Prometheus registry, `/metrics`, the HTTP request metrics, and a factory for the service's own |
| `httpserver` | Graceful shutdown, `/health` and `/ready`, the client's address behind the edge, a private pprof port |
| `httpapi` | Request IDs, access log, tracing, panic recovery, errors in the service's shape, the admin-token and service-token guards, Swagger UI |
| `kafka` | Connections, producers and topics |
| `postgrespool` | PostgreSQL connection pools and migrations |
| `buildinfo` | The revision a binary was built from |
| `containertest` | Kafka and other servers in containers, for tests only |

## Use it

```sh
go get github.com/switchyard-hq/go-service-kit@latest
```

```go
type configuration struct {
	config.CommonSettings `yaml:",inline"`

	Database databaseConfiguration `yaml:"database"`
}
```

Each service's `cmd/<service>/main.go` shows the packages wired together.

## What belongs here

Code goes in when at least two services use it and it knows nothing about teams, budgets or models. Domain types, error codes and API shapes stay in the service that owns them: services share contracts, not domain code.

## Develop

Needs Go (the version in `go.mod`), golangci-lint and Docker.

```sh
make all    # tidy, lint, unit and integration tests, coverage of at least 80%
```

To try a change in a service before releasing it, run `go work init . ../go-service-kit` in the service (never commit `go.work`).

Releases are [semantic version](https://semver.org) tags on `main`; before v1, a minor version may break callers.
