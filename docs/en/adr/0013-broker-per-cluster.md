# ADR 0013: The broker is per cluster, not per service

> [Deutsch](../../de/adr/0013-broker-per-cluster.md) · Leading version: German

**Status:** accepted · **Affects:** the chart (`definitions.files`, `rbac`, `postgresImageCatalog`), registration with the platform, the boundary between broker and operator version

## Context

Whoever offers several services — PostgreSQL, RabbitMQ, a key-value store, a
secrets store — has to decide how they are spread across Kubernetes clusters.
Three cuts are on the table: one cluster per instance, one cluster per kind of
service, one cluster for everything. The decision hangs on a prior question that
is often answered wrongly: **does every service need its own broker?**

The assumption is natural, because a different operator is rolled out per
service. It does not hold. Measured on 2026-11-29, without a cluster, one
process:

```
$ DEFINITIONS_DIR=./definitions ./broker &
$ curl -s -u dev:dev -H 'X-Broker-API-Version: 2.17' localhost:8080/v2/catalog \
    | jq -r '.services[].name'
cnpg-pgvector
cnpg-postgresql
rabbitmq-cluster
```

One process, one port, one registration, three offerings. That is the design
from [ADR 0002](0002-declarative-service-definitions.md): one engine, N
definitions. A new service is a YAML file and an operator in the same cluster,
not a second deployment.

**What binds the broker to a cluster.** It runs in the cluster of its operators
([ADR 0009](0009-deployment-model.md)) and reaches only that one. The number of
brokers therefore follows from the number of clusters, not from the number of
services. Which services a deployment offers is decided solely by the selection
of definitions in the chart values (`definitions.files`).

**What separates two brokers in the same cluster, and what does not.** A
broker's state lives as `OSBServiceInstance` and `OSBServiceBinding` in its pod
namespace (`main.go`, `STORE_BACKEND=crd`). Two brokers in the same namespace
would see each other's instances. The chart names for Deployment, Service,
Certificate and ClusterRole derive from the release name and do not collide.
The `ClusterImageCatalog` for PostgreSQL is cluster-scoped with a fixed name
(`postgresImageCatalog.name`); only one installation may create it, and the
chart has `existing: true` for the others. The state CRDs are installed once
per cluster. Instance object names are `osb-<guid>` and therefore globally
unique; a shared tenant namespace does not collide.

**What the platform does with several brokers.** Measured on 2026-11-29 on the
development platform (Cloud Foundry on kind, CAPI 3.229.0): the same broker
registered a second time under a different name, with identical service names
and identical service IDs.

```
$ cf create-service-broker osb-broker-zwei … → OK
$ cf marketplace
cnpg-postgresql   small, large   …   osb-broker-go
cnpg-postgresql   small, large   …   osb-broker-zwei
$ cf create-service cnpg-postgresql small x
Service offering 'cnpg-postgresql' is provided by multiple service brokers.
Specify a broker name by using the '-b' flag.
```

Cloud Foundry rejects neither equal names nor equal IDs across brokers; the
documentation says the same (service IDs only have to be unique within a
broker). Equal names cost every user the `-b` flag on every call.

**What does not bind the broker to an operator.** `go.mod` contains no
operator's library, only Kubernetes, Gin, Prometheus and gjson. Every operator
resource is an `unstructured.Unstructured` in the code. The contract with an
operator lives entirely in the definition: `apiVersion` and `kind`, the
template, the readiness path into the status, the name of the credentials
secret. That CloudNativePG reports readiness through a different condition than
RabbitMQ lives in two YAML files, not in two code paths. This is held per
definition against the operator's CRD schema (`readiness_crd_test.go`) and
against the running operator (`make conformance` in the development platform,
versions in its `versions.env`).

## Decision

> **The broker is per cluster, not per service. Any partition of the
> definitions across clusters is permitted, and several brokers may share a
> cluster. The default is one cluster with one broker.**

In detail:

1. **One deployment serves all definitions the chart values give it.** A new
   service is a definition, not a deployment. The same image and the same chart
   are installed once or several times; `definitions.files` decides per
   installation what it offers.

2. **Any partition across clusters is permitted** — from one cluster for
   everything to one cluster per operator. The smallest unit of a cluster is
   **one operator with all definitions that need it**: `cnpg-postgresql` and
   `cnpg-pgvector` need the same CloudNativePG operator and therefore always
   belong in the same cluster.

3. **Several brokers may share a cluster, one namespace per broker.** Shared
   are the operators, the tenant namespaces, the state CRDs and the
   `ClusterImageCatalog`; exactly one installation creates the catalog, every
   further one sets `postgresImageCatalog.existing: true`. Two brokers in the
   same namespace are a mistake, not a cut.

4. **The default is one cluster per environment with one broker.** A split
   needs a named reason: separate responsibility of two teams, a separate
   lifecycle for an unproven definition, separate access for different
   marketplaces, or a different security profile. "A service needs its own
   broker" is not a reason.

5. **A secrets store gets its own cluster.** A broker may read secrets with its
   service account; next to a secrets store, that is the heaviest point in the
   cluster. If the store is not orderable, no broker runs in its cluster.

6. **Service names differ across all brokers of a platform.** Not because the
   platform demands it, but because equal names make users name the broker on
   every call.

7. **The code stays operator-free.** No operator's library in `go.mod`, no code
   path per operator. What an operator does differently is in its definition.
   An operator's version is the platform's business and is checked per
   definition against schema and running operator.

## Consequences

- **Rights have to move to the namespace before any split.** The chart gives
  every broker a ClusterRole with cluster-wide `get` on secrets
  (`rbac.secretsAcrossNamespaces`). Three brokers are three service accounts
  that may read every secret in the cluster; the split enlarges the blast
  radius instead of shrinking it. [ADR 0010](0010-instance-namespace.md)
  provides for restricting to the instance namespace; the chart has **no switch
  for it yet**. Until it exists, point 3 is permitted but not recommended.

- **Two brokers side by side have not run yet.** Point 3 is derived from the
  code (state per pod namespace, names per release, catalog with a fixed name)
  and not measured. The counter-check is a second installation of the chart on
  the development platform with a subset of the definitions, registered under
  its own name, with one provision per broker. Until it has run, this note
  stays here.

- **An operator update is one unit, not one step.** Today it is three separate
  steps: raise the version in `versions.env`, regenerate the CRD excerpt under
  `internal/definition/testdata/crds/`, run `make conformance`. Nothing
  enforces the order, and the excerpt does not carry the operator version it
  came from. Planned, not built: a platform Makefile target that performs the
  three steps as one, and a version note in the head of each excerpt that a
  test holds against the pinned version.

- **Bandwidth is not an argument for a cluster cut.** Application traffic and
  service replication run over node NICs and storage IOPS; a second cluster on
  the same hardware has no more of either, and a split across clusters adds a
  load balancer hop to every connection. Noisy neighbours are separated within
  one cluster through node pools per class of service. Kubernetes has no
  bandwidth quota per namespace; per-pod limits depend on the CNI and are not
  measured here.

- **Security in a shared cluster has four conditions.** Broker rights
  restricted to the instance namespace, etcd encrypted, sensitive workloads on
  their own node pool with a default-deny network, TLS between components. If
  one is missing, the separate cluster is the simpler answer, because it
  enforces all four at once — that is point 5.

- **One cluster per instance is not a cut of this broker.** It translates OSB
  into operator resources within one cluster. A broker that creates clusters
  would be a different product.

## Scope

**Not decided is whether a secrets store ever becomes an orderable service.**
Point 5 would then apply per instance, and the broker would deliver credentials
to a secrets store through `VCAP_SERVICES` in clear text. A CredHub reference
instead of clear text would be a prerequisite; it is not built.

**Not decided is the namespace per tenant.** This ADR says how many brokers run
in how many clusters. Where their instances live is said by
[ADR 0010](0010-instance-namespace.md): a configured template over org and
space, never an instance. A namespace per instance is neither provided for nor
recommended, because the broker never removes namespaces.

**Not touched is [ADR 0011](0011-broker-operator-boundary.md).** Whether an
operator is addressed by one broker or by three changes nothing about who owns
the lifecycle.
