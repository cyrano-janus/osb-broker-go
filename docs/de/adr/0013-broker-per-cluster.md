# ADR 0013: Der Broker ist je Cluster, nicht je Dienst

> [English](../../en/adr/0013-broker-per-cluster.md) · Führende Fassung: deutsch

**Status:** angenommen · **Betrifft:** das Chart (`definitions.files`, `rbac`, `postgresImageCatalog`), die Registrierung an der Plattform, die Grenze zwischen Broker und Operator-Version

## Kontext

Wer mehrere Dienste anbietet — PostgreSQL, RabbitMQ, einen Schlüssel-Wert-Speicher,
einen Geheimnisspeicher —, muss entscheiden, wie sie auf Kubernetes-Cluster
verteilt werden. Drei Schnitte stehen zur Wahl: ein Cluster je Instanz, ein
Cluster je Dienstart, ein Cluster für alles. Die Entscheidung hängt an einer
Vorfrage, die oft falsch beantwortet wird: **braucht jeder Dienst seinen eigenen
Broker?**

Die Annahme ist naheliegend, weil je Dienst ein anderer Operator ausgerollt
wird. Sie trägt aber nicht. Gemessen am 2026-11-29, ohne Cluster, ein Prozess:

```
$ DEFINITIONS_DIR=./definitions ./broker &
$ curl -s -u dev:dev -H 'X-Broker-API-Version: 2.17' localhost:8080/v2/catalog \
    | jq -r '.services[].name'
cnpg-pgvector
cnpg-postgresql
rabbitmq-cluster
```

Ein Prozess, ein Port, eine Registrierung, drei Angebote. Das ist die Bauform
aus [ADR 0002](0002-declarative-service-definitions.md): eine Engine, N
Definitionen. Ein neuer Dienst ist eine YAML-Datei und ein Operator im selben
Cluster, kein zweites Deployment.

**Was der Broker an einen Cluster bindet.** Er läuft im Cluster seiner
Operatoren ([ADR 0009](0009-deployment-model.md)) und erreicht nur diesen. Die
Zahl der Broker folgt also aus der Zahl der Cluster, nicht aus der Zahl der
Dienste. Welche Dienste ein Deployment anbietet, entscheidet allein die Auswahl
der Definitionen in den Chart-Werten (`definitions.files`).

**Was zwei Broker im selben Cluster voneinander trennt, und was nicht.** Der
Zustand eines Brokers liegt als `OSBServiceInstance` und `OSBServiceBinding` in
seinem Pod-Namespace (`main.go`, `STORE_BACKEND=crd`). Zwei Broker im selben
Namespace sähen gegenseitig ihre Instanzen. Die Chart-Namen für Deployment,
Service, Zertifikat und ClusterRole leiten sich vom Release-Namen ab und
kollidieren nicht. Der `ClusterImageCatalog` für PostgreSQL ist clusterweit mit
festem Namen (`postgresImageCatalog.name`), nur eine Installation darf ihn
anlegen; das Chart hat dafür `existing: true`. Die Zustands-CRDs werden einmal
je Cluster installiert. Objektnamen der Instanzen sind `osb-<guid>` und damit
global eindeutig, ein geteilter Mandanten-Namespace kollidiert nicht.

**Was die Plattform bei mehreren Brokern tut.** Gemessen am 2026-11-29 auf der
Entwicklungsplattform (Cloud Foundry auf kind, CAPI 3.229.0): derselbe Broker
ein zweites Mal unter anderem Namen registriert, mit identischen Dienstnamen
und identischen Service-IDs.

```
$ cf create-service-broker osb-broker-zwei … → OK
$ cf marketplace
cnpg-postgresql   small, large   …   osb-broker-go
cnpg-postgresql   small, large   …   osb-broker-zwei
$ cf create-service cnpg-postgresql small x
Service offering 'cnpg-postgresql' is provided by multiple service brokers.
Specify a broker name by using the '-b' flag.
```

Cloud Foundry lehnt weder gleiche Namen noch gleiche IDs über Broker hinweg
ab; die Dokumentation sagt dasselbe (Service-IDs müssen nur innerhalb eines
Brokers eindeutig sein). Gleiche Namen kosten jeden Nutzer bei jedem Aufruf
das Flag `-b`.

**Was den Broker nicht an einen Operator bindet.** `go.mod` enthält keine
Bibliothek eines Operators, nur Kubernetes, Gin, Prometheus und gjson. Jede
Operator-Ressource ist im Code ein `unstructured.Unstructured`. Der Vertrag mit
einem Operator steht vollständig in der Definition: `apiVersion` und `kind`,
das Template, der Readiness-Pfad auf den Status, der Name des
Credentials-Secrets. Dass CloudNativePG Bereitschaft über eine andere Condition
meldet als RabbitMQ, lebt in zwei YAML-Dateien, nicht in zwei Codepfaden.
Abgesichert ist das je Definition gegen das CRD-Schema des Operators
(`readiness_crd_test.go`) und gegen den laufenden Operator (`make conformance`
in der Entwicklungsplattform, Versionen in deren `versions.env`).

## Entscheidung

> **Der Broker ist je Cluster, nicht je Dienst. Jede Aufteilung der
> Definitionen auf Cluster ist zulässig, und mehrere Broker dürfen sich einen
> Cluster teilen. Die Vorgabe ist ein Cluster mit einem Broker.**

Im Einzelnen:

1. **Ein Deployment bedient alle Definitionen, die ihm die Chart-Werte geben.**
   Ein neuer Dienst ist eine Definition, kein Deployment. Dasselbe Image und
   derselbe Chart werden einmal oder mehrmals installiert; `definitions.files`
   entscheidet je Installation, was sie anbietet.

2. **Jede Aufteilung auf Cluster ist zulässig** — von einem Cluster für alles
   bis zu einem Cluster je Operator. Die kleinste Einheit eines Clusters ist
   **ein Operator mit allen Definitionen, die ihn brauchen**: `cnpg-postgresql`
   und `cnpg-pgvector` brauchen denselben CloudNativePG-Operator und gehören
   deshalb immer in denselben Cluster.

3. **Mehrere Broker dürfen sich einen Cluster teilen, je Broker ein eigener
   Namespace.** Geteilt werden die Operatoren, die Mandanten-Namespaces, die
   Zustands-CRDs und der `ClusterImageCatalog`; den Katalog legt genau eine
   Installation an, jede weitere setzt `postgresImageCatalog.existing: true`.
   Zwei Broker im selben Namespace sind ein Fehler, kein Schnitt.

4. **Die Vorgabe ist ein Cluster je Umgebung mit einem Broker.** Eine
   Aufteilung braucht einen benannten Grund: getrennte Verantwortung zweier
   Teams, getrennter Lebenszyklus einer unsicheren Definition, getrennte
   Zugänge für verschiedene Marktplätze, oder ein anderes Sicherheitsprofil.
   „Ein Dienst braucht einen eigenen Broker" ist kein Grund.

5. **Ein Geheimnisspeicher bekommt einen eigenen Cluster.** Ein Broker darf
   mit seinem ServiceAccount Secrets lesen; neben einem Geheimnisspeicher ist
   das der schwerste Punkt im Cluster. Ist der Speicher nicht bestellbar,
   läuft in seinem Cluster kein Broker.

6. **Dienstnamen sind über alle Broker einer Plattform verschieden.** Nicht
   weil die Plattform es verlangt, sondern weil gleiche Namen die Nutzer bei
   jedem Aufruf nach dem Broker fragen lassen.

7. **Der Code bleibt operatorfrei.** Keine Bibliothek eines Operators in
   `go.mod`, kein Codepfad je Operator. Was ein Operator anders macht, steht
   in seiner Definition. Die Version eines Operators ist Sache der Plattform
   und wird je Definition gegen Schema und laufenden Operator geprüft.

## Konsequenzen

- **Die Rechte müssen vor einer Aufteilung auf den Namespace.** Das Chart gibt
  jedem Broker eine ClusterRole mit clusterweitem `get` auf Secrets
  (`rbac.secretsAcrossNamespaces`). Drei Broker sind drei ServiceAccounts, die
  jedes Secret im Cluster lesen dürfen; die Aufteilung vergrößert den
  Schadensradius, statt ihn zu verkleinern. [ADR 0010](0010-instance-namespace.md)
  sieht die Beschränkung auf den Instanz-Namespace vor; das Chart hat dafür
  **noch keinen Schalter**. Bis er da ist, ist Punkt 3 zulässig, aber nicht
  empfohlen.

- **Zwei Broker nebeneinander sind noch nicht gelaufen.** Punkt 3 ist aus dem
  Code hergeleitet (Zustand je Pod-Namespace, Namen je Release, Katalog mit
  festem Namen) und nicht gemessen. Die Gegenprobe ist eine zweite
  Installation des Charts auf der Entwicklungsplattform mit einer Teilmenge
  der Definitionen, registriert unter eigenem Namen, mit einem Provision je
  Broker. Bis sie gelaufen ist, steht dieser Vermerk hier.

- **Ein Operator-Update ist eine Einheit, kein Handgriff.** Heute sind es drei
  getrennte Schritte: Version in `versions.env` heben, den CRD-Ausschnitt unter
  `internal/definition/testdata/crds/` neu erzeugen, `make conformance` laufen
  lassen. Nichts erzwingt die Reihenfolge, und der Ausschnitt trägt nicht die
  Operator-Version, aus der er stammt. Vorgesehen, nicht gebaut: ein
  Makefile-Ziel der Plattform, das die drei Schritte als eines ausführt, und
  ein Versionsvermerk im Kopf jedes Ausschnitts, den ein Test gegen die
  gepinnte Version hält.

- **Bandbreite ist kein Argument für einen Cluster-Schnitt.** Datenverkehr der
  Anwendungen und Replikation der Dienste laufen über Knoten-NICs und
  Speicher-IOPS; ein zweiter Cluster auf derselben Hardware hat davon nicht
  mehr, und eine Trennung über Cluster fügt jeder Verbindung einen
  LoadBalancer-Hop hinzu. Lärmende Nachbarn trennt man innerhalb eines
  Clusters über Node-Pools je Dienstklasse. Kubernetes kennt kein
  Bandbreitenkontingent je Namespace; Limits je Pod hängen von der CNI ab und
  sind hier nicht gemessen.

- **Sicherheit in einem gemeinsamen Cluster hat vier Bedingungen.**
  Broker-Rechte auf den Instanz-Namespace beschränkt, etcd verschlüsselt,
  sensible Arbeitslasten auf eigenem Node-Pool mit Default-Deny-Netz, TLS
  zwischen den Komponenten. Fehlt eine, ist der eigene Cluster die einfachere
  Antwort, weil er alle vier auf einmal erzwingt — das ist Punkt 5.

- **Ein Cluster je Instanz ist kein Schnitt dieses Brokers.** Er übersetzt OSB
  in Operator-Ressourcen innerhalb eines Clusters. Ein Broker, der Cluster
  anlegt, wäre ein anderes Produkt.

## Abgrenzung

**Nicht entschieden ist, ob ein Geheimnisspeicher je ein bestellbarer Dienst
wird.** Dann gälte Punkt 5 je Instanz, und der Broker lieferte Zugangsdaten zu
einem Geheimnisspeicher über `VCAP_SERVICES` im Klartext. Eine
CredHub-Referenz statt des Klartexts wäre dafür Voraussetzung; sie ist nicht
gebaut.

**Nicht entschieden ist der Namespace je Mandant.** Dieses ADR sagt, wie viele
Broker in wie vielen Clustern laufen. Wo deren Instanzen liegen, sagt
[ADR 0010](0010-instance-namespace.md): ein konfiguriertes Template über Org
und Space, nie eine Instanz. Ein Namespace je Instanz ist weder vorgesehen noch
empfohlen, weil der Broker Namespaces nie entfernt.

**Nicht berührt ist [ADR 0011](0011-broker-operator-boundary.md).** Ob ein
Operator von einem oder von drei Brokern angesprochen wird, ändert nichts
daran, wem der Lebenszyklus gehört.
