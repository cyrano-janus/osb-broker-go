# OpenSearch im OSB Broker — Stand und Übergabe

**Stand:** 2026-12-09 · **Status:** Machbarkeit geprüft, Umsetzung nicht begonnen · **Projekt:** [`AGENTS.md`](AGENTS.md)

Diese Datei ist die Übergabe für den Umsetzungsauftrag. Sie ist kein Teil der
Broker-Dokumentation unter `docs/` und wird nicht committet, solange nichts
anderes vereinbart ist.

## 1. Worum es geht

Der OpenSearch-Kubernetes-Operator (`opensearch-project/opensearch-k8s-operator`,
API-Gruppe `opensearch.org/v1`, CRD `OpenSearchCluster`) soll als neuer Dienst
im Katalog von `osb-broker-go` bestellbar werden — als ServiceDefinition, ohne
Code pro Dienst (ADR 0002, ADR 0013 Punkt 7).

## 2. Entscheidungen

| Datum | Entscheidung | Grund |
|---|---|---|
| 2026-12-09 | **Bedarf liegt vor** (ADR 0008 Punkt 1) | Ein Fachbereich benötigt OpenSearch dringend. Der Bereich wird in Code, Doku und Commits nicht genannt. |
| 2026-12-09 | **Bind gibt das Admin-Secret des Operators aus** | Jede Instanz ist ein eigener Cluster für genau einen Besitzer; analog zum RabbitMQ-Default-User, der heute schon ausgegeben wird. Zugänge pro Binding scheiden aus, siehe 4. |
| 2026-12-09 | Projekt-`AGENTS.md` angelegt | Workspace-Regel |

## 3. Belegte Befunde

Quelle, soweit nicht anders genannt: Quellcode des Operators, `main` auf Commit
`5372acd3` (2026-12-03), Release-Tag `v3.0.0`.

### Die vier Aufnahmekriterien (ADR 0008)

| Kriterium | Befund | Fundstelle |
|---|---|---|
| Lizenz erlaubt Managed Service | ✅ Operator: Apache 2.0 | `LICENSE` im Operator-Repo |
| Instanz-CRD | ✅ `opensearch.org/v1`, `OpenSearchCluster` | `opensearch-operator/config/crd/bases/opensearch.org_opensearchclusters.yaml` |
| Credentials-Secret vom Operator selbst erzeugt | ✅ `<name>-admin-password`, Keys `username` (Wert `admin`) und `password` (zufällig), im Namespace des Clusters | `pkg/helpers/helpers.go:344` (`EnsureAdminCredentialsSecret`), `pkg/helpers/securityconfig_defaults.go:34` |
| Auswertbarer Status | ✅ `status.conditions[type=Ready]` (dazu `Progressing`, `Degraded`); außerdem `status.phase` (`PENDING`/`RUNNING`/`UPGRADING`), `status.health` (`green`/`yellow`/`red`/`unknown`) | `api/opensearch.org/v1/opensearch_types.go:32,64,553`, `pkg/reconcilers/conditions.go:140` |

Weitere Einzelheiten:

- **Kein `status.binding.name`.** Der Bind läuft deshalb über
  `credentialsFromSecret: "{{ .safeName }}-admin-password"`, nicht über
  `provisionedService`.
- **Das Admin-Secret erzeugt der Operator nur, wenn keines vorgegeben ist.**
  Setzt die Spec `security.config.adminCredentialsSecret`, nimmt er dieses
  (`helpers.go:346`). Die Definition darf das Feld also nicht setzen.
- **Ready ist streng:** Die Condition steht erst auf `True`, wenn der Cluster
  initialisiert ist, keine Arbeit läuft, kein Fehler vorliegt, `health` lesbar
  ist und alle Node-Pools bereit sind (`conditions.go:140–160`).
- **Unterstützte Versionen** laut README-Tabelle des Operators: 3.0.0 testet
  OpenSearch 2.19.2 bis „latest 3.x“. Andere Versionen werden nicht blockiert,
  sind aber ungetestet.
- **Aktueller Release:** `v3.0.0` vom 2026-09-25 (kein Pre-Release),
  Helm-Chart `opensearch-operator` 3.0.15.

## 4. Warum es keine Zugänge pro Binding gibt

Zwei unabhängige Gründe:

1. `OpensearchUser`, `OpensearchRole` und `OpensearchUserRoleBinding` sind
   **deprecated und werden in v4 entfernt** (PR #1520 vom 2026-09-04,
   `docs/userguide/deprecated-crds-migration.md`).
2. `OpensearchUser` erwartet ein **vorhandenes** Passwort-Secret
   (`passwordFrom: SecretKeySelector`, `api/opensearch.org/v1/opensearchuser_types.go:36`).
   Der Broker müsste Passwörter erzeugen. Das schließt ADR 0011 aus, und der
   Template-Motor kennt nur die Funktion `upper` (`internal/definition/render.go:172`).

Dasselbe gilt für einen Benutzer pro Instanz über ein Template mit mehreren
Dokumenten.

**Grenzen der gewählten Lösung**, in der Doku zu nennen:

- Alle Bindings einer Instanz teilen dieselben Admin-Zugangsdaten; ein
  einzelnes Binding lässt sich nicht sperren oder rotieren.
- Der Operator nutzt dasselbe Secret. Ändert ein Nutzer das Admin-Passwort über
  die OpenSearch-API, verliert der Operator vermutlich den Zugriff —
  **nicht gesichert**, im Probelauf prüfen.

## 5. Weiterentwicklung des Operators

Quelle: GitHub-Issues, Releases und Commit-Historie, abgerufen am 2026-12-09.

- **Keine offizielle Roadmap**, keine Meilensteine (ein Vorschlag von 2025,
  Issue #1038, wurde nicht umgesetzt).
- **Richtung passt:** Der Operator beschränkt sich auf den Lebenszyklus von
  `OpenSearchCluster` (PR #1520). Genau diesen Teil nutzt der Broker; die
  Ready-Condition ist in v3 neu hinzugekommen.
- **Aktiv:** rund 250 Commits seit Januar 2026, letzter Commit 2026-12-03
  (Sicherheitsfix), 13 Beitragende seit Juni 2026.
- **Risiko:** Seit Juni 2026 stammen rund 90 % der Commits von zwei Personen.
  Für v4 gibt es keinen Termin (Issue #1679, offen, ohne Antwort der Betreuer).
  Als Betriebsrisiko in der Machbarkeitsbewertung festhalten.

## 6. Nicht gesichert — im Probelauf klären

Den Readiness-Pfad und die Secret-Keys **am laufenden Objekt** bestätigen,
nicht aus dem Quellcode übernehmen (`docs/de/how-to/add-a-service.md` Schritt 2).

- [ ] Ready-Condition erscheint wie im Code; gjson-Pfad
      `status.conditions.#(type=="Ready").status` = `"True"`
- [ ] Admin-Secret `<name>-admin-password` existiert mit `username`/`password`
      — auch in der Konfiguration, die die Definition verwendet (Security/TLS an)
- [ ] Name, Port und Schema des HTTP-Service für `host`, `port`, `uri`
      (im Code: `spec.general.serviceName`, Standardport vermutlich 9200 — prüfen)
- [ ] Name und Key des CA-Secrets für das Mapping (`ca.crt`?) — noch nicht untersucht
- [ ] Verhalten bei geändertem Admin-Passwort (siehe 4)
- [ ] Mindestversion Kubernetes — im README und User-Guide des Operators nicht gefunden
- [ ] Lizenz von OpenSearch selbst (nicht nur des Operators) am Projekt belegen
- [ ] Belegte Liste der OpenSearch-Versionen für den Parameter `version`
- [ ] Betriebsfrage: Rechtfertigt das Sicherheitsprofil des Bedarfs einen eigenen
      Cluster (ADR 0013 Punkt 4)? Entscheidung des Betriebs, nicht des Brokers.

## 7. Umsetzungsumfang

In dieser Reihenfolge, als kleine, getrennte Commits auf Deutsch:

1. **Machbarkeitsbewertung** `docs/de/opensearch-feasibility.md` (führend), dann
   `docs/en/opensearch-feasibility.md` — Inhalt aus 3 bis 6, ergänzt um die
   Ergebnisse des Probelaufs. Kein Dokument erzählt seine eigene Geschichte
   (`internal/docs/sync_test.go`).
2. **Operator auf der Entwicklungsplattform** (`../cfk8s-platform`):
   `services/opensearch/service.env`, Version in `versions.env`. Operator
   benötigt cert-manager (Helm-Install bricht sonst ab, laut Commit-Historie
   des Operators).
3. **Probelauf** nach `add-a-service.md` Schritt 2; Befunde in die Bewertung.
4. **Definition** `definitions/opensearch-cluster.yaml`:
   - Pläne `small` und `large` mit `parameterLimits` (Replikas, Disk, Ressourcen);
     `allowedParameters` nur für Größen, nicht für die Topologie (ADR 0007)
   - Parameter `version` mit belegter Liste
   - `retainOnDeprovision` für den Persistenz-Plan
   - Readiness über die belegte Condition
   - `bind.credentialsFromSecret` + `mapping` (username, password, host, port,
     uri, ggf. CA); `type`/`provider` setzen
   - `offering.id` und Plan-IDs einmal würfeln, danach nie ändern
5. **CRD-Ausschnitt** unter `internal/definition/testdata/crds/` (sonst schlägt
   `TestReadiness_JedeDefinitionHatEinCRDSchema` fehl), mit Operator-Version im Kopf.
6. **RBAC** in `rbac.operatorCRDs` (Chart-Werte und `values.cfk8s.yaml` der Plattform);
   `BROKER_DEFINITIONS` ergänzen.
7. **Doku:** Tabelle „Ausgelieferte Definitionen“ in beiden READMEs,
   Voraussetzungen, bekannte Einschränkungen (kein Backup/PITR, keine Upgrades
   bestehender Instanzen, geteilte Admin-Zugangsdaten).
8. **Tests:** `go vet ./...`, `go test ./... -count=1`, `go build ./...`;
   danach `make conformance` und Ablauf `add-a-service.md` Schritt 7 auf der
   Entwicklungsplattform. Was nicht geprüft werden konnte, ausdrücklich nennen.

Kein Push und kein PR ohne Rückfrage.

## 8. Offen vor Beginn

- [ ] **Rollen:** Wer implementiert, wer prüft unabhängig? (Workspace-Regel;
      die technische Leitung prüft keine eigenen Änderungen)
- [ ] **Kanban:** Eintrag in `../KANBAN.md` noch nicht gesetzt — Zugriff auf den
      Workspace-Stamm war in der Sitzung gesperrt. Vorgesehene Zeile (Backlog):
      `| – | [OSB Broker (osb-broker-go)](osb-broker-go/AGENTS.md) | [DEV] | Bestandsprojekt (v0.7.1). Erweiterung um OpenSearch: Bedarf liegt vor, Bind über Admin-Secret freigegeben; Machbarkeit geprüft. Umsetzung erst nach Bestätigung der Rollen. |`
- [ ] Ob `AGENTS.md` und diese Datei ins Broker-Repo gehören oder lokal bleiben
