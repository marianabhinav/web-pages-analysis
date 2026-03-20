# Web Pages Analysis

A production-oriented Go service that analyzes web pages and provides a compact structural summary.

This README documents everything about the application: architecture, public HTTP endpoints, internal packages and interfaces, configuration, observability, testing, CI, deployment notes, and developer best practices.

Table of contents
-----------------

- Project overview
- Architecture & package layout
- Public HTTP API
- Core components & interfaces
- Observability (metrics, logs, tracing)
- Configuration (env + flags)
- Building & running locally
- Running tests
- CI (GitHub Actions)
- Extending the project
- Troubleshooting & FAQ

Quickstart
----------
Start the service and the observability stack using Docker Compose (recommended for development):

```bash
# optionally override host ports
PROMETHEUS_PORT=9191 GRAFANA_PORT=3001 WEB_PORT=8080 docker compose up --build
```

Then visit:
- App: http://localhost:8080
- Prometheus: http://localhost:9191 (or 9090)
- Grafana: http://localhost:3001 (or 3000)

Project overview
----------------

`web-pages-analysis` downloads a web page, parses its HTML, and produces a concise analysis that includes:

- HTML version and page title
- Headings count by level (h1..h6)
- Counts of internal and external links
- Count of inaccessible/broken links (invalid hrefs)
- Detection of login forms (presence of password inputs)

The service focuses on production readiness: dependency injection, structured logs, tracing, metrics, graceful shutdown, safe defaults, and extensive tests.

Architecture & package layout
-----------------------------

Top-level packages and responsibilities:

- `main` — application composition: logger, tracing, metrics registration, configuration, server startup and graceful shutdown.
- `server` — HTTP handlers, routing, middleware, and `NewHandler` factory.
- `analysis` — core analysis logic, `Analyzer` interface, `DefaultAnalyzer`, and caching decorator.
- `cache` — a thread-safe in-memory TTL cache and Prometheus metrics helpers.

Key files:

- `main.go` — application bootstrapping and configuration.
- `server/server.go`, `server/handler.go` — HTTP layer.
- `analysis/analyze.go` — analysis implementation: fetch, tokenize, parse.
- `analysis/caching_analyzer.go` — caching decorator.
- `cache/cache.go` — cache implementation and metrics registration.
- `templates/*.html` and `static/*` — embedded front-end assets.

Public HTTP API
---------------

1. `GET /` — Index page with a simple form to submit a URL.
2. `POST /analyze` — Analyze URL (form field `url`). Responses:
   - 400 Bad Request — missing/invalid URL or blocked private address.
   - 502 Bad Gateway — upstream/network errors.
   - 200 OK — HTML result page with analysis.
3. `GET /metrics` — Prometheus metrics endpoint.
4. `GET /static/*` — Static assets served from embedded FS.

Core components & interfaces
----------------------------

Analyzer (`analysis.Analyzer`)
- Interface: `Analyze(ctx context.Context, rawurl string) (*Result, error)`
- `DefaultAnalyzer` performs URL validation, DNS checks (via `Resolver`), HTTP GET, HTML tokenization, and result aggregation.
- Caching decorator `NewCachingAnalyzer` canonicalizes URLs and caches results in `cache.Cache`.

Resolver
- Interface used by the analyzer for DNS resolution. Tests inject stub resolvers to simulate DNS results.

Cache
- In-memory TTL cache with a janitor. Exposes `RegisterMetrics(prometheus.Registerer)` so tests can register metrics on isolated registries.

Errors
- Typed sentinel errors in `analysis`:
  - `ErrInvalidRequest` (map to 400)
  - `ErrUpstream` (map to 502)

Observability (metrics, logs, tracing)
--------------------------------------

Metrics (Prometheus):
- `wpa_requests_total{path,method}` — request counter (path label reduces cardinality).
- `wpa_analyze_duration_seconds` — histogram of analysis durations.
- `wpa_analyze_errors_total` — analysis error counter.
- `wpa_analyze_concurrent_inflight` — gauge of in-flight `POST /analyze` requests.
- `wpa_analyze_rejected_total` — counter of analyze requests rejected due to concurrency limits.
- Cache metrics (via `cache.RegisterMetrics`): hits/misses/sets.

Logs (logrus):
- Structured JSON logs using `logrus.JSONFormatter`.
- Request logs include method, path, and latency.
- Control verbosity via `LOG_LEVEL` (e.g. `debug`, `info`, `warn`, `error`). Default: `info`.
- To see logs for a specific container in Grafana/Loki, use `{container="web"}` in your queries or dashboard panels.

Tracing (OpenTelemetry):
Traces are produced by the service and exported using the OTLP exporter. Tracing is enabled by default; the service will attempt to create an OTLP exporter on startup but will not crash the process if the exporter cannot be created — instead it logs a warning and continues with a no-op tracer provider so the app remains functional.

Configuration options for OTLP exporter:

- `OTLP_PROTOCOL` — "grpc" (default) or "http" (also accepts "http/protobuf").
- `OTLP_ENDPOINT` — the OTLP endpoint to send traces to. Defaults:
  - grpc -> `tempo:4317`
  - http  -> `tempo:4318`

Examples:

Enable default gRPC export to the bundled Tempo:

```
OTLP_PROTOCOL=grpc OTLP_ENDPOINT=tempo:4317 docker compose up --build
```

Use OTLP/HTTP instead:

```
OTLP_PROTOCOL=http OTLP_ENDPOINT=tempo:4318 docker compose up --build
```

Grafana Tempo datasource
------------------------

The provisioned Grafana Tempo datasource sends TraceQL requests using POST to avoid URL length truncation issues. If traces do not appear in panels but do appear in Explore, inspect the browser POST payload to `/api/ds/query` and ensure requests include `queryType: "trace"` and the query field is named `query` (not `expr`).

Concurrency for analysis requests
---------------------------------

You can control how many concurrent `POST /analyze` requests the service will process using the `ANALYZE_CONCURRENCY` environment variable (default: 10). When the configured limit is reached additional requests receive HTTP 429 Too Many Requests. The service exposes Prometheus metrics to observe in-flight analyzes and rejected counts.

Example (limit to 5 concurrent analyzes):

```
ANALYZE_CONCURRENCY=5 docker compose up --build
```

Configuration
-------------

Environment vars and flags:

- `--addr` (flag) — HTTP bind address (default `:8080`).
- `ANALYZE_CONCURRENCY` — concurrency limit for `POST /analyze` (default 10).
- `CACHE_TTL_SECONDS` — cache TTL (default 60s).
- `MAX_BODY_SIZE_BYTES` — max bytes to read from upstream responses (default 2 MiB).

Example:

```bash
export MAX_BODY_SIZE_BYTES=1048576
./web-pages-analysis --addr :8080
```

Building & running locally
--------------------------

Prerequisites: Go 1.20+

Build:

```bash
go mod download
go build -o web-pages-analysis ./main.go
```

Run (dev):

```bash
MAX_BODY_SIZE_BYTES=1048576 ./web-pages-analysis -addr :8080
```

Run via `go run`:

```bash
go run ./main.go
```

Docker (example):

```Dockerfile
FROM golang:1.20-alpine AS build
WORKDIR /src
COPY . .
RUN go build -o /bin/web-pages-analysis ./main.go

FROM alpine:3.18
COPY --from=build /bin/web-pages-analysis /bin/web-pages-analysis
EXPOSE 8080
ENTRYPOINT ["/bin/web-pages-analysis"]
```

Docker Compose: Prometheus + Grafana
------------------------------------

A ready-to-run Docker Compose setup is included to run the service together with Prometheus and Grafana for metrics and visualization.

Files added:

- `docker-compose.yml` — brings up `web` (the service), `prometheus`, and `grafana`.
- `prometheus/prometheus.yml` — Prometheus scrape configuration (scrapes `/metrics` from the `web` service).
- `grafana/provisioning/datasources/datasource.yml` — provisions Prometheus as a Grafana data source.
- `grafana/provisioning/dashboards/dashboard.yml` — points Grafana to `./grafana/dashboards` for auto-loading dashboards.
- `grafana/dashboards/wpa-dashboard.json` — an example dashboard that visualizes:
  - Requests by path (rate)
  - Analyze duration p95 (histogram quantile)
  - Analysis errors (rate)

Additionally, the Compose setup can include a logging stack (Loki + Promtail): Promtail tails container/host logs and pushes them to Loki; Grafana can be provisioned with a Loki datasource and the example dashboard includes a Logs panel so you can correlate metrics and logs in one place.

Persistent storage:
- Compose defines named volumes `prometheus_data` and `grafana_data` so Prometheus TSDB and Grafana state persist across container restarts.

Run the stack locally

1) Build and start everything (from repo root):

```bash
docker compose up --build
```

2) Visit:
- App: http://localhost:8080
- Prometheus: http://localhost:9090
- Grafana: http://localhost:3000 (default admin password: `admin`)

Grafana provisioning
--------------------

Grafana is pre-provisioned to load the Prometheus datasource and to scan `./grafana/dashboards` for JSON dashboards. The example dashboard `wpa-dashboard.json` will be auto-loaded under the name "Web Pages Analysis (WPA)".

If provisioning does not appear, check Grafana logs and confirm the `grafana/provisioning` and `grafana/dashboards` directories are mounted read-only into the container (see `docker-compose.yml`).

Docker Compose: port conflicts & overrides
----------------------------------------

If you see an error like:

```
Bind for 0.0.0.0:9090 failed: port is already allocated
```

It means another process on your host is already listening on that port. You can override the host ports used by Docker Compose using environment variables before `docker compose up`.

Defaults and overrides:
- `WEB_PORT` — host port for the web service (default 8080)
- `PROMETHEUS_PORT` — host port for Prometheus (default 9090)
- `GRAFANA_PORT` — host port for Grafana (default 3000)

Example -- run compose without using default host ports:

```bash
export PROMETHEUS_PORT=9191
export GRAFANA_PORT=3001
docker compose up --build
```

This will bind Prometheus to `localhost:9191` and Grafana to `localhost:3001` on your machine.

If you prefer not to publish ports to the host (for isolated network use), remove the `ports` directives in `docker-compose.yml` for the services you don't need to access directly from the host.

Next steps for production
-------------------------

- Set up persistent storage backends for production-grade Prometheus (long term storage) and Grafana.
- Secure Grafana with stronger admin credentials and enable TLS in front of the stack.
- Add Grafana dashboards for cache metrics (cache hits/misses) and enrich panels with labels.

Testing
-------

Run all tests:

```bash
go test ./... -v
```

Key tests included:
- Unit tests: `analysis`, `cache`, and `server`.
- Table-driven tests for handlers (edge cases and HTTP error mapping).
- Property tests for `analyzeImpl` (clamped sizes to avoid OOM while fuzzing).
- Caching tests for hits/misses and eviction.

CI (GitHub Actions)
-------------------

Workflow at `.github/workflows/ci.yml` runs on PRs and does:
- gofmt check
- go vet
- go test -race ./...
- go test ./...
- go build ./main.go

Troubleshooting & FAQ
---------------------

- Tests hang — property tests may generate large inputs; run with `-timeout` during debug.
- Prometheus AlreadyRegisteredError — use `cache.RegisterMetrics` with a test registry: `prometheus.NewRegistry()`.
- Response size issues — configure `MAX_BODY_SIZE_BYTES`.
