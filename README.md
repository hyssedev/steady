<h1 align="center">Steady</h1>

<p align="center">A small, self-hosted uptime monitor and status page. One Go binary, one SQLite file, one config file.</p>

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/screenshot-dark.png">
    <img src="docs/screenshot-light.png" alt="Steady status page with five services, each with a 90 day availability bar" width="720">
  </picture>
</p>

<p align="center">
  <a href="LICENSE"><img alt="License" src="https://img.shields.io/github/license/hyssedev/steady"></a>
  <img alt="Go version" src="https://img.shields.io/github/go-mod/go-version/hyssedev/steady">
  <a href="https://github.com/hyssedev/steady/commits/main"><img alt="Last commit" src="https://img.shields.io/github/last-commit/hyssedev/steady/main"></a>
</p>

## What is Steady?

Steady checks your URLs on a schedule, stores every result, and serves a clean status page with the last 90 days of
availability. It is built to be small and boring: no external database, no JavaScript framework, nothing to configure
except a YAML file.

It is young. Monitors come from the config file, the page is read-only, and there is no published Docker image or alerting yet.
See [what is planned](#roadmap).

## Features

- **Status page** with a status dot, latest response time, 90 day uptime and a 90 day availability bar per service
- **Monitor counts** in the header: how many monitors there are, how many are down and how many are not checked yet
- **Live updates**: the page refreshes itself every 10 seconds, and pauses while the tab is hidden
- **Light and dark** themes that follow your system setting, with a switch to pick one
- **Single static binary**: templates and assets are embedded, SQLite is pure Go, builds with `CGO_ENABLED=0`
- **Efficient writes**: results are batched into one transaction instead of one write per check
- **Graceful shutdown**: running checks are cancelled, so a stop takes a fraction of a second even while a site
  hangs, and pending results are saved before the process exits

## Quick start

You need [Go](https://go.dev/dl/) (the version in `go.mod`).

```sh
git clone https://github.com/hyssedev/steady.git
cd steady
```

Create a `config.yaml` in the working directory:

```yaml
listen: ":8080"
interval: 30s
timeout: 5s

monitors:
  - name: Website
    url: https://example.com
  - name: API
    url: https://api.example.com/health
```

Run it and open <http://localhost:8080>:

```sh
go run ./cmd/steady
```

Or build a binary first:

```sh
go build -o steady ./cmd/steady
./steady
```

Steady creates `steady.db` next to where it runs, if it does not exist yet.

### Docker

Build the image and run it with your `config.yaml` mounted read-only. The history lives in the `steady-data` volume,
so it survives container updates:

```sh
docker build -t steady .
docker run -d --name steady -p 8080:8080 \
  -v steady-data:/data \
  -v ./config.yaml:/data/config.yaml:ro \
  steady
```

The config's `listen` must be `":8080"` (all interfaces), not `localhost`, or the page is unreachable from outside the
container.

## Configuration

Steady reads `config.yaml` from the working directory. Unknown keys are rejected, and every problem is reported at once.

| Key         | Required | Default     | Description                                                           |
| ----------- | -------- | ----------- | --------------------------------------------------------------------- |
| `listen`    | yes      |             | Address of the status page, for example `":8080"`                     |
| `interval`  | yes      |             | Time between checks of each monitor, for example `30s` or `1m`        |
| `timeout`   | yes      |             | How long a check may take before it counts as failed                  |
| `database`  | no       | `steady.db` | Path of the SQLite file                                               |
| `workers`   | no       | `3`         | Number of concurrent checks, between 1 and 64                         |
| `log_level` | no       | `info`      | `debug`, `info`, `warn` or `error`; `debug` also logs every request   |
| `retention_days` | no  | `90`        | Days of checks to keep, between 1 and 3650; older checks are deleted  |
| `page_size` | no       | `10`        | Monitors per page on the status page, between 1 and 500               |
| `monitors`  | yes      |             | List of `name` and `url`; names and URLs must be unique, http or https only, no credentials in the URL |

A monitor is identified by its URL. Removing it from the config hides it from the page but keeps its history, and adding
the same URL back brings the history back. Changing a URL starts a new monitor.

### What counts as up

A check sends a `GET` request. A response with a status from 200 to 399 is up. Anything else is a failure: a 4xx or 5xx
status, a timeout, a refused connection or a DNS error. Redirects are followed, and the final response decides.

### Uptime and the bars

- Days are UTC days, and the window is the last 90 days including today.
- Uptime is successful checks divided by all checks in that window, rounded down so an outage never reads as 100%.
- A bar is green with no failures, amber with some failures, and red when 5% or more of that day's checks failed.
  Grey means no checks that day.

### Capacity

Each worker runs one check at a time, so a rough limit is `workers × interval ÷ average check time` monitors. With the
default 3 workers and checks of about 150 ms, that is around 570 monitors at a 30 second interval. A site that never
answers holds a worker until `timeout`, so raise `workers` if you monitor many slow or unreliable sites.

## How it works

```mermaid
flowchart LR
    S[Scheduler] --> W[Workers]
    W --> B[Batch writer]
    B --> D[(SQLite)]
    D --> P[Status page]
```

A scheduler keeps the next due time of every monitor in a min-heap and spreads the first checks across one interval, so
they do not all fire at once. Due monitors go to a pool of workers that make the HTTP requests. Results go through a
bounded queue to a single writer that saves them in batches (100 results or one second, whichever comes first). In the
same transaction it keeps a count of checks and failures per monitor per day, and the status page reads those counts, so
a page load costs the same however much history is stored. Checks and day counts older than `retention_days` are
deleted at startup and then every hour, in small batches so check writes are not held up.

## Development

```sh
go build ./...
go vet ./...
go test -race -count=1 ./...
golangci-lint run
```

The code is organised by responsibility:

```
cmd/steady/          entrypoint, wiring, graceful shutdown
internal/config/     YAML config loading and validation
internal/database/   SQLite schema and queries
internal/monitor/    domain types
internal/scheduler/  min-heap scheduling of due monitors
internal/worker/     HTTP check workers and the batch writer
internal/retention/  hourly deletion of checks older than the retention window
internal/api/        status page, templates and static assets
```

## Roadmap

Not built yet:

- Incident history, with start, duration and reason
- A page per service with response time charts
- Per-monitor intervals
- Workers that scale with the number of monitors
- Hourly rollups, so long histories take less space
- A published Docker image

## License

[MIT](LICENSE)
