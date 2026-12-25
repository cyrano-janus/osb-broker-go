# OSB Broker — generischer Service Broker für Kubernetes-Operatoren

[![Go](https://img.shields.io/badge/go-1.26-blue.svg)](https://golang.org)
[![OSB API](https://img.shields.io/badge/OSB%20API-2.17-green.svg)](https://github.com/openservicebrokerapi/servicebroker/blob/v2.17/spec.md)
[![Lizenz](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

> [English](README.md) · Führende Fassung: deutsch

Ein gehärteter Prozess macht Kubernetes-Operatoren über die
Open-Service-Broker-API verfügbar. Ein neuer Service ist eine YAML-Datei, kein
neuer Broker: kein Code je Service, keine externe Datenbank.

**Angeboten werden fünf Dienste** — PostgreSQL, PostgreSQL mit pgvector,
RabbitMQ, OpenSearch und S3 über SeaweedFS —, alle Ende zu Ende gegen einen
laufenden Operator belegt. Der Katalog wächst entlang eines benannten Bedarfs, nicht
entlang des Möglichen: ein Dienst kommt hinzu, wenn ihn eine konkrete Last
verlangt **und** sein Operator das Dreier-Muster erfüllt. Warum das so ist,
steht in [ADR 0008](docs/de/adr/0008-depth-over-breadth.md).

**Jedes Angebot sagt selbst, was es liefert.** `cnpg-pgvector` etwa nennt im
Katalog die PostgreSQL-Version, die pgvector-Version und dass die Erweiterung
bereits aktiviert ist — ein Entwickler soll das nicht in der Doku eines
fremden Repositoriums suchen müssen.

**Die Major-Version wählt der Besitzer.** `cnpg-postgresql` führt drei
PostgreSQL-Majors gleichzeitig (17, 18, 19), als Parameter `majorVersion` mit
Vorgabe 18; der Wechsel ist ein `cf update-service` und ein Upgrade an Ort
und Stelle, gemessen bei rund einer Minute Stillstand. Die Nebenversion
pflegt der Betreiber über den Image-Katalog des Operators, ohne den
Besitzer zu fragen. Wie das Fenster wandert, steht in
[postgres-major-versions.md](docs/de/postgres-major-versions.md), die
Entscheidung in [ADR 0012](docs/de/adr/0012-postgres-version-window.md).

Die Arbeit geht deshalb in die Tiefe: ein Plan **erzwingt** seine Größen
(`parameterLimits`, auch als OSB-Plan-Schema im Katalog), ein Produktionsplan
verliert seine Daten nicht auf einen Tastendruck (`retainOnDeprovision`), und
der Bestand ist nach Angebot und Plan aufgeschlüsselt.

**Eine geänderte Definition erreicht auch bestehende Instanzen.** Der Broker
liest Definitionen beim Start; `maintenanceInfo` je Plan bietet laufenden
periodisch dagegen ab. Er löscht nie und legt nie an — was er nicht auflösen
kann, meldet er, statt es aufzuräumen.

**Der Katalog sagt, was der Broker kann — und nur das.** Er ist das Einzige,
was ein Marktplatz vom Broker sieht, bevor er ihn benutzt: jedes Angebot und
jeder Plan trägt seinen Anzeigeblock, jeder Plan sagt ausdrücklich, ob er
kostenlos ist, und jede Zusage wird gegen das Verhalten gehalten. Ein
Planwechsel, den keine Definition zusagt, ist `422` statt einer stillen
Änderung. Was noch fehlt — Sicherung, Point-in-Time-Recovery, Upgrades
bestehender Instanzen — steht ungeschönt in
[target-platforms.md](docs/de/target-platforms.md).

## Stand

**Stand 2026-11-29.** Getaggt ist **v0.7.1** (2026-10-31, ein Sicherheitsstand:
Toolchain go1.26.10, `govulncheck` ohne Fund). Auf `main` darüber hinaus:
`cnpg-postgresql` mit PostgreSQL 17, 18 und 19
([ADR 0012](docs/de/adr/0012-postgres-version-window.md), auf der
Entwicklungsplattform ausgerollt und gemessen) und die Festlegung, dass ein
Broker je Cluster steht, nicht je Dienst
([ADR 0013](docs/de/adr/0013-broker-per-cluster.md)). Was verifiziert ist und
was nicht, steht in [target-platforms.md](docs/de/target-platforms.md), die
bekannten Minen in [known-issues.md](docs/de/known-issues.md).

**Als Nächstes**, in dieser Reihenfolge:

| Punkt | Woran es hängt |
|---|---|
| `planUpdateable` an `cnpg-postgresql` | Nur die Zusage in der Definition fehlt; `small → large` ist gegen echtes CAPI belegt. Heute entscheidbar |
| Asynchrones Update | Beim Major-Wechsel meldet CF `update succeeded` nach 6 s, die Datenbank steht noch 45 s. Der Broker antwortet synchron; `202` plus `last_operation` ist der Weg des Protokolls |
| Wartungsfenster im Katalog | Bei großen Instanzen mit Replikas dauert das Neuklonen Stunden, der Katalog sagt „rund eine Minute" |
| `cnpg-pgvector` ohne Versionsfenster | Es gibt kein pgvector-Image für PostgreSQL 19 (ghcr.io, 2026-11-22) |
| Betrieb auf einem Zielsystem | Ziel-Namespace, Vertrauensanker, Netzweg — braucht ein echtes TAS, hier nicht prüfbar |

## Wofür das gebaut wird

| Rolle | System |
|---|---|
| **Zielplattform** | produktives Cloud Foundry |
| **Zielplattform** | Tanzu TAS |
| **Zielplattform** | externe Marketplaces mit OSB-Anbindung |
| **Entwicklungsplattform** | echtes Cloud Foundry auf kind — Testgerät, kein Zielsystem |

Geprüft ist der Broker gegen echtes Cloud Foundry auf kind — dieselbe Software
(`cloud_controller_ng`), die ein Zielsystem fährt. Was dort über das
**Protokoll** belegt ist, gilt auch auf TAS.

Über den **Betrieb** sagt das nichts: der Broker liegt dort im selben Cluster
wie die Plattform, auf einem Zielsystem läuft er getrennt. Ziel-Namespace,
Vertrauensanker und Netzweg sind offen, und der Ziel-Namespace ist ein
Ausschlusskriterium — Cloud Foundry legt keinen Kubernetes-Namespace je Space
an, der Broker leitet ihn aber daraus ab. Die Nachweise im Einzelnen und was
daraus folgt: [docs/de/target-platforms.md](docs/de/target-platforms.md).

## Der Ansatz

Eine Engine, N ServiceDefinitions: eine Codebasis, Konfiguration statt Code.

```
  Cloud Foundry / TAS / OSB-Client
            │  OSB 2.17 über HTTPS
            ▼
  ┌──────────────────────────────────────────┐
  │  osb-broker-go                            │
  │  ServiceDefinition (YAML) ──▶ Operator-CR │
  │  Zustand in eigenen CRDs                  │
  └──────────────┬───────────────────────────┘
                 ▼
   CloudNativePG · RabbitMQ · weitere Operatoren
```

Ein Operator lässt sich anbinden, wenn er drei Dinge mitbringt: eine CRD für
Instanzen, Credentials als Secret und ein Statusfeld für Readiness.

## Quickstart

Ohne Cluster, für einen Blick auf den Katalog:

```bash
go build -o broker .
DEFINITIONS_DIR=./definitions \
BROKER_AUTH_USER=dev BROKER_AUTH_PASSWORD=dev \
./broker &

curl -s -u dev:dev -H 'X-Broker-API-Version: 2.17' \
  http://localhost:8080/v2/catalog | jq '.services[].name'
```

Mit Cluster, gegen echte Operatoren — die Entwicklungsplattform im Nachbarrepo
`cfk8s-platform` baut alles Nötige deklarativ auf:

```bash
cd ../cfk8s-platform
make cf-up       # Cloud Foundry auf kind
make deps pki    # cert-manager, Plattform-CA
make services    # Backing-Service-Operatoren
make broker      # Image bauen, in kind laden, per Helm ausrollen
make register    # bei Cloud Foundry registrieren

cf marketplace
cf create-service cnpg-postgresql small meine-db
cf create-service-key meine-db k1
```

Die State-CRDs müssen vor dem ersten Start installiert sein:

```bash
kubectl apply -f deploy/crds/
```

Ausführlich in
[docs/de/how-to/local-development.md](docs/de/how-to/local-development.md).

## Dokumentation

| Wenn du wissen willst … | lies |
|---|---|
| wofür der Broker gebaut wird | [target-platforms.md](docs/de/target-platforms.md) |
| wie die Schichten zusammenhängen | [architecture.md](docs/de/architecture.md) |
| wie man einen Service beschreibt | [service-definitions.md](docs/de/service-definitions.md) |
| welche PostgreSQL-Versionen es gibt und wie das Fenster wandert | [postgres-major-versions.md](docs/de/postgres-major-versions.md) |
| wie man einen neuen Operator anbindet | [how-to/add-a-service.md](docs/de/how-to/add-a-service.md) |
| wie man lokal entwickelt und testet | [how-to/local-development.md](docs/de/how-to/local-development.md) |
| warum etwas nicht funktioniert | [how-to/debugging.md](docs/de/how-to/debugging.md) |
| welche Endpunkte es gibt und wo abgewichen wird | [reference/osb-api.md](docs/de/reference/osb-api.md) |
| welche Schalter es gibt | [reference/configuration.md](docs/de/reference/configuration.md) |
| welche Minen liegen | [known-issues.md](docs/de/known-issues.md) |
| warum etwas so entschieden wurde | [docs/de/adr/](docs/de/adr/0001-kubernetes-as-state-store.md) |
| wie man beiträgt | [CONTRIBUTING.de.md](CONTRIBUTING.de.md) |

Maschinenlesbar und im Binary eingebettet:
[`docs/openapi.yaml`](docs/openapi.yaml) und
[`schemas/service-definition.schema.json`](schemas/service-definition.schema.json),
zur Laufzeit unter `/openapi.yaml` und
`/schemas/service-definition.schema.json` abrufbar, ohne Authentifizierung.

## Mitgelieferte Definitionen

| Datei | Operator | Zustand |
|---|---|---|
| `cnpg-postgresql.yaml` | CloudNativePG | Ende zu Ende verifiziert |
| `cnpg-pgvector.yaml` | CloudNativePG | Ende zu Ende verifiziert, bis in die Datenbank |
| `rabbitmq-cluster.yaml` | RabbitMQ Cluster Operator | Ende zu Ende verifiziert |
| `opensearch-cluster.yaml` | OpenSearch Kubernetes Operator | Pläne `dev` und `prod` über Cloud Foundry auf der Entwicklungsplattform abgenommen (Provision, Readiness, Bind, Zugang per HTTPS, Unbind, Deprovision); TLS-Anmeldung aus einer CF-App nicht geprüft |
| `seaweedfs-s3.yaml` | seaweedfs-operator | ein Bucket je Instanz in einem gemeinsamen SeaweedFS der Plattform; über Cloud Foundry auf der Entwicklungsplattform abgenommen (Provision, Bind, Schreiben/Lesen aus einer CF-App, Trennung der Instanzen, Kontingent, Update, Unbind, Deprovision beider Pläne) |

**Vier weitere liegen unter `definitions/unsupported/` und werden nicht
geladen** — Redis und Redpanda, weil ihre Lizenz die Bereitstellung als managed
Service untersagt, MinIO, weil es AGPLv3 und seit Ende 2025 unmaintained ist,
Valkey, weil sein Operator kein Credentials-Secret anlegt und ein Bind damit
einen Handgriff des Betreibers bräuchte. Die Begründung je
Fall steht in
[definitions/unsupported/README.md](definitions/unsupported/README.md); was
einen Operator brauchbar macht, in
[service-definitions.md](docs/de/service-definitions.md).

## Lizenz

MIT — siehe [LICENSE](LICENSE).
