# ServiceDefinitions

> [English](../en/service-definitions.md) · Führende Fassung: deutsch

Eine ServiceDefinition ist eine YAML-Datei, die einen Kubernetes-Operator über
die OSB-API verfügbar macht. Sie ist der einzige Erweiterungspunkt des Brokers:
ein neuer Service bedeutet eine neue Datei, keinen neuen Code.

**Maschinenlesbare Quelle ist `schemas/service-definition.schema.json`.** Dieses
Dokument erklärt die Felder, es listet sie nicht ab. Wenn Schema und Text
auseinandergehen, gilt das Schema — `internal/definition/schema_sync_test.go`
hält es am Go-Typ fest, diesen Text hält niemand fest außer dem Leser.

## Was ein Operator mitbringen muss

Nicht jeder Operator lässt sich anbinden. Es braucht drei Dinge, und alle drei
müssen zusammen vorhanden sein:

1. **Eine CRD für Service-Instanzen.** Etwas, das der Broker anlegen kann und
   das für den Operator eine Instanz bedeutet.
2. **Credentials als Kubernetes-Secret.** Der Operator muss die Zugangsdaten in
   ein Secret schreiben, dessen Namen der Broker ermitteln kann — entweder über
   `.status.binding.name` am CR oder über ein vorhersagbares Namensschema.
3. **Ein Statusfeld für Readiness.** Etwas im `status`, das von „wird angelegt"
   auf „fertig" umspringt.

**Wo das Versprechen „nur YAML" bricht.** Fehlt eines der drei, hilft die beste
Definition nicht. Ausgeliefert werden fünf, alle durchgängig erprobt:

| Definition | Zustand |
|---|---|
| `cnpg-postgresql` | Ende zu Ende verifiziert, die Referenz für die einfache Form |
| `cnpg-pgvector` | Ende zu Ende verifiziert, die Referenz für mehrteilige Manifeste |
| `rabbitmq-cluster` | Ende zu Ende verifiziert, die Referenz für die vollständige Form |
| `opensearch-cluster` | Ende zu Ende über Cloud Foundry auf der Entwicklungsplattform verifiziert (`dev`, `prod`); TLS-Anmeldung aus einer CF-App nicht geprüft; die Referenz für `fromStatus` am eigenen CR |
| `seaweedfs-s3` | Ende zu Ende über Cloud Foundry auf der Entwicklungsplattform verifiziert (drei Durchläufe; `standard-retain` im ersten); die Referenz für `fromStatus` an Objekten außerhalb der Instanz |

Vier weitere liegen unter `definitions/unsupported/` und werden nicht geladen.
Zwei davon scheitern an der Lizenz (Redis, Redpanda untersagen die
Bereitstellung als managed Service), eines am aufgegebenen Projekt (MinIO), und
**eines daran, dass sein Operator kein Credential-Secret erzeugt** (Valkey).
SeaweedFS lag aus demselben Grund dort, bis sein Operator mit `S3Credentials`
das Secret selbst anlegte.

Das ist keine Schwäche der Definitionen, sondern der Operatoren und ihrer
Lizenzen — und der Grund, warum die Frage nach dem Dreier-Muster **vor** dem
Schreiben einer Definition kommt.

## Aufbau

```yaml
apiVersion: broker.osb.io/v1alpha1     # Pflicht, exakt diese Konstante
kind: ServiceDefinition                # Pflicht, exakt diese Konstante
metadata:
  name: <name>                         # Pflicht, [a-z0-9-]+, interner Bezeichner
spec:
  offering:   # Pflicht — der Katalogeintrag
  provision:  # Pflicht — die anzulegenden Objekte
  readiness:  # Pflicht — woran last_operation „fertig" erkennt
  bind:       # Pflicht — woher die Credentials kommen
```

Alle vier `spec`-Blöcke sind Pflicht. `Parse` validiert beim Laden; eine
fehlerhafte Datei bricht den **Start des Brokers** ab, nicht erst den ersten
Request. Das ist Absicht: ein Broker, der mit halbem Katalog hochkommt, ist
schlimmer als einer, der gar nicht startet.

## `spec.offering`

| Feld | Pflicht | Wirkung |
|---|---|---|
| `id` | ja | Die OSB-`service_id`. **Muss für immer stabil bleiben** — Cloud Foundry speichert sie, und `definitionFor` schlägt darüber nach. Eine Änderung macht bestehende Instanzen unauffindbar. |
| `name` | ja | Der Name im Marketplace: `cf create-service <name> …`. |
| `description` | nein | Katalogtext. |
| `bindable` | nein | Vorgabe **true**. |
| `tags` | nein | Katalog-Tags. |
| `metadata` | nein | **Der Anzeigeblock des Marktplatzes.** Siehe unten. |
| `planUpdateable` | nein | Vorgabe **false**. Sagt zu, dass ein Benutzer den Plan wechseln darf; ein Plan kann das überschreiben. Siehe unten. |
| `plans` | ja | Mindestens einer, IDs eindeutig. |

### Pläne

| Feld | Pflicht | Wirkung |
|---|---|---|
| `id` | ja | Die OSB-`plan_id`, eindeutig innerhalb des Angebots. |
| `name` | ja | `cf create-service <svc> <name> …`. |
| `description` | nein | Katalogtext. |
| `params` | nein | **Die Stellschrauben.** Landen im Template als `{{ .plan.<key> }}`. |
| `allowedParameters` | nein | Welche dieser Stellschrauben der Benutzer selbst setzen darf. Siehe unten. |
| `parameterLimits` | nein | **Kontingente.** Grenzen für die Werte, die er setzen darf. Siehe unten. |
| `retainOnDeprovision` | nein | Lässt die Ressourcen des Operators beim Löschen stehen. Siehe unten. |
| `planUpdateable` | nein | Sagt zu, dass eine Instanz **diesen** Plan verlassen darf, und überschreibt die Angabe des Angebots. Ohne Angabe entscheidet das Angebot. Siehe unten. |
| `maintenanceInfo` | nein | **Der Stand des Plans.** `version` (Semver 2.0, Pflicht) und `description`. Siehe unten. |
| `free` | nein | Vorgabe **true**. Steht immer im Katalog, auch als `false` — fehlt das Feld dort, gilt laut OSB `true`, und ein kostenpflichtiger Plan bewürbe sich als kostenlos. |
| `metadata` | nein | **Der Anzeigeblock des Plans.** Siehe unten. |

**Der Typ eines `params`-Wertes zählt.** YAML liest `1` als Zahl und `1Gi` als
Zeichenkette. Zahlen kommen im Template als `float64` an, deshalb scheitert
`{{ if eq .plan.replicas 1 }}` mit „incompatible types for comparison".
Unabhängig vom Typ vergleicht `{{ if eq (print .plan.replicas) "1" }}`.

**Plan-Namen sind einheitlich: `dev` ist ein Knoten, `prod` sind drei.** Das
gilt für jeden Dienst, der je Instanz einen eigenen Cluster anlegt.
`prod` verteilt die Knoten möglichst auf drei Verfügbarkeitszonen
(`topology.kubernetes.io/zone`), mit `ScheduleAnyway`: ohne Zonen-Labels läuft
die Instanz trotzdem, nur eben nicht über Zonen verteilt. Ausgenommen ist
`seaweedfs-s3`: dort ist ein Plan ein Bucket in einem gemeinsamen Speicher mit
einem Knoten. Es gibt deshalb `dev` und `standard-retain`, aber noch kein `prod`.
Ein Plan-Name darf sich ändern, die Plan-ID nie — deshalb tragen die IDs von
PostgreSQL und pgvector noch `small` und `large`.

**`allowedParameters` ist die Freigabeliste, und sie gilt auf beiden Wegen.**
Ein Schlüssel aus der Liste überschreibt im Template den gleichnamigen
`params`-Wert; jeder Schlüssel, der nicht darin steht, ist `400` — beim `PUT`
genauso wie beim `PATCH`. Eine fehlende oder leere Liste heißt: dieser Plan
nimmt keine Benutzerparameter.

```yaml
- id: plan-small-0000-0000-000000000001
  name: dev
  params:
    storageSize: 1Gi      # Vorgabe
    instances: 1          # nicht überschreibbar
  allowedParameters: [storageSize]
```

`cf create-service pg dev db -c '{"storageSize":"5Gi"}'` rendert damit
`5Gi`, `cf create-service pg dev db` rendert `1Gi`, und
`-c '{"instances":3}'` ist `400`.

**`parameterLimits` macht aus „darf setzen" ein Kontingent.** Ohne Grenzen
beschreibt ein Plan seine Größen, erzwingt sie aber nicht: der Plan `dev` mit
1Gi ließe sich mit `10Ti` provisionieren, und der Betreiber sähe es an der
Rechnung.

```yaml
allowedParameters: [storageSize, instances, tier]
parameterLimits:
  storageSize: {max: 5Gi}            # Mengenangabe
  instances:   {min: "1", max: "3"}  # Zahl
  tier:        {oneOf: [bronze, silber]}
```

Verglichen wird über `resource.Quantity` — dieselbe Schreibweise deckt eine
bloße Zahl und eine Kubernetes-Mengenangabe ab. Zahlen kommen aus JSON als
`float64`, aus YAML als `int`; beide werden auf dieselbe Form gebracht, sonst
griffe die Grenze je nach Herkunft des Wertes anders. Ein Wert, der sich nicht
vergleichen lässt, wird **abgelehnt** und nicht durchgewinkt — sonst umginge
`"viel"` jede Grenze.

`oneOf` schließt max/min aus; beides zusammen ist ein Ladefehler. Zwei weitere
Fehler fallen ebenfalls beim Laden auf statt beim ersten Provision: eine Grenze
auf einem Schlüssel, der nicht in `allowedParameters` steht (sie könnte nie
greifen und täuschte Schutz vor), und eine Grenze, die sich nicht lesen lässt.

**Die Grenzen stehen auch im Katalog.** OSB 2.17 sieht je Plan einen
`schemas`-Block vor; eine Plattform kann damit ablehnen, bevor der Broker
gefragt wird, und eine Oberfläche daraus ein Formular bauen. Der Broker leitet
ihn aus `allowedParameters` und `parameterLimits` ab — zwei Quellen für
dieselbe Aussage liefen auseinander:

| Definition | im Plan-Schema |
|---|---|
| `allowedParameters` | `properties` plus `additionalProperties: false` |
| `oneOf` | `enum` |
| `max`/`min` als bloße Zahl | `maximum`/`minimum` |
| `max`/`min` als Mengenangabe | `description` — `10Gi` ist in JSON Schema keine Zahl |

**`retainOnDeprovision` schützt Daten vor einem Tastendruck.**
`cf delete-service` löscht die Backing-Ressource sonst sofort. Für einen
Entwicklungsplan ist das richtig; für einen Produktionsplan ist es die
unwiderrufliche Löschung einer Datenbank — und OSB kennt für das Deprovision
keinen Weg, eine Bestätigung zu übermitteln. Der Request trägt weder Körper
noch Parameter, mit dem ein Benutzer „ja wirklich" sagen könnte. **Deshalb
entscheidet der Plan.**

```yaml
- id: plan-large-0000-0000-000000000002
  name: prod
  description: "HA, 3 Instanzen. Deleting the service keeps the data."
  retainOnDeprovision: true
```

Der Broker gibt die Instanz trotzdem auf: der Datensatz verschwindet, das
Deprovision ist `200`, ein zweites `410`. OSB kennt kein „teilweise gelöscht",
und die Plattform muss abschließen können. Nur die Daten bleiben — und die
Ressourcen tragen `osb.io/retained-instance` und `osb.io/retained-at`, damit
ein Betreiber sie findet:

```bash
kubectl get clusters.postgresql.cnpg.io -A -l osb.io/retained-instance
```

**Ohne bekannten Plan wird gelöscht.** Kennt der Broker den Plan einer Instanz
nicht — etwa weil er aus der Definition entfernt wurde —, hält er nicht zurück:
das wäre eine Annahme über einen Plan, den er nicht kennt, und jede verlorene
Buchführung würde stillschweigend Ressourcen anhäufen. Fehlt der Datensatz
ganz, ist die Antwort über HTTP `410 Gone`, gelöscht wird nichts; das Löschen
ohne Datensatz gibt es nur beim direkten Aufruf von `DeprovisionInstance`.

Über HTTP liest der Broker den Datensatz beim Deprovision genau einmal und
reicht ihn an die Engine weiter, damit ein paralleles `DELETE` oder ein
vorübergehender Speicherfehler den Plan nicht zwischendurch unkenntlich macht.
Service, Plan und Namespace kommen aus dem Datensatz, nicht aus der Anfrage;
eine abweichende `service_id` wird mit `400` abgelehnt. Führt ein älterer
Datensatz keinen Service, bestimmt ihn die Plan-ID. Das trägt, weil der Broker
beim Laden verlangt, dass Service- und Plan-IDs über alle Definitionen
eindeutig sind. Gehört auch die Plan-ID zu keiner geladenen Definition, gilt
die `service_id` der Anfrage; fehlt sie oder ist sie unbekannt, ist die
Antwort `400`, und gelöscht wird nichts.

Und: schreibe die Absicht in die `description` — das ist der Text,
den ein Benutzer in `cf marketplace` sieht.

### Was der Katalog von sich aus sagt

Der Katalog ist das Einzige, was ein Marktplatz vom Broker sieht, bevor er ihn
benutzt. Eine Fähigkeit, die dort nicht steht, bleibt ungenutzt: die Plattform
lehnt ab, bevor der Broker gefragt wird.

**`metadata` ist der Anzeigeblock.** Ohne ihn zeigt eine Marktplatz-Kachel den
technischen Namen und sonst nichts. OSB schreibt keine Schlüssel vor; Cloud
Foundry und Tanzu Apps Manager lesen diese:

```yaml
offering:
  metadata:
    displayName: "PostgreSQL"
    longDescription: >-
      Ein PostgreSQL-Cluster, betrieben von CloudNativePG.
    providerDisplayName: "CloudNativePG"
    documentationUrl: "https://cloudnative-pg.io/documentation/"
    supportUrl: "https://github.com/cloudnative-pg/cloudnative-pg/issues"
  plans:
    - id: …
      metadata:
        displayName: "Small"
        bullets:
          - "1 Instanz, kein Failover"
```

Der Block geht unverändert durch. Ein Broker, der ihn umformt, lieferte eine
Kachel, die der Betreiber so nicht geschrieben hat.

**`planUpdateable` sagt den Planwechsel zu — und ohne die Zusage lehnt der
Broker ihn ab.** Er könnte ihn technisch: ein `PATCH` mit neuem `plan_id`
rendert das Manifest mit den Werten des neuen Plans neu. Ob der Operator
mitgeht, weiß nur die Definition — CloudNativePG lässt Speicher wachsen und
nicht schrumpfen. Und ein Wechsel ändert mehr als Größen: er kann eine Instanz
auf einen Plan mit `retainOnDeprovision` schieben, womit ein späteres
Deprovision die Daten stehen lässt.

Deshalb ist ein Wechsel ohne Zusage `422 PlanChangeNotSupported`. Derselbe Plan
ist kein Wechsel, und ein `PATCH` ohne `plan_id` bleibt unberührt —
`cf update-service -c` darf nicht daran scheitern, dass der Plan unveränderlich
ist.

**Die Zusage hat eine Richtung, und sie steht am Plan.** Beide Risiken oben
hängen am *prod*-Plan: aus ihm heraus schrumpfte der Speicher, und aus ihm
heraus verlöre die Instanz ihren Löschschutz. In die andere Richtung ist
derselbe Wechsel harmlos. Ein einzelnes Flag am Angebot kann das nicht
ausdrücken — ein Flag am Plan schon:

```yaml
plans:
  - id: …
    name: dev
    planUpdateable: true      # aus dev heraus: ja
  - id: …
    name: prod
    retainOnDeprovision: true # aus prod heraus: nein (ohne Angabe, Vorgabe false)
```

Maßgeblich ist der Plan, auf dem die Instanz **heute** liegt, nicht das Ziel.
So steht es in OSB 2.17 — die Plattform darf den Wechsel „on a Service Instance
using the given Service Plan" anfordern —, und so liest Cloud Foundry es auch:
erst der Plan der Instanz, dann als Rückfall das Angebot. Ein nicht zugesagter
Wechsel scheitert dort mit `ServicePlanNotUpdateable`, bevor der Broker
überhaupt gefragt wird; der `422` des Brokers gilt den Plattformen, die nicht
vorprüfen.

### `maintenanceInfo` — einen neuen Stand anbieten, statt ihn zu verhängen

Ein Betreiber ändert einen Plan: neues Basisimage, andere Vorgabegröße. Was
passiert mit den Instanzen, die es schon gibt?

**Ohne `maintenanceInfo` gibt es darauf keine gute Antwort.** Entweder bleiben
sie stehen, oder etwas zieht sie ungefragt nach — und ihr Besitzer erfährt in
beiden Fällen nichts. Cloud Foundry hat für genau diesen Vorgang einen Weg im
Protokoll, und er dreht die Richtung um: der Broker **bietet an**, der Besitzer
**entscheidet**.

```yaml
plans:
  - id: …
    name: dev
    maintenanceInfo:
      version: "1.4.0"                       # Semver 2.0, Pflicht
      description: "PostgreSQL 18.6, rollierender Neustart"
```

So läuft es ab:

1. Der Katalog nennt den Stand des Plans, die Instanz trägt den, unter dem sie
   zuletzt gerendert wurde.
2. Weichen beide ab, zeigt `cf services` die Instanz mit `upgrade available`,
   und `description` sagt dem Besitzer, was ihn erwartet.
3. `cf upgrade-service` schickt ein `PATCH` mit dem neuen Stand. Der Broker
   rendert neu und schreibt den Stand an die Instanz.

**Der Stand wird beim Laden geprüft.** OSB verlangt Semantic Versioning 2.0 —
eine Version, die das nicht ist, vergleicht die Plattform als Zeichenkette, und
Zeichenketten haben keine Ordnung. Eine unbrauchbare Angabe fällt deshalb beim
Start auf, nicht beim ersten Katalogabruf.

**Ein Stand, der nicht zum Plan passt, ist `422 MaintenanceInfoConflict`** — im
Provision wie im Update. Der Fall ist banal und die Folge nicht: die Plattform
hält eine Kopie des Katalogs, und eine veraltete Kopie bestellt einen Stand, den
es nicht mehr gibt. Ohne die Ablehnung entstünde eine Instanz, deren Stand
niemand kennt. Schickt die Plattform gar keinen Stand mit, wird nicht geprüft —
sie *muss* das Feld nicht kennen.

**Gespeichert wird, was angewendet wurde, nicht was der Request behauptet.**
Genau die Differenz zwischen Instanz und Plan ist die Aussage; eine Instanz, die
den Stand ihres Plans zurückspiegelt, meldete nie ein Upgrade.

Ohne Angabe fehlt das Feld im Katalog ganz. Ein leerer Block wäre eine Aussage —
er hieße „es gibt einen Stand", und die Plattform verglichene ihn.

**Im Katalog sagt das Angebot nur zu, was jeder Plan hält.** Eine Plattform, die
den Vorrang des Plans nicht umsetzt, liest die Zusage am Angebot — stünde dort
`true`, während ein Plan sie zurückzieht, erlaubte sie genau den Wechsel, den
der Plan verbietet. Die Zusage des Angebots ist deshalb das UND über die Pläne,
und jeder Plan trägt seinen aufgelösten Wert selbst.

**Zwei Felder stehen fest im Katalog und nicht in der Definition.**
`instances_retrievable` und `bindings_retrievable` sind Aussagen über den
Broker, nicht über den Operator: die GET-Endpunkte sind für jede Definition
registriert. Ein Test hält die Zusage gegen die Route.

**`maximum_polling_duration` je Plan stammt aus `readiness.timeoutSeconds`.**
Der Broker gibt die Bereitschaftsprüfung nach dieser Frist auf. Fragt die
Plattform danach weiter, wartet sie auf eine Antwort, die nicht mehr kommt;
hört sie vorzeitig auf, meldet sie einen Fehlschlag, den der Broker nicht sieht.
Zwei Zahlen für dieselbe Frist liefen auseinander, also ist es eine.

## `spec.provision`

| Feld | Pflicht | Wirkung |
|---|---|---|
| `apiVersion` | ja | Vorgabe-Gruppe/Version für Dokumente, die selbst keine nennen. |
| `kind` | ja | Vorgabe-Art, dito. |
| `template` | ja | Go-Template, das ein vollständiges Manifest rendert — oder mehrere, getrennt durch `\n---`. |

**`apiVersion` und `kind` sind mehr als eine Vorgabe.** Readiness-Prüfung,
Provisioned-Service-Suche und der Eigentümerverweis des projizierten Secrets
schlagen **immer** unter dieser Art und dem Namen `safeName` nach. In einem
Multi-Doc-Template muss das also das Hauptobjekt beschreiben, nicht irgendeines.

### Was im Template zur Verfügung steht

Beide Schreibweisen stehen nebeneinander zur Verfügung:

| klein | Go | Inhalt |
|---|---|---|
| `.instanceID` | `.InstanceID` | die rohe OSB-`instance_id` |
| `.safeName` | `.SafeName` | daraus abgeleiteter, DNS-tauglicher Objektname |
| `.plan` | `.Plan` | die `params` des Plans, überlagert von den erlaubten Benutzerparametern |
| `.bindingID` | `.BindingID` | beim Provision leer |
| `.parameters` | `.Parameters` | nur die Benutzerparameter, ohne die Plan-Vorgaben |

Einzige Hilfsfunktion: `upper`. Es gilt `missingkey=error` — ein Tippfehler im
Feldnamen ist ein Fehler, keine leere Zeichenkette.

**`{{ .safeName }}` für `metadata.name`, `{{ .instanceID }}` nur für Labels.**
`SanitizeInstanceName` macht aus der Instanz-ID einen gültigen DNS-Label-Namen:
Kleinbuchstaben, alles außerhalb `[a-z0-9-]` wird zum Bindestrich, und
**immer** das Präfix `osb-`. Das Präfix ist nicht Kosmetik — manche
Operator-Webhooks lehnen nackte GUID-Namen ab, auch wenn sie formal gültig
sind, CloudNativePG 1.24 zum Beispiel. Über 63 Zeichen wird gekürzt und ein
Stück SHA-256 der Original-ID angehängt, damit der Name eindeutig bleibt.

**`{{ .plan.x }}` ist in aller Regel die richtige Wahl, nicht
`{{ .parameters.x }}`.** Unter `.plan` steht der Wert, der gilt: die Vorgabe des
Plans, sofern der Benutzer nichts gesagt hat, sonst sein Wert. Das Template
braucht dafür keine Fallunterscheidung und keinen Vorgabewert.

`.parameters` ist die engere Sicht — nur das, was der Benutzer geschickt hat.
Sie ist dort richtig, wo das Template zwischen „nicht gesetzt" und „auf den
Vorgabewert gesetzt" unterscheiden muss. Wer sie benutzt, muss mit
`missingkey=error` rechnen: `{{ .parameters.x }}` ist ein Renderfehler, sobald
der Benutzer `x` nicht schickt.

**Beim Update gilt Verschmelzen.** Ein `PATCH` überschreibt die genannten
Schlüssel und lässt die übrigen stehen — siehe
[ADR 0007](adr/0007-user-parameters.md).

### Mehrere Objekte je Instanz

Das Template darf mehrere YAML-Dokumente enthalten, getrennt durch `---`. Je
Dokument werden fehlende `apiVersion`, `kind` und `namespace` aus der Definition
beziehungsweise dem Ziel-Namespace ergänzt. **Ein Dokument ohne
`metadata.name` ist ein harter Fehler** — ohne Namen ließe sich das Objekt
später nicht wieder löschen.

## `spec.readiness`

| Feld | Pflicht | Wirkung |
|---|---|---|
| `statusJSONPath` | ja | **gjson**-Pfad über das gesamte CR. |
| `expectedValue` | nein | Vorgabe `"True"`, Vergleich ohne Rücksicht auf Groß-/Kleinschreibung. |
| `timeoutSeconds` | nein | Frist für den Operator, gemessen ab `creationTimestamp` des CR. Ohne Angabe **600**; ein negativer Wert schaltet die Frist ab. Nach Ablauf meldet `last_operation` `failed`. |

**Es ist gjson, nicht JSONPath.** Kein führendes `$`, Array-Filter in der Form
`#(type=="Ready")`:

```yaml
statusJSONPath: 'status.conditions.#(type=="Ready").status'
expectedValue: "True"
```

Ein führender Punkt wird abgeschnitten, ein nicht auffindbarer Pfad bedeutet
**noch nicht bereit** — nie *Fehler*. Das ist gewollt, weil ein Operator die
Condition erst anlegt, wenn er sie kennt.

Damit ein Tippfehler trotzdem nicht als ewiges `in progress` endet,
unterscheidet die Auswertung zwei Fälle und schreibt den Grund in die
`description` von `last_operation`:

| Lage im CR | `description` |
|---|---|
| kein `status` | *der Operator hat noch keinen Status geschrieben* |
| `status` da, Pfad findet nichts | *der Pfad … findet im Status nichts* — **mitsamt der Condition-Namen, die wirklich da sind** |
| Pfad findet etwas Anderes | *… steht auf `"False"`, erwartet `"True"`* |

Der Zustand bleibt in allen drei Fällen `in progress`; ein Operator darf sich
Zeit lassen. Sichtbar wird der Unterschied in `cf service <name>`.

**Den Pfad ermittelt man am lebenden Objekt**, nicht aus der Dokumentation des
Operators — siehe
[how-to/add-a-service.md](how-to/add-a-service.md).

### Der Readiness-Pfad muss zum CRD des Operators passen

Zu jeder mitgelieferten Definition liegt unter
`internal/definition/testdata/crds/` der `status`-Ausschnitt aus dem CRD ihres
Operators, und `readiness_crd_test.go` rechnet den Pfad dagegen. Eine neue
Definition ohne diesen Ausschnitt lässt der Test nicht durch.

**Warum das nötig war:** fünf Definitionen trugen denselben kopierten Pfad auf
`type=="Ready"`, und drei davon konnten nie zutreffen — beweisbar am Schema,
ohne einen Operator zu starten. MinIOs `Tenant` führt gar keine `conditions`
(sondern `currentState`), Redpandas `Cluster` enumeriert genau einen
Condition-Typ (`ClusterConfigured`), und der `Redis` der opstree-Operators hat
einen `status` ganz **ohne** Eigenschaften — der API-Server schneidet dort
alles weg, was der Operator hineinschreiben will.

Was der Test leistet und was nicht: ein Schema sagt, was **möglich** ist, nicht
was der Operator **tut**. Er schließt das nachweislich Unmögliche aus. Gegen
einen echten CR gerechnet sind nur `cnpg-postgresql` und `rabbitmq-cluster`.

Den Ausschnitt erzeugt man aus dem CRD des Operators — aus dem Cluster:

```bash
kubectl get crd <plural>.<gruppe> -o json | \
  python3 -c 'import json,sys,yaml; d=json.load(sys.stdin); yaml.safe_dump({
    "group": d["spec"]["group"], "kind": d["spec"]["names"]["kind"],
    "versions": [{"name": v["name"], "status": v["schema"]["openAPIV3Schema"]["properties"].get("status")}
                 for v in d["spec"]["versions"]]}, sys.stdout, sort_keys=False)'
```

## `spec.bind`

| Feld | Pflicht | Wirkung |
|---|---|---|
| `credentialsFromSecret` | ja, außer bei `provisionedService` | Go-Template für den Secret-Namen; verfügbar sind nur `instanceID` und `safeName`. Dient zusätzlich als Rückfallebene. |
| `credentialKeys` | nein | Auswahl der durchzureichenden Schlüssel. Leer = alle. **Wird ignoriert, sobald `mapping` gesetzt ist.** |
| `provisionedService` | nein | Secret-Namen aus `.status.binding.name` des CR lesen (CNCF Provisioned Service). |
| `type` | nein | Well-known-Diensttyp, `^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`. Pflicht bei `projectSecret`. |
| `provider` | nein | Implementierung hinter dem Typ. |
| `mapping` | nein | Formt das Ergebnis. **Ersetzt, erweitert nicht.** |
| `projectSecret` | nein | Credentials zusätzlich als spec-konformes Secret in den Ziel-Namespace schreiben. |
| `extraLabels` | nein | Zusätzliche Labels, **nur** auf dem projizierten Secret. |
| `fromStatus` | nein | **Werte aus dem Status anderer Objekte.** Braucht `mapping`. Siehe unten. |

**Ohne `mapping` landet alles im Binding.** Jeder Schlüssel des
Operator-Secrets wird durchgereicht — auch Konfigurationsdateien. Beim
RabbitMQ-Operator waren das `default_user.conf` und `connection_string`, die in
einem Binding nichts verloren haben. Mit `mapping` besteht das Ergebnis **genau**
aus den genannten Schlüsseln plus `type` und `provider`. Ein Adapter, der
zusätzlich noch alle Originalschlüssel durchreicht, macht das Ergebnis
unvorhersehbar und den Zweck zunichte.

`type` und `provider` werden **nach** dem Mapping gesetzt. Ein Mapping-Eintrag
namens `type` kann den Wert aus der Definition also nicht stillschweigend
überschreiben.

### `fromStatus` — wenn die Adresse nicht im Secret steht

Der Operator schreibt in sein Secret, was **innerhalb** des Clusters gilt.
CloudNativePG trägt dort den blanken Servicenamen ein, `osb-…-rw`. Eine
Cloud-Foundry-Anwendung läuft davon abgeschottet und erreicht diese Adresse
nie — der ganze Lebenszyklus ist grün, und das Binding ist trotzdem wertlos.

Die Adresse, die zählt, steht dann im **Status eines anderen Objekts**: der
externen Adresse eines Service vom Typ `LoadBalancer`, den dieselbe Vorlage als
zweites Dokument anlegt.

```yaml
bind:
  credentialsFromSecret: "{{ .safeName }}-app"
  fromStatus:
    - name: externerHost
      apiVersion: v1
      kind: Service
      objectName: "{{ .safeName }}-extern"    # leer = das provisionierte CR
      jsonPath: 'status.loadBalancer.ingress.0.ip'
  mapping:
    - name: username
      from: username
    - name: host
      value: "{{ .fromStatus.externerHost }}"
    - name: uri
      value: "postgres://{{ .credentials.username }}:{{ .credentials.password }}@{{ .fromStatus.externerHost }}:5432/app"
```

**Der Broker liest die Adresse, er stellt sie nicht her.** Einen Service vom Typ
`LoadBalancer` anzulegen ist Sache der Vorlage, und dass er eine Adresse bekommt,
Sache des Betreibers — der Broker beantwortet nur eine Frage, die gerade jemand
gestellt hat ([ADR 0011](adr/0011-broker-operator-boundary.md)).

**`jsonPath` gilt für das ganze Objekt**, nicht nur für `status` — dieselbe
gjson-Schreibweise wie bei [`readiness.statusJSONPath`](#specreadiness), damit
niemand zwei Dialekte lernen muss. `spec.ports.0.nodePort` ist damit genauso
lesbar wie ein Status-Feld.

**`fromStatus` ohne `mapping` ist ein Startfehler.** Die gelesenen Werte hätten
keinen Weg in die Credentials, und eine Definition, die aussieht, als täte sie
etwas, ist schlimmer als eine, die fehlt.

**Ein fehlender Wert und ein falscher Pfad sehen gleich aus** — beide Male
findet gjson nichts. Der Broker unterscheidet sie am tiefsten Pfad, den es
wirklich gibt:

| Lage | Meldung | Was zu tun ist |
|---|---|---|
| Objekt fehlt | nennt Art, Name und Namespace | Vorlage prüfen |
| Struktur da, Blatt fehlt | „… ist noch nicht vergeben — später erneut binden" | **warten** |
| Schon der zweite Abschnitt fehlt | nennt den Pfad und was der Status wirklich enthält | Definition prüfen |

Der Unterschied ist keine Feinheit: einmal soll der Betreiber warten, einmal
seine Definition anfassen. Eine LoadBalancer-Adresse wird nicht in dem Moment
vergeben, in dem der Service entsteht.

**Was gelesen wird, braucht ein Recht.** Steht die Art nicht in
`rbac.operatorCRDs`, scheitert nicht das Provision, sondern der **Bind** — und
zwar erst, wenn ein Kunde ihn aufruft. Ein Wächter im Chart hält beides
gegeneinander.

### Mapping-Einträge

| Feld | Wirkung |
|---|---|
| `name` | Schlüssel im Ergebnis, eindeutig. |
| `from` | Schlüssel im Operator-Secret. **Fehlt er zur Bindezeit, ist das ein harter Fehler** — bewusst kein stilles Weglassen. |
| `value` | Go-Template über `.credentials.<key>`, etwa zum Zusammensetzen einer URI. |

Genau eines von `from` und `value` ist erforderlich. `value`-Templates werden
schon beim **Laden** der Definition übersetzt, nicht erst beim Binden — ein
kaputtes Template bricht den Start ab, nicht den Kundenrequest.

## Beispiel 1: die einfache Form

`definitions/cnpg-postgresql.yaml`, gekürzt auf das Wesentliche:

```yaml
apiVersion: broker.osb.io/v1alpha1
kind: ServiceDefinition
metadata:
  name: cnpg-postgresql
spec:
  offering:
    id: f48a9e21-cnpg-0000-0000-000000000001   # für immer stabil
    name: cnpg-postgresql
    bindable: true
    tags: [postgresql, database, cnpg]
    plans:
      - id: plan-small-0000-0000-000000000001
        name: dev
        params: { storageSize: 1Gi, instances: 1 }
      - id: plan-large-0000-0000-000000000002
        name: prod
        params: { storageSize: 10Gi, instances: 3 }

  provision:
    apiVersion: postgresql.cnpg.io/v1
    kind: Cluster
    template: |
      apiVersion: postgresql.cnpg.io/v1
      kind: Cluster
      metadata:
        name: {{ .safeName }}                  # osb-<guid>, nicht die nackte GUID
        labels:
          app.kubernetes.io/managed-by: osb-broker-go
          osb.io/instance-id: {{ .instanceID }}  # im Label ist die rohe ID in Ordnung
      spec:
        instances: {{ .plan.instances }}
        storage:
          size: {{ .plan.storageSize }}

  readiness:
    statusJSONPath: 'status.conditions.#(type=="Ready").status'
    expectedValue: "True"

  bind:
    credentialsFromSecret: "{{ .safeName }}-app"   # Namenskonvention von CNPG
```

Wirkung: `cf create-service cnpg-postgresql prod mydb` legt einen `Cluster`
namens `osb-<instanz-guid>` im Space-Namespace an, drei Instanzen, 10Gi.
`cf create-service-key` reicht **alle** Schlüssel des Secrets `osb-<guid>-app`
durch — bei CNPG sind das `username`, `password`, `host`, `port`, `dbname`,
`uri`, `jdbc-uri`, `pgpass` und `user`.

## Beispiel 2: alle Merkmale

`definitions/rabbitmq-cluster.yaml` unterscheidet sich nur im `bind`-Block, und
der zeigt jedes Merkmal, das das Schema kennt:

```yaml
  bind:
    provisionedService: true                              # 1
    credentialsFromSecret: "{{ .safeName }}-default-user" # 2
    type: rabbitmq                                        # 3
    provider: rabbitmq-cluster-operator
    projectSecret: true                                   # 4
    mapping:                                              # 5
      - { name: username, from: username }
      - { name: password, from: password }
      - { name: host,     from: host }
      - { name: port,     from: port }
      - name: uri
        value: "amqp://{{ .credentials.username }}:{{ .credentials.password }}@{{ .credentials.host }}:{{ .credentials.port }}/"
```

1. **Der Operator sagt selbst, wo die Credentials liegen** — der Broker liest
   `.status.binding.name` am CR, statt ein Namensschema nachzubauen. Der Pfad ist
   absichtlich nicht konfigurierbar: wäre er es, wäre es wieder eine Konvention
   und kein Standard.
2. **Rückfallebene** für Operator-Versionen, die das Feld noch nicht füllen.
3. **Diensttyp und Anbieter** landen in den Credentials und im Secret-Typ.
4. **Zusätzlich ein spec-konformes Secret** im Ziel-Namespace, für Konsumenten
   außerhalb von Cloud Foundry. Braucht `rbac.projectedBindingSecrets: true` im
   Helm-Chart, sonst scheitert das Schreiben.
5. **Die Zielform**, exakt: `username`, `password`, `host`, `port`, `uri` — dazu
   `type` und `provider`. Nichts sonst.

Das projizierte Secret heißt `osb-<binding-guid>-binding`, trägt den Typ
`servicebinding.io/rabbitmq` und gehört dem provisionierten CR. Wird die Instanz
gelöscht, räumt Kubernetes es mit ab, auch ohne vorheriges Unbind.

## Felder, die nichts tun

Damit niemand Zeit damit verliert:

| Feld | Was man erwartet | Was passiert |
|---|---|---|
| `metadata.annotations` | Steuerung des Verhaltens | der Go-Typ kennt nur `name` |

### Was ein Angebot dem Entwickler schuldet

Der Katalog ist das Einzige, was ein Entwickler vom Dienst sieht, bevor er
`cf create-service` tippt. Was dort nicht steht, muss er in einem fremden
Repositorium suchen — oder er provisioniert und probiert.

`cnpg-pgvector` ist das Beispiel, an dem sich das ablesen lässt. Der
Anzeigeblock nennt vier Dinge, die man sonst nur durch Nachsehen erfährt:

| Was der Entwickler wissen muss | Wo es steht |
|---|---|
| **Welche Version.** PostgreSQL 18, pgvector 0.8.1 | `offering.metadata.longDescription` |
| **Was schon getan ist.** `CREATE EXTENSION` ist gelaufen, `vector` und `<->` stehen in `app` bereit | ebenda |
| **Was es nicht ist.** Kein zweites System — dieselben Zugangsdaten, dieselbe Clientbibliothek | ebenda |
| **Wann man es nicht nimmt.** Wer keine Vektoren braucht, nimmt `cnpg-postgresql`; dieses Angebot ist an PostgreSQL 18 gebunden | ebenda |
| **Was der Plan kostet und hergibt.** Instanzen, Speicher, Obergrenze, Löschverhalten | `plan.metadata.bullets` |

**Die Regel dahinter:** ein Angebot beschreibt die *Zusage*, nicht die Technik.
„Betrieben von CloudNativePG" gehört hinein, weil es sagt, wer Failover und
Wartung übernimmt. Der Name des Erweiterungsimages gehört nicht hinein — er
ändert sich, und der Entwickler kann damit nichts anfangen.

**Und was der Plan durchsetzt, muss er auch sagen.** `parameterLimits` steht als
Plan-Schema im Katalog; steht die Obergrenze zusätzlich in den `bullets`, sieht
sie ein Mensch, bevor er sie überschreitet.

## Der Stand einer Instanz gegenüber ihrem Plan

Der Broker liest die Definitionen **beim Start**. Eine geänderte Definition
fasst deshalb von sich aus nur neue Instanzen an: wer den Plan `dev` von 1Gi
auf 2Gi hebt, hebt ihn für die nächste Instanz und lässt die laufenden stehen.

**Der Weg für die laufenden ist [`maintenanceInfo`](#maintenanceinfo--einen-neuen-stand-anbieten-statt-ihn-zu-verhängen)**, nicht ein Zeitgeber
im Broker. Wer den Plan ändert, hebt seinen Stand; die Plattform zeigt den
Instanzen mit älterem Stand `upgrade available`, und ihr Besitzer löst das
Upgrade aus. Der Broker rendert dann in einem Request neu — mit
`last_operation`, mit einem Fehler, den jemand sieht, und mit einer
Entscheidung, die jemand getroffen hat.

**Der Broker kennt keinen Zeitgeber.** Nichts ändert eine bestehende Instanz
ohne einen Request. Eine Schleife, die den Bestand periodisch nachzieht, wäre
Arbeit eines Controllers, nicht eines Brokers — was auch dann passiert, wenn
niemand fragt, gehört auf die Seite des Operators. Und sie wäre dem Besitzer
einer Instanz unsichtbar: sie änderte sich, ohne dass er es sähe oder wollte.

### Der Planwechsel ist kein Upgrade

Ein Wechsel auf einen anderen Plan ist etwas anderes als ein neuer Stand
desselben Plans. Er ist nur in
eine Richtung sicher — CloudNativePG lässt Speicher wachsen und nicht
schrumpfen —, und diese Richtung gehört an den Plan, nicht in eine Schleife:
`planUpdateable` je Plan sagt zu, welcher Plan verlassen werden darf. Solange
keine ausgelieferte Definition das zusagt, lehnt der Broker den Wechsel mit
`422` ab.

## Wenn eine Definition ausgerollt wird

Der Broker liest das Definitionsverzeichnis **beim Start**. Eine geänderte
Definition wirkt erst nach einem Neustart des Pods — das Helm-Chart trägt
bewusst keine Prüfsummen-Annotation auf dem Pod-Template. Wer die
Entwicklungsplattform nutzt, bekommt den Neustart über `make broker-deploy`
mitgeliefert; siehe
[how-to/add-a-service.md](how-to/add-a-service.md).

Zwei Tests reden beim Bauen mit: `internal/definition/catalog_test.go` verlangt,
dass jede Datei in `definitions/` parst, und `schema_sync_test.go`, dass jedes
Go-Feld im JSON-Schema steht. Ein neues Feld ohne Schema-Eintrag lässt die Suite
scheitern.
