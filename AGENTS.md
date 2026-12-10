# PROJECT_AGENTS_TEMPLATE.md - Standard Schema

## Projektname
> OSB Broker (`osb-broker-go`)

## Status
> In Progress — OpenSearch-Umsetzung in isolierten lokalen Checkouts gestartet; kein Live-Rollout freigegeben.
> Eintrag: [`../KANBAN.md`](../KANBAN.md), Spalte In Progress

## Beschreibung
> Ein generischer Open Service Broker (OSB API 2.17) für Kubernetes-Operatoren. Ein neuer Dienst ist eine YAML-Datei (ServiceDefinition), kein neuer Broker: kein Code pro Dienst, keine externe Datenbank.
> - Problemstellung: Kubernetes-Operatoren sollen über Cloud Foundry, Tanzu TAS und OSB-Marketplaces bestellbar sein, ohne je Dienst einen eigenen Broker zu betreiben.
> - Lösungsansatz: eine Engine, N ServiceDefinitions; Zustand in eigenen CRDs; der Katalog wächst nur entlang eines benannten Bedarfs (ADR 0008).

## Ziele (Objectives)
- [ ] OpenSearch als ServiceDefinition (`opensearch.org/v1`, `OpenSearchCluster`) aufnehmen — Bedarf liegt vor (2026-12-09)
- [ ] Die bestehenden Punkte unter „Stand“ im README abarbeiten

## Maßgebliche Grundlagen
- Spezifikation oder Projektauftrag: [`README.de.md`](README.de.md), [`CONTRIBUTING.de.md`](CONTRIBUTING.de.md)
- Architekturentscheidungen: [`docs/de/adr/`](docs/de/adr/) — für neue Dienste maßgeblich ADR 0002, 0005, 0008, 0011, 0013
- Offene Festlegungen und Freigaben:
  - **Projektkoordination:** Hermes/Nelly nutzt gezielt den eingerichteten Fallback `nvidia/nemotron-3-ultra-550b-a55b:free` über OpenRouter für Planung, Priorisierung und Abnahmevorbereitung. Nur abstrahierte, nicht sensible Aufgaben übermitteln. Keine Änderung des globalen Hauptmodells, keine bezahlte Ersatzroute.
  - Bestätigt: **Claude Code** implementiert; **Codex** prüft unabhängig in separater Read-only-Sitzung.
  - Kein Push und kein PR ohne Rückfrage

## Tech Stack / Methodik
- Go 1.26, Gin, controller-runtime (fake client in Tests), gjson, testify
- Helm-Chart unter `deploy/helm/osb-broker-go`; Entwicklungsplattform im Nachbar-Repo `cfk8s-platform` (Cloud Foundry auf kind)

## Aktueller Fokus (Next Steps)
- [x] Unabhängige Review-Rolle für die Erweiterungen bestätigt: Implementierung **Claude Code**, unabhängiges Review **Codex (Read-only)**
- [x] Machbarkeitsbewertung `docs/de/opensearch-feasibility.md` (führend) und `docs/en/…` schreiben
- [x] Probelauf am laufenden Operator: Ready-Condition, Admin-Secret, TLS/CA-Secret belegen (Backend-Nachweise erfolgreich)
- [x] Definition, CRD-Ausschnitt, RBAC, Doku für pgvector und OpenSearch (Test-Apps fertig, isoliert geprüft)
- [ ] Machbarkeitsbewertung für OpenSearch (Doku) schreiben
- [ ] Probelauf OpenSearch-Operator (Readiness, Admin-Secret, TLS/CA)
- [ ] OpenSearch-Definition, CRD, RBAC, Doku

## Prüfung und Abnahme
- Gemeinsamer Standard für Softwareprojekte: `~/workspace/references/ENTWICKLUNGSSTANDARD.md`
- Rollen: `Implementierung: Claude Code` · `Review: Codex (Read-only)`.
- Freigabestopp bei Regressionen an PostgreSQL, pgvector oder RabbitMQ. Der laufende Broker und der reguläre Marktplatz bleiben ohne gesonderte Freigabe unverändert.
- Prüfkommandos und Voraussetzungen: `go vet ./...`, `go test ./... -count=1`, `go build ./...` (CI-Gate L1, ohne Cluster); gegen echte Operatoren `make conformance` in `cfk8s-platform`. Die Guard-Tests sind in `CONTRIBUTING.de.md` beschrieben.
- Abnahme: je Dienst der Ablauf aus `docs/de/how-to/add-a-service.md` Schritt 7 (catalog → provision → readiness → bind → unbind → deprovision, kein CR bleibt übrig) auf der Entwicklungsplattform.
- Begründete Abweichungen vom Standard: keine

## Blockierer (Blockers)
- Betreiberfreigabe und Live-Nachweise für das Cloud-Foundry-Zielsystem stehen aus.
- CF-Bereitstellung der Test-Apps wartet auf Claude-Code-Fixes (CLI-Fehlerausgaben, spätes PASS) und Codex-Freigabe.

## Notizen & Meeting-Logs
- 2026-12-09: Bind für OpenSearch über das Admin-Secret des Operators (`<name>-admin-password`, Keys `username`/`password`) freigegeben, analog zum RabbitMQ-Default-User. Zugänge pro Binding scheiden aus: `OpensearchUser`/`OpensearchRole`/`OpensearchUserRoleBinding` werden in Operator v4 entfernt, und `OpensearchUser` erwartet ein vorhandenes Passwort-Secret (widerspräche ADR 0011).
- Dokumentation: Deutsch führend, Englisch nachziehen; Commits und Kommentare auf Deutsch.

## Verknüpfungen
- OpenSearch-Stand und Übergabe: [`OPENSEARCH-STAND.md`](OPENSEARCH-STAND.md)
- Geprüfter lokaler Umsetzungsauftrag (Entwurf): [`OPENSEARCH-UMSETZUNG.md`](OPENSEARCH-UMSETZUNG.md)
- Entwicklungsplattform: `../cfk8s-platform`
- OpenSearch-Operator: https://github.com/opensearch-project/opensearch-k8s-operator
