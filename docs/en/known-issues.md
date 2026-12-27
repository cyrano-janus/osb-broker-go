# Known issues

> [Deutsch](../de/known-issues.md) · Leading version: German

This list is deliberately complete and deliberately unvarnished. Whoever works
on the broker should know the mines before walking into them.

**The long form of each finding:** `cfk8s-platform/FINDINGS.md`. That is the
measurement log with observation, verified cause and proposal, sorted by
severity and by the run it came from. Here you get the short form with the code
location — and, which is missing there, the classification: **does it block a
target platform or only the development platform?** What separates the two is in
[target-platforms.md](target-platforms.md).

## Functional gaps

**One open point blocks every target platform: the target namespace.**

The broker derives the namespace of the operator resources from the space GUID.
On a platform that creates a Kubernetes namespace per space, that works out.
**Cloud Foundry creates none** — spaces are records in the Cloud Controller, not
Kubernetes objects. Every provision ends there with

```
Service broker error: apply Cluster "osb-...": namespaces "<space-guid>" not found
```

**The way forward is up for acceptance as
[ADR 0010](adr/0010-instance-namespace.md):** the operator configures the mapping
through a template over the provision context, the default is a fixed namespace,
and the broker creates none unless explicitly allowed to. Two obvious routes are
rejected there with reasons — the CF annotations (the tenant sets them
themselves) and a mapping table per space (a ticket per space).

**None of it is built.** The code path is `targetNamespace` in
`internal/handlers/definition_instances.go`; where the GUID comes from is in
`internal/broker/context.go`. Existing instances are unaffected, their namespace
is stored. Until the field exists, the development platform creates the
namespace by hand — a crutch, and it is labelled as one there.

Apart from that, no open point blocks a target platform.

## Structural problems

## Definitions and deployment

**Every shipped readiness path is computed against a running operator.**
`cnpg-postgresql`, `cnpg-pgvector` and `rabbitmq-cluster` run in the development
platform. The path of `seaweedfs-s3` — the `Ready` condition on
`S3Credentials` — is accepted through Cloud Foundry on the development platform.

When a path misses, `last_operation` reports the reason together with the
condition names the operator actually publishes, and the run ends in `failed`
after `timeoutSeconds` instead of an endless poll.

**`opensearch-cluster` is accepted through Cloud Foundry, not on a target
system.** The flow from [add-a-service.md](how-to/add-a-service.md) step 7 is
proven on the development platform for `dev` (one node) and `prod` (three
nodes) against operator 3.0.0 (Helm chart 3.0.14), including HTTPS access with
the admin credentials. From a CF app only TCP reachability of port 9200 is
checked, not the TLS login. The definition has seven limits:

- **Two major versions, upwards only.** The owner chooses `2` (default, 2.19.9)
  or `3` (3.10.1) with `majorVersion`; the definition fixes the patch level.
  `cf update-service <name> -c '{"majorVersion":"3"}'` moves from 2 to 3. The
  update reports success at once, while the operator goes on replacing nodes for
  minutes. After the change the operator's webhook refuses the way back; the
  broker passes the reason on, but as `500`, because Kubernetes reports it as
  "Forbidden", just like missing rights. **During** the change the webhook
  allows the way back: do not set `2` again then, nodes already raised would
  presumably no longer start (not measured). The broker takes no backup before
  the change. What changes in 3 is listed under
  [Breaking Changes](https://docs.opensearch.org/latest/breaking-changes/).
- **One credential per instance.** All bindings share the admin secret
  `<name>-admin-password`. A single binding can be neither revoked nor
  rotated. The operator offers no per-binding users: `OpensearchUser` is
  deprecated and expects a pre-existing password secret (ADR 0011).
- **TLS without CA in the binding.** The operator signs the HTTP certificate
  with its own CA (`<name>-ca`). The binding does not carry it, so a client
  cannot verify the certificate.
- **The host is cluster-internal** (`<name>.<namespace>.svc`). Only workloads
  with access to the cluster network reach it.
- **One secret survives deprovision:** `<name>-dashboards-password`. The
  operator creates it without an ownerReference. In plan `dev` the PVC is
  removed, because the definition sets
  `persistentVolumeClaimRetentionPolicy.whenDeleted: Delete`. In plan `prod`
  (`retainOnDeprovision: true`) the broker does not delete the CR; CR, PVC and
  secrets stay on purpose (shown at acceptance: CR and three PVCs). Whoever no
  longer needs the data deletes the CR by hand; the PVCs go with it.
- **A privileged init container.** By default (`general.setVMMaxMapCount: true`)
  the operator sets `vm.max_map_count` through a privileged init container. A
  namespace with Pod Security `restricted` rejects it; there the node has to
  provide the value itself.
- **The binding's `uri` does not encode the credentials.** User and password go
  into the userinfo part as they are; a character such as `/` or `@` in the
  password would break the URI. The same holds for `rabbitmq-cluster`. Whether
  the operators generate such characters is not checked. A fix needs an
  encoding template function in the engine; until then `username` and
  `password` are the reliable keys.

**The `Dockerfile` declares `EXPOSE 8080`** while the chart with TLS listens on
8443. Harmless, but misleading.

**A record without a plan id loses the deletion protection.** The instance
CRD schema allows an empty `planID`. The broker always writes service and plan
on provision; an empty value only comes from a damaged or hand-made record.
Then the plan is unknown, and deprovision deletes as documented — even for a
plan with `retainOnDeprovision`. A fix would make `planID` required in the
schema.

**A plan change concurrent with deprovision can miss the deletion
protection.** Deprovision reads the record once and decides on it. If a
concurrent `PATCH` switches the same instance to a plan with
`retainOnDeprovision` at that moment, the old plan still applies. The window is
short (only in-memory lookups lie between reading and deleting), but not zero.
Whether Cloud Foundry allows two operations on the same instance at once is not
checked here. A version check on the record would close it (Codex review
2026-12-11, deliberately deferred).

## Dead code

None of it does harm, all of it costs reading time:

| Location | State |
|---|---|
| `internal/definition/operator.go` | `ApplyCR` and `ApplyManifests` only called from tests; `jsonField` unused |
| `internal/definition/render.go` | the methods `instanceID()` and `safeName()` are unreachable; the mechanism is `lowerCase()` |
| `internal/definition/engine.go`, `internal/handlers/*` | `var _ = …` as import keepers |
| `internal/handlers/engine.go` | `NewEngineHolder` takes a namespace and does not use it |
| `.github/workflows/ci.yml` | `actions/setup-go` appears twice in the `conformance` job |

## The development platform

The development platform is **real Cloud Foundry on kind** —
`cloud_controller_ng`, UAA, Diego, gorouter. What it says about the protocol
holds on a target system too, because it is the same software.

**Two things it still cannot say.** The broker sits in the same Kubernetes
cluster as the platform there; on a target system it runs separately
([ADR 0009](adr/0009-deployment-model.md)). And the Cloud Controller does not
validate the broker's certificate there — it runs with `skip_cert_verify: true`.
A successful registration over `https` is therefore **no** statement about the
trust anchor. Classification in [target-platforms.md](target-platforms.md).

## Suggested order

1. **A run against a target system.** All evidence so far comes from the
   development platform. What cannot be decided there is the **trust anchor**:
   a foreign platform validates the broker's certificate against its own store,
   and which of the three routes applies is the target system operator's call —
   an agreement, not code.

   The shape, by contrast, is settled: the broker runs as a Kubernetes
   Deployment in the operators' cluster
   ([ADR 0009](adr/0009-deployment-model.md)). That also settles that it may be
   a controller.
2. **What a managed service needs.** Quotas, deletion protection and the
   inventory breakdown are in place; backup and restore, point-in-time
   recovery and upgrades of existing instances are open. The list with the
   state of each is in [target-platforms.md](target-platforms.md); since
   [ADR 0008](adr/0008-depth-over-breadth.md) the effort goes there rather than
   into further catalogue entries.

   **Upgrades go through the protocol.** `maintenanceInfo` per plan: the
   catalogue names the state, the instance remembers the one applied,
   `cf services` shows the difference as `upgrade available`,
   `cf upgrade-service` triggers it, and a stale state is
   `422 MaintenanceInfoConflict`. The broker **offers** rather than imposes, and
   changes no instance without a request.

   **What falls away with it is an observation.** A periodic run also reported
   records without a definition and resources that had vanished. Those numbers
   are gone; a one-shot check on demand would be the way to get them back
   without getting the timer back.

   **Four of the five definitions name a state**, `seaweedfs-s3` does not: there
   the version belongs to the platform's shared storage, not to the instance. No
   automated test runs an upgrade against a live operator; whoever raises a state
   proves the transition before rolling it out. There is no way back everywhere:
   the OpenSearch operator refuses a downgrade, and the pgvector extension has
   none.

   **The plan change is possible and is not promised.** The promise sits on each
   plan and applies to the plan an instance *leaves* — that is where the needed
   direction comes from: leaving the dev plan is safe, leaving the prod one
   would shrink storage that CloudNativePG cannot shrink, and would cost the
   instance its deletion guard. No shipped definition sets `planUpdateable`,
   because no transition is proven against a running operator; until then the
   change stays `422`.
3. **Object storage: one shared SeaweedFS, not one per instance.**
   `seaweedfs-s3` creates an identity, a bucket with a quota and an access key
   per instance in a SeaweedFS that the platform provides under the name
   `osb-seaweedfs` in the instance namespace. The limits:
   - One access key per instance, not per binding. An unbind does not revoke
     it — as with RabbitMQ and OpenSearch.
   - **Additional own keys:** Through the IAM interface on port 8333 an app
     can use its key to create, list and delete further keys for its own
     identity. For another identity this was refused (403), and so was every
     change of rights on its own (`PutUserPolicy`, `CreatePolicy`,
     `AttachUserPolicy`, `UpdateUser`, `CreateUser`, `ListUsers`); it may only
     read itself (`GetUser`). An additional key therefore has the same rights
     as the instance key. It survives the unbind and became invalid with the
     deletion of the instance in plan `dev`; in plan `standard-retain` the
     identity stays and presumably the key with it (not measured). The
     platform does not see such keys (no object, no secret); a later rotation
     or keys per binding would have to close this, for instance through
     `-s3.iam.readOnly` — not checked.
   - **Separation measured:** With the key of one instance, listing, reading
     and writing in the bucket of another were refused (403), and so was
     anonymous access.
   - Instances share disk and compute; they are separated by identity, bucket
     permissions and quota.
   - If instances are placed in a namespace per space
     ([ADR 0010](adr/0010-instance-namespace.md)), each of those needs its own
     `osb-seaweedfs`; a reference across namespaces is not checked.
   - One SeaweedFS per instance would separate more strongly, but costs several
     pods and a disk per instance; it is on the roadmap, not offered.
   - **What the platform must provide:** S3 in the filer (`spec.filer.s3`),
     with IAM, so that identities from `S3Identity` apply. The endpoint in the
     binding is `http://<filer-service>.<namespace>.svc:8333` — cluster-internal
     and without TLS. A standalone S3 gateway does not fit.
   - **Readiness depends on the access key only.** The bucket is not awaited;
     if it fails, the instance presumably still reports success, and only the
     bind fails on `status.bucketName` (not measured).
   - **Plan `standard-retain`:** after `cf delete-service` the access key and
     its secret stay, so the key remains valid — as with CNPG and RabbitMQ.
   - **The quota applied after the fact, not per write** (one bucket each
     under SeaweedFS 4.56 and 4.59, each measured once). Under 4.56 a bucket
     with 20Mi still took 36 MB; on the next run shortly afterwards it
     refused every write with `403 AccessDenied`, while reading, listing and
     deleting kept working. After `cf update-service -c
     '{"quota":"100Mi"}'` it was writable again. The app only sees
     `AccessDenied`, no hint at the quota. The usage appears with a delay in
     the status of the bucket object (`status.usage`), which only the
     platform sees.
     Under 4.59 a bucket with 20Mi took 38 MB and refused every write about
     47 seconds after writing began, overwrites included. It was writable
     again about 50 seconds after raising the quota, and likewise after
     deleting 33 of the 38 objects. A quota shrunk below usage blocked writes
     after about a minute. Writing faster until the block sets in presumably
     overshoots the quota by more (not measured).
   - **Capacity:** Nothing limits the sum of the quotas in the shared
     SeaweedFS; the platform has to size its disk accordingly.
   - **Update and finalizers:** On an update the broker rewrites the whole
     object. After a `cf update-service` all three objects carried their
     finalizers, and deleting removed the bucket in SeaweedFS — measured once,
     not under load.
   - **Network:** The app reaches the filer on port 8333; the platform must
     open it in the application security groups.
   - **Not measured:** a bucket that fails while the access key becomes
     `Ready`.
