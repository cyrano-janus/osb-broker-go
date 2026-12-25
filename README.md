# OSB Broker — a generic service broker for Kubernetes operators

[![Go](https://img.shields.io/badge/go-1.26-blue.svg)](https://golang.org)
[![OSB API](https://img.shields.io/badge/OSB%20API-2.17-green.svg)](https://github.com/openservicebrokerapi/servicebroker/blob/v2.17/spec.md)
[![License](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

> [Deutsch](README.de.md) · Leading version: German

One hardened process exposes Kubernetes operators through the Open Service
Broker API. A new service is a YAML file, not a new broker: no code per
service, no external database.

**Five services are offered** — PostgreSQL, PostgreSQL with pgvector, RabbitMQ,
OpenSearch and S3 through SeaweedFS — all of them proven end to end against
a running operator. The
catalogue grows along a named demand, not along what is possible: a service is
added when a concrete workload asks for it **and** its operator satisfies the
three-part pattern. Why that is so is in
[ADR 0008](docs/en/adr/0008-depth-over-breadth.md).

**Every offering states what it delivers.** `cnpg-pgvector`, for instance, names
the PostgreSQL version, the pgvector version and the fact that the extension is
already enabled — right there in the catalogue, so a developer does not have to
look it up in someone else's repository.

**The owner picks the major version.** `cnpg-postgresql` carries three
PostgreSQL majors at once (17, 18, 19), as a parameter `majorVersion` with
default 18; moving is a `cf update-service` and an in-place upgrade, measured
at about a minute of downtime. The minor is maintained by the platform
operator through the operator's image catalogue, without asking the owner.
How the window moves is in
[postgres-major-versions.md](docs/en/postgres-major-versions.md), the decision
in [ADR 0012](docs/en/adr/0012-postgres-version-window.md).

The effort therefore goes into depth: a plan **enforces** its sizes
(`parameterLimits`, published as the plan's OSB schema too), a production plan
does not lose its data to a keystroke (`retainOnDeprovision`), and the
inventory is broken down by offering and plan.

**A changed definition reaches existing instances too.** The broker reads
definitions at start-up; a per-plan `maintenanceInfo` offers running ones
against them periodically. It never deletes and never creates — what it cannot
resolve it reports rather than tidies away.

**The catalogue says what the broker can do — and only that.** It is the only
thing a marketplace sees of the broker before it uses it: every offering and
every plan carries its display block, every plan states explicitly whether it is
free, and every promise is held against the behaviour. A plan change no
definition promises is `422` rather than a silent change. What is still missing
— backup, point-in-time recovery, upgrades of existing instances — is stated
plainly in [target-platforms.md](docs/en/target-platforms.md).

## Status

**As of 2026-11-29.** Tagged is **v0.7.1** (2026-10-31, a security release:
toolchain go1.26.10, `govulncheck` reports nothing). On `main` beyond that:
`cnpg-postgresql` with PostgreSQL 17, 18 and 19
([ADR 0012](docs/en/adr/0012-postgres-version-window.md), rolled out and
measured on the development platform) and the decision that there is one
broker per cluster, not per service
([ADR 0013](docs/en/adr/0013-broker-per-cluster.md)). What is verified and
what is not: [target-platforms.md](docs/en/target-platforms.md); the known
mines: [known-issues.md](docs/en/known-issues.md).

**Next**, in this order:

| Item | What it depends on |
|---|---|
| `planUpdateable` on `cnpg-postgresql` | Only the promise in the definition is missing; `small → large` is proven against real CAPI. Decidable today |
| Asynchronous update | On a major switch CF reports `update succeeded` after 6 s while the database is down for another 45 s. The broker answers synchronously; `202` plus `last_operation` is the protocol's way |
| Maintenance window in the catalogue | Large instances with replicas take hours to re-clone; the catalogue says "about a minute" |
| `cnpg-pgvector` without a version window | There is no pgvector image for PostgreSQL 19 (ghcr.io, 2026-11-22) |
| Operation on a target system | Target namespace, trust anchor, network path — needs a real TAS, not verifiable here |

## What this is built for

| Role | System |
|---|---|
| **Target platform** | production Cloud Foundry |
| **Target platform** | Tanzu TAS |
| **Target platform** | external marketplaces with an OSB integration |
| **Development platform** | real Cloud Foundry on kind — a test rig, not a target system |

The broker is verified against real Cloud Foundry on kind — the same software
(`cloud_controller_ng`) a target system runs. What is proven there about the
**protocol** holds on TAS too.

It says nothing about **operations**: the broker sits in the same cluster as the
platform there, on a target system it runs separately. Target namespace, trust
anchor and network path are open, and the target namespace is an exclusion
criterion — Cloud Foundry creates no Kubernetes namespace per space, yet the
broker derives one from it. The evidence in detail, and what follows from it:
[docs/en/target-platforms.md](docs/en/target-platforms.md).

## The approach

One engine, N ServiceDefinitions: one codebase, configuration instead of code.

```
  Cloud Foundry / TAS / OSB client
            │  OSB 2.17 over HTTPS
            ▼
  ┌──────────────────────────────────────────┐
  │  osb-broker-go                            │
  │  ServiceDefinition (YAML) ──▶ operator CR │
  │  state in dedicated CRDs                  │
  └──────────────┬───────────────────────────┘
                 ▼
   CloudNativePG · RabbitMQ · further operators
```

An operator can be integrated if it provides three things: a CRD for instances,
credentials as a secret, and a status field for readiness.

## Quickstart

Without a cluster, for a look at the catalogue:

```bash
go build -o broker .
DEFINITIONS_DIR=./definitions \
BROKER_AUTH_USER=dev BROKER_AUTH_PASSWORD=dev \
./broker &

curl -s -u dev:dev -H 'X-Broker-API-Version: 2.17' \
  http://localhost:8080/v2/catalog | jq '.services[].name'
```

With a cluster, against real operators — the development platform in the
neighbouring repository `cfk8s-platform` builds everything declaratively:

```bash
cd ../cfk8s-platform
make cf-up       # Cloud Foundry on kind
make deps pki    # cert-manager, platform CA
make services    # backing service operators
make broker      # build the image, load it into kind, roll it out via Helm
make register    # register with Cloud Foundry

cf marketplace
cf create-service cnpg-postgresql small my-db
cf create-service-key my-db k1
```

The state CRDs have to be installed before the first start:

```bash
kubectl apply -f deploy/crds/
```

In detail in
[docs/en/how-to/local-development.md](docs/en/how-to/local-development.md).

## Documentation

| If you want to know … | read |
|---|---|
| what the broker is built for | [target-platforms.md](docs/en/target-platforms.md) |
| how the layers fit together | [architecture.md](docs/en/architecture.md) |
| how a service is described | [service-definitions.md](docs/en/service-definitions.md) |
| which PostgreSQL versions exist and how the window moves | [postgres-major-versions.md](docs/en/postgres-major-versions.md) |
| how to integrate a new operator | [how-to/add-a-service.md](docs/en/how-to/add-a-service.md) |
| how to develop and test locally | [how-to/local-development.md](docs/en/how-to/local-development.md) |
| why something is not working | [how-to/debugging.md](docs/en/how-to/debugging.md) |
| which endpoints exist and where they deviate | [reference/osb-api.md](docs/en/reference/osb-api.md) |
| which knobs there are | [reference/configuration.md](docs/en/reference/configuration.md) |
| which mines are lying around | [known-issues.md](docs/en/known-issues.md) |
| why something was decided this way | [docs/en/adr/](docs/en/adr/0001-kubernetes-as-state-store.md) |
| how to contribute | [CONTRIBUTING.md](CONTRIBUTING.md) |

Machine-readable and embedded in the binary:
[`docs/openapi.yaml`](docs/openapi.yaml) and
[`schemas/service-definition.schema.json`](schemas/service-definition.schema.json),
served at runtime under `/openapi.yaml` and
`/schemas/service-definition.schema.json` without authentication.

## Shipped definitions

| File | Operator | State |
|---|---|---|
| `cnpg-postgresql.yaml` | CloudNativePG | verified end to end |
| `rabbitmq-cluster.yaml` | RabbitMQ cluster operator | verified end to end |
| `cnpg-pgvector.yaml` | CloudNativePG | verified end to end, down into the database |
| `opensearch-cluster.yaml` | OpenSearch Kubernetes Operator | plans `dev` and `prod` accepted through Cloud Foundry on the development platform (provision, readiness, bind, HTTPS access, unbind, deprovision); TLS login from a CF app not checked |
| `seaweedfs-s3.yaml` | seaweedfs-operator | one bucket per instance in a shared SeaweedFS of the platform; accepted through Cloud Foundry on the development platform (provision, bind, write/read from a CF app, separation of instances, quota, update, unbind, deprovision of both plans) |

**Four more sit under `definitions/unsupported/` and are not loaded** — Redis
and Redpanda because their licence forbids offering the software as a managed
service, MinIO because it is AGPLv3 and unmaintained since late 2025, Valkey
because its operator creates no credentials secret and a bind would therefore
need a manual step by the operator. The reasoning per case is
in [definitions/unsupported/README.md](definitions/unsupported/README.md); what
makes an operator usable at all is in
[service-definitions.md](docs/en/service-definitions.md).

## License

MIT — see [LICENSE](LICENSE).
