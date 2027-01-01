# Kannon 💥

[![CI](https://github.com/kannon-email/kannon/actions/workflows/ci.yaml/badge.svg?branch=main)](https://github.com/kannon-email/kannon/actions/workflows/ci.yaml)

![Kannon Logo](assets/kannonlogo.png?raw=true)

A **Cloud Native SMTP mail sender** for Kubernetes and modern infrastructure.

> [!NOTE]
> Due to limitations of AWS, GCP, etc. on port 25, this project will not work on cloud providers that block port 25.

---

## Table of Contents

- [Features](#features)
- [Architecture](#architecture)
- [Quickstart](#quickstart)
- [Configuration](#configuration)
- [Database Schema](#database-schema)
- [API Overview](#api-overview)
- [Sending Mail](#sending-mail)
- [Deployment](#deployment)
- [Domain & DNS Setup](#domain--dns-setup)
- [Testing & Demo Mode](#testing--demo-mode)
- [Development & Contributing](#development--contributing)
- [License](#license)

---

## Features

- Cloud-native, scalable SMTP mail sending
- HTTP API for sending HTML and templated emails, speaking Connect, gRPC and gRPC-Web on a single port
- DKIM signing and SPF-friendly delivery
- Per-recipient templating (custom fields), attachments and custom `To` / `Cc` headers
- Open and click tracking, governed by a per-Domain / per-Batch / per-Recipient [Tracking Policy](docs/adr/0003-tracking-policy-ceiling-defaults-and-intake-resolution.md)
- RFC 8058 one-click unsubscribe for your own unsubscribe endpoint
- API Keys per Domain (hashed at rest, expirable, revocable)
- Statistics and analytics, persisted and queryable over the API
- Template management (CRUD via API)
- Standalone mode with embedded NATS, and a Kubernetes-ready deployment
- Postgres-backed persistence

**Planned:**

- Multi-node sending
- Advanced analytics dashboard

## Architecture

A single `SendHTML` / `SendTemplate` API call creates one **Batch** with N **Deliveries** (one per Recipient). Deliveries flow through the Pool, are built into **Envelopes** by the Dispatcher, and transmitted by the SMTPSender. See [`CONTEXT.md`](./CONTEXT.md) for the full shared language (Batch, Recipient, Delivery, Envelope, Domain, Template) and the per-Delivery outcome state machine (Validated → Delivered / Bounced, plus Opened / Clicked engagement events).

Kannon is composed of several microservices and workers:

- **REST API**: the primary API under `/v1` (Domains, Templates, API Keys, Batches, Deliveries, stats), on a listener of its own (`api.rest_port`).
- **Mailer API**: server that accepts `SendHTML` / `SendTemplate` and creates Batches with N Deliveries; together with the **Admin API** (Domains, Templates, API Keys), the **Stats API** and a **health** service, it forms the deprecated Connect surface on `api.port`.
- **Validator**: Pulls Deliveries with status `to_validate`, validates the recipient address, and either schedules or rejects them.
- **Dispatcher**: Pulls scheduled Deliveries, builds DKIM-signed Envelopes, and publishes them to NATS. Also consumes delivery / bounce / error events and updates Delivery state.
- **SMTPSender**: Consumes Envelopes from NATS, performs the outbound SMTP transmission, and publishes Delivered / Bounced / transient-error stats.
- **SMTPServer**: Inbound SMTP listener for bounce / DSN traffic from remote mail systems; publishes asynchronous Bounced events to NATS.
- **Tracker**: HTTP server for open and click tracking. Verifies signed tokens, redirects clicks, serves the tracking pixel, and emits Opened / Clicked events.
- **Stats**: Consumes all `kannon.stats.*` events, persists them, and prunes them once past the retention window.

All components can be enabled/disabled via CLI flags or config.

> **See [`ARCHITECTURE.md`](./ARCHITECTURE.md) for a full breakdown of modules, NATS streams, topics, consumers, and message flows.**

```mermaid
flowchart TD
    subgraph Core
        API["API (Mailer / Admin / Stats / HZ)"]
        SMTPServer["SMTPServer (inbound DSN/bounce)"]
        SMTPSender["SMTPSender (outbound)"]
        Dispatcher["Dispatcher"]
        Validator["Validator"]
        Tracker["Tracker (open/click)"]
        Stats["Stats"]
    end
    DB[(PostgreSQL)]
    NATS[(NATS)]
    API <--> DB
    Dispatcher <--> DB
    SMTPSender <--> DB
    Validator <--> DB
    Stats <--> DB
    API <--> NATS
    SMTPSender <--> NATS
    Dispatcher <--> NATS
    SMTPServer <--> NATS
    Stats <--> NATS
    Validator <--> NATS
    Tracker <--> NATS
```

## Quickstart

### Prerequisites

- Go 1.27.0+ (see [`mise.toml`](mise.toml))
- Docker (optional, for containerized deployment)
- PostgreSQL database
- NATS server (optional — embedded mode available in standalone command)

### Standalone Mode (Recommended for Development/Testing)

Run all Kannon components in a single process with embedded NATS (only PostgreSQL required):

```sh
git clone https://github.com/kannon-email/kannon.git
cd kannon
go build -o kannon .
./kannon migrate main --config ./config.yaml   # create/upgrade the schema
./kannon standalone --config ./config.yaml
```

This mode:

- Runs all components (API, SMTPServer, SMTPSender, Dispatcher, Validator, Tracker, Stats)
- Embeds NATS server (no external NATS required)
- Ideal for development, testing, or single-server deployments
- Still requires a PostgreSQL database

> **Note:** the schema is never migrated automatically at boot. Run `kannon migrate main` once against a fresh database, and after every upgrade that ships a migration.

### Local Run (Manual Component Selection)

Name the components you want in the config file:

```yaml
services:
  api:
    enabled: true
  smtp:
    enabled: true
  sender:
    enabled: true
  dispatcher:
    enabled: true
```

```sh
git clone https://github.com/kannon-email/kannon.git
cd kannon
go build -o kannon .
./kannon --config ./config.yaml
```

> **Note:** This mode requires an external NATS server configured in your config file (or `use_embedded_nats: true`).

### Docker Compose

See [`examples/docker-compose/`](examples/docker-compose/) for ready-to-use files. The compose file runs the migration as a separate `migrator` service before starting Kannon.

```sh
export KANNON_ADMIN_TOKEN=$(openssl rand -hex 32)
docker compose -f examples/docker-compose/docker-compose.yaml up
# or: make docker-up
```

The stack ships no default admin token: Compose refuses to start until `KANNON_ADMIN_TOKEN` is set.

- Edit `examples/docker-compose/kannon.yaml` to configure your environment.

### Makefile Targets

- `make test` — Run unit and integration tests (`go test ./... -race -short`)
- `make test-e2e` — Run the end-to-end suite in [`e2e/`](e2e/) (needs Docker)
- `make bench` — Run benchmarks
- `make generate` — Generate DB (`sqlc`) and proto (`buf`) code
- `make lint` — Run `golangci-lint` and the deadcode check
- `make docker-up` — Bring up the example Docker Compose stack

## Configuration

Kannon reads one YAML file. Every setting lives there — including which components the process runs — and any value can be taken from the environment by naming the variable it should come from:

```yaml
database_url: env://KANNON_DATABASE_URL             # required: refuses to boot when unset
nats_url: env://KANNON_NATS_URL:-nats://nats:4222   # with a fallback
services:
  stats:
    enabled: env://KANNON_ENABLE_STATS:-false
```

- `env://NAME` is required: a process whose variable is not set refuses to boot, naming both the key and the variable.
- `env://NAME:-default` falls back, and treats a variable set to the empty string as unset — POSIX `${NAME:-default}`.
- The reference must be the whole value: `https://env://HOST/v1` is left alone, and a literal is escaped as `\env://NAME`.
- A misspelled reference is refused rather than taken literally: `env:/NAME`, `ENV://NAME`, `env://my-name` and `env://NAME:default` (the default is introduced by `:-`) all stop the boot with a message, instead of handing the code the text you wrote.

That is what makes a single file describe a whole installation: every Deployment mounts the same ConfigMap and differs only in the variables it sets. See [`k8s/deployment.yaml`](k8s/deployment.yaml) and [`examples/docker-compose/kannon.yaml`](examples/docker-compose/kannon.yaml).

The file is `--config <path>`, defaulting to `$HOME/.kannon.yaml`.

**Which components run** — under `services`, all of them off unless enabled:

| YAML key                      | Description                                                        |
| ----------------------------- | ------------------------------------------------------------------ |
| `services.api.enabled`        | API server (Mailer, Admin, Stats) — requires `api.admin_token`      |
| `services.smtp.enabled`       | Inbound SMTP server — requires `bounce.secret`                     |
| `services.sender.enabled`     | Sender worker                                                      |
| `services.dispatcher.enabled` | Dispatcher worker — requires `bounce.secret`                       |
| `services.validator.enabled`  | Validator worker                                                   |
| `services.tracker.enabled`    | Tracker worker (opens, clicks, bounces)                            |
| `services.stats.enabled`      | Stats worker                                                       |
| `services.audit.enabled`      | Audit writer — needs `audit.enabled` as well, see below             |

A process with nothing enabled refuses to boot rather than exit as if it had done its job, and a misspelled name under `services` is refused rather than ignored.

**Top-level options**:

| YAML key            | Type   | Default    | Description                                                        |
| ------------------- | ------ | ---------- | ------------------------------------------------------------------ |
| `database_url`      | string | (required) | PostgreSQL connection string                                       |
| `nats_url`          | string | (required) | NATS server URL — not needed when NATS is embedded                 |
| `use_embedded_nats` | bool   | false      | Run an in-process NATS server. `kannon standalone` forces this on  |
| `debug`             | bool   | false      | Enable debug logging                                               |

**Metrics** — every process that runs a component serves Prometheus metrics on a listener of its own:

| YAML key          | Type | Default | Description                                                                                   |
| ----------------- | ---- | ------- | --------------------------------------------------------------------------------------------- |
| `metrics.enabled` | bool | true    | Serve `GET /metrics`. `false` opens no listener                                               |
| `metrics.port`    | int  | 9090    | Metrics listen port; must differ from `api.port`, `api.rest_port`, `api.health_port` and `tracker.port` in a process running them |

Metrics carry no `domain` label: per-Domain figures are in the Stats API. Keep the port off public networks. See [ADR 0018](./docs/adr/0018-metrics-are-prometheus-on-a-dedicated-listener-with-no-tenant-label.md).

**Per-component options**, under their own section:

| YAML key                     | Type     | Default        | Description                                      |
| ---------------------------- | -------- | -------------- | ------------------------------------------------ |
| `api.port`                   | int      | 50051          | Connect, gRPC and gRPC-Web API listen port       |
| `api.rest_port`              | int      | 8081           | REST API (`/v1`) listen port; must differ from `api.port` |
| `api.health_port`            | int      | 8082           | Internal readiness check (`GET /health`) listen port; do not publish it. Must differ from the other API ports |
| `api.max_payload`            | size     | 500Ki          | Max Batch content (subject + HTML + base64 attachments, after field substitution); larger is refused with `message_too_large`, per Recipient when its own fields push it over. Set to ~70% of the NATS server's `max_payload` |
| `sender.hostname`            | string   | (required)     | Hostname announced for outgoing mail             |
| `sender.max_jobs`            | int      | 10             | Max parallel sending jobs                        |
| `sender.demo_sender`         | bool     | false          | Enable demo sender mode for testing              |
| `sender.allow_private_destinations` | bool | false | Deliver to MX hosts on loopback, private, shared (CGNAT), link-local or unspecified addresses (see below) |
| `smtp.address`               | string   | `:25`          | Inbound SMTP server listen address               |
| `smtp.domain`                | string   | localhost      | Inbound SMTP server domain                       |
| `smtp.read_timeout`          | duration | 10s            | SMTP read timeout                                |
| `smtp.write_timeout`         | duration | 10s            | SMTP write timeout                               |
| `smtp.max_payload`           | size     | 1Mi            | Max SMTP message size                            |
| `smtp.max_recipients`        | int      | 50             | Max recipients per inbound SMTP message          |
| `tracker.port`               | int      | 8080           | Open/click tracking HTTP server port             |
| `stats.retention`            | duration | 8760h (1 year) | How long raw per-Delivery stats are kept         |
| `stats.aggregated_retention` | duration | 8760h (1 year) | How long the hourly per-Domain counters are kept |
| `audit.enabled`              | bool     | false          | Record every authorization decision (see below)  |
| `audit.retention`            | duration | 720h (30 days) | How long an Audit Record is kept                 |

A *size* is written as a Kubernetes quantity: `5Mi`, `500Ki`, `1Gi` (powers of 1024), `5M`, `500k`, `1G` (powers of 1000), or a bare number of bytes.

> [!NOTE]
> The sender refuses to open an SMTP session with any address on loopback (`127.0.0.0/8`, `::1`), a private range (`10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16`, `fc00::/7`), the shared address space of carrier-grade NAT (`100.64.0.0/10`), link-local (`169.254.0.0/16`, `fe80::/10`) or the unspecified address, or with an IPv6 address that embeds such an IPv4 address (NAT64 `64:ff9b::/96`, IPv4-compatible `::a.b.c.d`, 6to4 `2002::/16`) or lies in the local-use NAT64 prefix `64:ff9b:1::/48`, whether it came from an MX record, the A/AAAA fallback or an address literal. The check runs on the address actually dialed, so a name that resolves differently by the time of the connection (DNS rebinding) is caught too. Such a Delivery bounces permanently, with a reason naming the refused address, and is not retried. Set `sender.allow_private_destinations: true` only for tests or when Kannon relays through a self-hosted MX on a private network.

**Access control**:

| YAML key          | Type   | Default    | Description                                                     |
| ----------------- | ------ | ---------- | --------------------------------------------------------------- |
| `api.admin_token` | string | (required) | Credential authenticating the Admin API and both Stats APIs; at least 32 characters, see below |

> [!IMPORTANT]
> Write `admin_token: env://KANNON_ADMIN_TOKEN` and keep the value in a Secret rather than in the ConfigMap holding the rest of the file. It is required whenever `services.api.enabled` is set: a process asked to serve the API without it refuses to boot, rather than come up answering every Admin and Stats request with `unauthenticated`. Workers that do not serve the API need no token. A token shorter than 32 characters, or a known placeholder such as `change-me`, `changeme`, `admin` or `secret`, is refused at boot too: generate the value with `openssl rand -hex 32`.

> [!WARNING]
> The admin token is a single shared secret that authorizes **everything on every Domain** — creating Domains, minting API Keys, rewriting Templates and reading any Domain's per-Delivery statistics. It names no operator, so an Audit Record can only say that a holder acted, and it is revoked by changing it and restarting. Give it to as few callers as possible, and keep the API listener off untrusted networks.

| YAML key        | Type   | Default    | Description                                                           |
| --------------- | ------ | ---------- | --------------------------------------------------------------------- |
| `bounce.secret` | string | (required) | Signs bounce return paths; at least 32 characters, see below          |

> [!IMPORTANT]
> Every Envelope's return path carries an HMAC over the Recipient and Batch it names, and the inbound SMTP server reports a DSN only when it is addressed to a return path that verifies. Without it anyone who can reach port 25, and knows a Batch ID — which every recipient of the Batch does — could drop any other Recipient's queued Delivery and record a bounce against any address. The dispatcher signs and the smtp server verifies, so both need the **same** value, and both refuse to boot without it. Write `secret: env://KANNON_BOUNCE_SECRET` and generate the value with `openssl rand -hex 32`. Changing it invalidates the return paths of messages already sent, so their late bounces are no longer reported.

**Audit trail** (off by default):

Set `audit.enabled` and run a process with `services.audit.enabled`, and Kannon writes an **Audit Record** for every authorization decision it reaches — permitted, refused, and the case where nothing authenticated a request that reached a guarded operation. Records land in the `audit_records` table and are deleted automatically, hourly, once older than `audit.retention`. Decisions also go on the NATS subjects `kannon.audit.allowed` and `kannon.audit.denied`, so refusals can be alerted on without querying the table.

Both halves are needed, and they are not the same key: `audit.enabled` is the feature — whether decisions are published at all — while `services.audit.enabled` is the writer that turns them into rows. `audit.enabled` alone publishes Records that nobody writes down, and they expire off the stream after seven days — the API logs a warning when it sees that happening. The writer alone consumes nothing, and says so and stops rather than idling. Leave `audit.enabled` unset and nothing is collected at all: the API process does not even connect to NATS on account of the feature.

An Audit Record holds the identifier of the credential that acted, the Action, the Resource path, the outcome, the instant, the Grants the credential held, and — when the request carried an `X-Kannon-Attribution` header — the person that header named. **That claim is personal data**, which is why its retention is yours to set. The caller's IP address is deliberately **not** collected. Kannon never reads this table back, so nothing in it can influence an authorization decision. See [ADR 0010](./docs/adr/0010-every-authorization-decision-becomes-an-audit-record.md).

- See [`examples/docker-compose/kannon.yaml`](examples/docker-compose/kannon.yaml) for a full example.

### Migrating from `K_` variables and `--run-*` flags

Both are **removed** — see [ADR 0012](./docs/adr/0012-the-deprecated-configuration-surfaces-are-removed.md). A `--run-*` flag left on a command line is now refused as an unknown flag; a `K_` variable sets nothing, with no warning, so check for them before upgrading.

| Was                                                 | Now                                                         |
| --------------------------------------------------- | ----------------------------------------------------------- |
| `--run-stats`                                       | `services.stats.enabled: true`                              |
| `--run-verifier`, `--run-bounce`                    | `services.validator.enabled`, `services.tracker.enabled`    |
| `K_DATABASE_URL=…` in the environment               | `database_url: env://K_DATABASE_URL` in the file             |
| `K_API_ADMIN_TOKEN=…`                               | `api.admin_token: env://K_API_ADMIN_TOKEN`                   |
| the `bump:` section, `K_BUMP_PORT`                  | `tracker.port`                                              |

The variable does not have to be renamed: the file can go on referring to whatever the deployment already sets. What changes is that the reference is written down, so which settings come from the environment is visible in one place — and it works for **every** key, where the `K_` prefix only ever reached the four top-level ones plus `K_API_ADMIN_TOKEN`. `K_API_PORT`, `K_SENDER_HOSTNAME` and `K_TRACKER_PORT` were silently ignored for as long as they existed.

## Database Schema

Kannon requires a PostgreSQL database, migrated with [dbmate](https://github.com/amacneil/dbmate) via `kannon migrate main`. Main tables (physical names retained for backward compatibility; see [`CONTEXT.md`](./CONTEXT.md) for the corresponding domain entities):

- **domains**: Registered sender Domains (domain name + Tracking Policy ceiling)
- **dkim_keys**: The DKIM Keys of each Domain, one of which signs its mail
- **api_keys**: API Keys for authentication (multiple keys per Domain; hashed at rest, expirable, revocable)
- **messages**: One row per **Batch** — subject, Sender, template reference, attachments, custom headers, Tracking Policy (legacy table name; the entity is a Batch). A REST Batch is deleted with its history, 30 days after it completes; a Mailer API Batch, which has no history, 30 days after intake once none of its Deliveries is left in the Pool
- **sending_pool_emails**: The Pool — one row per **Delivery** (recipient, scheduled time, retry count, per-recipient fields, frozen Tracking Policy). Rows are deleted on terminal outcomes
- **templates**: Persistent and Transient Templates owned by a Domain
- **stats**: Per-Delivery outcome events (Validated / Rejected / Delivered / Bounced / Opened / Clicked), pruned by `stats.retention`
- **aggregated_stats**: Per-Domain hourly event counters, pruned by `stats.aggregated_retention` — the only record of events collected in anonymous tracking mode
- **stats_keys**: Signing keys for tracking tokens
- **audit_records**: One row per authorization decision — written only when `audit.enabled`, never read by Kannon, pruned by `audit.retention`

See [`db/migrations/`](./db/migrations/) for full schema and migrations.

## API Overview

Kannon serves its APIs on two HTTP listeners, so each can be exposed on its own, and a readiness check on a third, internal one:

- **REST API** (`api.rest_port`, default `8081`): the primary API under `/v1`. It publishes its OpenAPI contract unauthenticated at `GET /v1/openapi.yaml`. The same API is still served under the deprecated `/v1beta1` prefix, which will be removed; move clients to `/v1`.
- **Health** (`api.health_port`, default `8082`): `GET /health` answers 200 `{"status":"ready"}` when the database and NATS checks pass and 503 `{"status":"unavailable"}` otherwise, with no detail. It is meant for probes inside the cluster: keep the port off every Ingress and HTTPRoute.
- **Connect APIs** (`api.port`, default `50051`): the deprecated Mailer, Admin and Stats services, built with [Connect](https://connectrpc.com) and serving the Connect, gRPC and gRPC-Web protocols over HTTP/1.1 and h2c. The simplest client is plain `curl` with JSON; any gRPC client works too.

> The server does **not** register gRPC server reflection, so tools like `grpcurl` need the schema passed explicitly: `grpcurl -import-path .proto -proto kannon/mailer/apiv1/mailerapiv1.proto …`. The proto sources live in [`.proto/`](.proto/); `proto/` holds the generated Go code.

### Services & Methods

- **Mailer API** — `pkg.kannon.mailer.apiv1.Mailer` ([proto](./.proto/kannon/mailer/apiv1/mailerapiv1.proto))
  - `SendHTML`: Send a raw HTML email
  - `SendTemplate`: Send an email using a stored template
- **Admin API** — `pkg.kannon.admin.apiv1.Api` ([proto](./.proto/kannon/admin/apiv1/adminapiv1.proto))
  - **Domains**: `GetDomains`, `GetDomain`, `CreateDomain`, `SetTrackingPolicy`
  - **Templates**: `CreateTemplate`, `UpdateTemplate`, `DeleteTemplate`, `GetTemplate`, `GetTemplates`
  - **API Keys**: `CreateAPIKey`, `ListAPIKeys`, `GetAPIKey`, `DeactivateAPIKey`
- **Stats API v1** — `kannon.StatsApiV1` ([proto](./.proto/kannon/stats/apiv1/statsapiv1.proto))
  - `GetStats`, `GetStatsAggregated`
- **Stats API v2** — `kannon.stats.apiv2.StatsApiV2` ([proto](./.proto/kannon/stats/apiv2/statsapiv2.proto))
  - `GetAggregatedStats`: hourly buckets served from `aggregated_stats`
- **Health** — `pkg.kannon.admin.apiv1.HZService` ([proto](./.proto/kannon/admin/apiv1/hz.proto))
  - `HZ`: per-dependency status map, `"ok"` or `"unavailable"`; the failure detail goes to the server log

### Authentication

Every API but health authenticates, and each with the credential that fits what it does.

**Admin API and both Stats APIs** — the operator's admin token, in a header of its own:

```
X-Kannon-Admin-Token: <api.admin_token>
```

It authorizes everything on every Domain, so a caller holding it can create Domains, mint API Keys and read any Domain's statistics. A request without it, or with the wrong one, is refused with `unauthenticated`.

> [!NOTE]
> The health service (`pkg.kannon.admin.apiv1.HZService`) stays open: it discloses no tenant data and is polled by probes that carry no credential.

#### Naming who asked

A front-end holding the admin token serves its own people, and Kannon cannot see them. It may name one per request, on the same three surfaces:

```
X-Kannon-Attribution: alice@corp.com
```

The name is **recorded and never consulted**: Kannon has nothing to check it against, so it can no more widen what the request may do than it can be verified. Every operation carrying one is logged as `attributed operation`, with the authenticated credential beside the claim — one was checked and the other was asserted, and the record keeps them apart. The header is optional; sending nothing records the credential alone.

A claim must be at most 256 bytes of UTF-8 with no control characters. A malformed one is refused with `invalid_argument` rather than dropped, so a front-end never believes a name was recorded when it was not. An API Key cannot make a claim at all: the Mailer API does not read the header, and a key resolves to `sender`, which may not name anybody.

**Mailer API** — Basic Auth with a Domain and one of its API Keys:

```
token = base64(<your domain>:<your api key>)
```

Pass it in the `Authorization` header (gRPC metadata):

```
Authorization: Basic <your token>
```

An API Key is shown in full **only** in the `CreateAPIKey` response — it is stored hashed, so a lost key must be replaced rather than recovered.

## Sending Mail

### Bootstrapping a Domain and an API Key

```sh
# Both calls are on the Admin API, so both carry the admin token.
ADMIN_TOKEN='<api.admin_token>'

# 1. Register the sender Domain. The response carries the DKIM public key to publish.
curl -sX POST http://localhost:50051/pkg.kannon.admin.apiv1.Api/CreateDomain \
  -H 'Content-Type: application/json' \
  -H "X-Kannon-Admin-Token: $ADMIN_TOKEN" \
  -d '{"domain":"mail.yourdomain.com"}'

# 2. Mint an API Key for it. `key` is returned once and never again.
curl -sX POST http://localhost:50051/pkg.kannon.admin.apiv1.Api/CreateAPIKey \
  -H 'Content-Type: application/json' \
  -H "X-Kannon-Admin-Token: $ADMIN_TOKEN" \
  -d '{"domain":"mail.yourdomain.com","name":"backend"}'
```

### Example: SendHTML

```sh
TOKEN=$(printf '%s' 'mail.yourdomain.com:<your api key>' | base64)

curl -sX POST http://localhost:50051/pkg.kannon.mailer.apiv1.Mailer/SendHTML \
  -H 'Content-Type: application/json' \
  -H "Authorization: Basic $TOKEN" \
  -d @- <<'JSON'
{
  "sender": { "email": "no-reply@mail.yourdomain.com", "alias": "Your Name" },
  "subject": "Test",
  "html": "<html><body><h1>Hello {{ name }}</h1><p>Plan: {{ plan }}</p></body></html>",
  "recipients": [
    { "email": "user@example.com", "fields": { "name": "Ada" } },
    { "email": "other@example.com", "fields": { "name": "Grace" } }
  ],
  "global_fields": { "plan": "pro" },
  "attachments": [{ "filename": "file.txt", "content": "<base64-encoded-content>" }],
  "headers": { "to": ["team@example.com"], "cc": ["cc@example.com"] },
  "scheduled_time": "2026-01-01T09:00:00Z"
}
JSON
```

Fields worth calling out:

- **`recipients`**: a list of objects, not of strings. Each carries its own `fields` (substituted per Delivery) and, optionally, its own `tracking` policy.
- **`global_fields`**: substituted once into the Batch template, for values shared by every Recipient. Recipient `fields` win where both define a placeholder.
- **`scheduled_time`**: optional RFC 3339 timestamp; the Batch is held in the Pool until then.
- **`tracking`**: optional Batch-level [Tracking Policy](docs/adr/0003-tracking-policy-ceiling-defaults-and-intake-resolution.md). It may only narrow the Domain's ceiling; asking for more fails the call.

The response reports what was actually queued, so a partial send needs no polling:

```json
{
  "messageId": "...",
  "templateId": "...",
  "scheduledTime": "2026-01-01T09:00:00Z",
  "acceptedCount": 1,
  "rejectedCount": 1,
  "rejectedRecipients": [{ "email": "bad@", "reason": "invalid_email" }]
}
```

`reason` is a stable token — `invalid_email`, `tracking_above_ceiling`, `unsupported_tracking_mode`, `unsubscribe_url_unresolved`, `message_too_large` — and the set grows over time, so treat an unrecognised value as a refusal of unknown cause.

#### Headers

The optional `headers` field allows overriding the `To` and adding a `Cc` header on sent emails. The SMTP envelope recipient (actual delivery target) remains the pool recipient, but the visible mail headers will use the values from `headers`:

- **`to`**: Overrides the `To` header displayed in the email client
- **`cc`**: Adds a `Cc` header to the email

This is useful for scenarios where you want the email to appear addressed to a group or alias while delivering to individual recipients.

#### One-click unsubscribe

The optional `one_click_unsubscribe` field carries **your own** unsubscribe
endpoint in the `List-Unsubscribe` and `List-Unsubscribe-Post` headers
(RFC 8058), which the large receivers require of bulk senders. Kannon
personalises the URL, emits it and DKIM-signs it — it never calls it, keeps no
suppression list, and records nothing when a recipient uses it.

```json
{
  "one_click_unsubscribe": {
    "url_template": "https://yourdomain.com/unsub?email={{ email }}"
  }
}
```

- The URL must be **https**; `mailto:` and plain `http` are refused, and a
  malformed template fails the whole call.
- Your endpoint must accept **`POST`** with body `List-Unsubscribe=One-Click`
  and unsubscribe with no confirmation step. Setting this field asserts that,
  and Kannon cannot check it for you.
- `{{ field }}` placeholders are substituted per recipient and
  **percent-encoded**, so pass raw values. `email` is always available and holds
  the recipient's address unless you pass a field of that name yourself.
- A recipient whose fields leave a placeholder unresolved is refused on its own,
  with reason `unsubscribe_url_unresolved`, while the rest of the send proceeds.

State it per send: it is deliberately not a per-domain default, since an
unsubscribe header does not belong on a password reset or a receipt.

#### Reply-To

A REST Batch (`POST /v1/domains/{domain}/batches`) may state where replies
should go, for mail sent from an address with no inbox behind it:

```json
{
  "from": { "email": "noreply@yourdomain.com", "name": "Your App" },
  "reply_to": { "email": "support@yourdomain.com", "name": "Support" }
}
```

- It is written as given into the `Reply-To` header of every message of the
  Batch; it is not personalised per recipient.
- `email` is a bare address and `name` is optional. Unlike `from`, the address
  need not belong to the sending Domain.
- Without it no `Reply-To` header is written, and replies go to `from`. The
  legacy Mailer API cannot state one.
- `GET` on the Batch returns it as `reply_to`.

#### Link tracking

When the Tracking Policy governing a message allows link tracking, every `<a href="...">` in the HTML is rewritten into a `https://stats.<your-domain>/c/<token>` redirect that records the click and forwards the recipient to the original URL.

A single link can opt out, which is what unsubscribe and preference links usually want:

```html
<a href="https://yourdomain.com/preferences" data-no-track>Manage preferences</a>
```

Such a link is delivered with its `href` exactly as authored, and the `data-no-track` attribute is removed from the delivered HTML — whatever the Tracking Policy says, so it never reaches the recipient even when link tracking is off anyway.

The attribute name is case-insensitive and works by **presence**: any value opts the link out, so `data-no-track`, `data-no-track=""`, `data-no-track="true"` and even `data-no-track="false"` all mean the same thing. To track a link again, remove the attribute.

Links a redirect cannot serve are never rewritten and need no attribute: `mailto:`, `tel:`, `sms:`, and in-page anchors such as `#section`.

#### Open tracking

When the Tracking Policy governing a message allows open tracking, a hidden 1-pixel image is inserted immediately before the closing `</body>` tag, served from `https://stats.<your-domain>/o/<token>`. HTML with no closing tag — a bare fragment such as `<h1>Hello</h1>` — has no end of body to place it at, so it is delivered without an open pixel.

See the [proto files](./.proto/kannon/) for all fields and options.

### Reading statistics

```sh
ADMIN_TOKEN='<api.admin_token>'

# Raw per-Delivery events (v1)
curl -sX POST http://localhost:50051/kannon.StatsApiV1/GetStats \
  -H 'Content-Type: application/json' \
  -H "X-Kannon-Admin-Token: $ADMIN_TOKEN" \
  -d '{"domain":"mail.yourdomain.com","take":50}'

# Hourly aggregates (v2)
curl -sX POST http://localhost:50051/kannon.stats.apiv2.StatsApiV2/GetAggregatedStats \
  -H 'Content-Type: application/json' \
  -H "X-Kannon-Admin-Token: $ADMIN_TOKEN" \
  -d '{"domain":"mail.yourdomain.com"}'
```

## Deployment

### Kubernetes

- See [`k8s/deployment.yaml`](k8s/deployment.yaml) for a starting manifest: a ConfigMap holding the whole configuration, and one pod running every component, exposing the REST API (8081), the Connect APIs (50051), the Tracker (8080) and the inbound SMTP listener (25).
- To split the components across Deployments, mount that same ConfigMap in each of them and set only the `KANNON_ENABLE_*` variables that pod needs — one file describes the installation, and each Deployment says which part of it it is.
- The sender is the component to split out first: it needs no database at all. It is NATS in, SMTP out, NATS out by design ([ADR 0013](docs/adr/0013-the-sender-never-talks-to-the-database.md)), so it scales with outbound volume rather than with database capacity, carries no database credential, and keeps delivering mail Kannon has already accepted while PostgreSQL is unavailable. For a sender pod to run without a `database_url`, write the reference with an empty fallback — `database_url: env://KANNON_DATABASE_URL:-` — since a bare `env://NAME` is required of every process that reads the file, whether or not it ever connects.
- Kannon exits at boot if `--config` points at a file that is not there, and refuses to start if the file enables no component.
- Terminate TLS in front of the Tracker: tracking URLs are always `https://stats.<your-domain>/…` while the Tracker itself serves plain HTTP.

SIGTERM and SIGINT stop the services gracefully. HTTP and inbound SMTP requests have
10 seconds to finish. The sender returns buffered Envelopes that have not started to
JetStream with NAK, and waits for active SMTP transactions and their outcome events
before closing NATS. A send has a shared 120-second budget covering DNS, MX fallback
and TLS fallback. Dependency cleanup has a further 30-second budget; embedded NATS
stops after its client. Keep `terminationGracePeriodSeconds: 180` in sender and
combined deployments, as in the example manifest. Forced termination can still
interrupt an SMTP transaction; SMTP delivery and JetStream acknowledgement are not
atomic.

### Docker Compose

- See [`examples/docker-compose/`](examples/docker-compose/) for local or test deployments.

## Domain & DNS Setup

To send mail, you must register a sender domain and configure DNS. In the records below, `<SENDER_NAME>` is `sender.hostname` from your config, and `<YOUR_DOMAIN>` is the Domain registered through the Admin API:

1. Register a domain via the Admin API (`CreateDomain`) and keep the `dkim_pub_key` it returns
2. Set up DNS records:
   - **A record**: `<SENDER_NAME>` → your server IP
   - **Reverse DNS**: your server IP → `<SENDER_NAME>`
   - **SPF TXT**: `<YOUR_DOMAIN>` → `v=spf1 ip4:<YOUR SENDER IP> -all`
   - **DKIM TXT**: `kannon._domainkey.<YOUR_DOMAIN>` → `k=rsa; p=<dkim_pub_key>`
   - **A record**: `stats.<YOUR_DOMAIN>` → the host serving the Tracker, if you use open/click tracking (tracking URLs are always built as `https://stats.<YOUR_DOMAIN>/…`, and the Tracker serves plain HTTP on `tracker.port`, so terminate TLS in front of it)

> The DKIM selector is fixed to `kannon`.

## Testing & Demo Mode

Kannon includes a **demo sender mode** for testing and development without actually sending emails. This is particularly useful for:

- **Development environments** where you don't want to send real emails
- **Testing email templates** and content without affecting deliverability
- **CI/CD pipelines** where you need to verify email functionality
- **Local development** without SMTP server setup

### Enabling Demo Mode

Set `sender.demo_sender: true` in your config file:

```yaml
sender:
  hostname: kannon.example.com
  max_jobs: 10
  demo_sender: true # Enable demo sender mode
```

Then start Kannon as usual, with `services.api`, `services.sender`, `services.dispatcher`, `services.validator` and `services.stats` enabled:

```sh
./kannon --config ./config.yaml
```

### Demo Sender Behavior

When demo mode is enabled:

- **Emails are not actually sent** — they're processed through the pipeline but not delivered
- **Statistics are still collected** — you can track delivery attempts and errors
- **Error simulation** — a recipient address containing `error` yields a retryable SMTP failure (code 512)
- **Full pipeline testing** — all components (API, validator, dispatcher, sender, stats) work normally
- **Template processing** — HTML templates and custom fields are processed correctly

This mode mocks the SMTP client and does not actually send emails.

**IMPROVEMENTS:**

- mock opens, clicks, etc.
- mock bounce, spam, etc.

### Local Environment for Integration Development

The [`examples/docker-compose/`](examples/docker-compose/) stack is the fastest way to develop against Kannon: it starts PostgreSQL, NATS, a one-shot migrator, and Kannon with every component enabled and `demo_sender: true`.

```sh
export KANNON_ADMIN_TOKEN=$(openssl rand -hex 32)
docker compose -f examples/docker-compose/docker-compose.yaml up -d
```

The REST API is then available at `localhost:8081` and the Connect APIs at `localhost:50051`. Follow [Sending Mail](#sending-mail) to create a Domain, mint an API Key, send, and read the stats back — the whole pipeline runs, statistics are collected, and nothing leaves your machine.

To customise it, edit `examples/docker-compose/kannon.yaml` (Kannon config) or `examples/docker-compose/docker-compose.yaml` (infrastructure), then `docker compose … down && docker compose … up`.

When moving to production, set `demo_sender: false` and make sure outbound port 25 is reachable. Your integration code does not change.

## Development & Contributing

We welcome contributions! Please:

- Use [feature request](.github/ISSUE_TEMPLATE/feature_request.md) and [bug report](.github/ISSUE_TEMPLATE/bug_report.md) templates for issues
- Follow the [pull request template](.github/PULL_REQUEST_TEMPLATE.md)
- Write [Conventional Commits](https://www.conventionalcommits.org/en/v1.0.0/) and title your PR the same way—releases are generated from them (see [Commit Messages](./CONTRIBUTING.md#commit-messages))
- See the [Apache 2.0 License](./LICENSE)
- **Read our [CONTRIBUTING.md](./CONTRIBUTING.md) for guidelines, code style, and the full contribution process.**

### Developer Documentation

- **[CONTEXT.md](CONTEXT.md)** — Shared language: Batch, Recipient, Delivery, Envelope, Domain, Template, and the per-Delivery outcome state machine
- **[ARCHITECTURE.md](ARCHITECTURE.md)** — Detailed technical architecture (modules, NATS streams, topics, consumers, message flows)
- **[REPOSITORY_GUIDE.md](docs/REPOSITORY_GUIDE.md)** — PostgreSQL repository implementation patterns
- **[UPGRADING.md](docs/UPGRADING.md)** — Behaviour changes an existing installation needs to know about, and how to restore the previous behaviour
- **[docs/adr/](docs/adr/)** — Architecture Decision Records, with the alternatives that were rejected
- **[e2e/README.md](e2e/README.md)** — How the end-to-end suite wires real Postgres, NATS and a capturing SMTP server
- **[CLAUDE.md](CLAUDE.md)** — AI assistant guidance for working with the codebase

### Local Development

- Build: `go build -o kannon .`
- Test: `make test`
- End-to-end: `make test-e2e`
- Generate code: `make generate` (`sqlc` + `buf`)
- Lint: `make lint`

### Testing

- Unit and integration tests live next to the code in `internal/`, `pkg/` and `x/`; `make test` runs them with `-race -short`
- Some Postgres integration tests are skipped by `-short`. Other packages such as `internal/db` start Postgres even with `-short`, so `make test` still requires Docker. Packages that test against in-memory repositories, such as `pkg/tracker` and `internal/statssec`, need no Docker.
- **E2E tests** in [`e2e/`](e2e/) exercise the whole sending pipeline with the demo sender

## License

Kannon is licensed under the Apache 2.0 License. See [LICENSE](./LICENSE) for details.
