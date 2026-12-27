# Bekannte Probleme

> [English](../en/known-issues.md) · Führende Fassung: deutsch

Diese Liste ist bewusst vollständig und bewusst unbeschönigt. Wer den Broker
weiterentwickelt, soll die Minen kennen, bevor er hineinläuft.

**Langfassung je Befund:** `cfk8s-platform/FINDINGS.md`. Dort steht das
Messprotokoll mit Beobachtung, verifizierter Ursache und Vorschlag, sortiert
nach Schwere und nach Quelle des Durchlaufs. Hier steht die Kurzform mit der
Codestelle — und, was dort fehlt, die Einordnung: **blockiert es eine
Zielplattform oder nur die Entwicklungsplattform?** Was das unterscheidet, steht
in [target-platforms.md](target-platforms.md).

## Funktionale Lücken

**Ein offener Punkt blockiert jede Zielplattform: der Ziel-Namespace.**

Der Broker leitet den Namespace der Operator-Ressourcen aus der Space-GUID ab.
Auf einer Plattform, die je Space einen Kubernetes-Namespace anlegt, geht das
auf. **Cloud Foundry legt keinen an** — Spaces sind Datensätze im Cloud
Controller, keine Kubernetes-Objekte. Jedes Provision endet dort mit

```
Service broker error: apply Cluster "osb-...": namespaces "<space-guid>" not found
```

**Der Weg steht als [ADR 0010](adr/0010-instance-namespace.md) zur Annahme
bereit:** der Betreiber konfiguriert die Abbildung über ein Template auf den
Provision-Kontext, die Vorgabe ist ein fester Namespace, und der Broker legt
keinen an, solange es ihm niemand ausdrücklich erlaubt. Verworfen sind dort zwei
naheliegende Wege mit Begründung — die CF-Annotationen (sie setzt der Mandant
selbst) und eine Zuordnungstabelle je Space (ein Ticket je Space).

**Gebaut ist davon nichts.** Der Codeweg ist `targetNamespace` in
`internal/handlers/definition_instances.go`; die Herkunft der GUID steht in
`internal/broker/context.go`. Bestehende Instanzen sind nicht betroffen, ihr
Namespace ist gespeichert. Bis das Feld da ist, legt die Entwicklungsplattform
den Namespace von Hand an — eine Krücke, und sie ist dort auch so beschriftet.

Sonst blockiert kein offener Punkt eine Zielplattform.

## Strukturelle Probleme

## Definitionen und Deployment

**Jeder ausgelieferte Readiness-Pfad ist gegen einen laufenden Operator
gerechnet.** `cnpg-postgresql`, `cnpg-pgvector` und `rabbitmq-cluster` laufen in
der Entwicklungsplattform. Der Pfad von `seaweedfs-s3` — die Condition `Ready`
an `S3Credentials` — ist über Cloud Foundry auf der Entwicklungsplattform abgenommen.

Trifft ein Pfad daneben, meldet `last_operation` den Grund samt der
Condition-Namen, die der Operator tatsächlich führt, und der Vorgang endet nach
`timeoutSeconds` in `failed` statt in einer endlosen Abfrage.

**`opensearch-cluster` ist über Cloud Foundry abgenommen, nicht auf einem
Zielsystem.** Der Ablauf aus [add-a-service.md](how-to/add-a-service.md)
Schritt 7 ist auf der Entwicklungsplattform für `dev` (ein Knoten) und `prod`
(drei Knoten) gegen Operator 3.0.0 (Helm-Chart 3.0.14) belegt, einschließlich
HTTPS-Zugang mit den Admin-Zugangsdaten. Aus einer CF-App ist nur die
TCP-Erreichbarkeit von Port 9200 geprüft, nicht die TLS-Anmeldung. Die
Definition hat sieben Grenzen:

- **Zwei Major-Versionen, nur aufwärts.** Der Besitzer wählt mit
  `majorVersion` `2` (Vorgabe, 2.19.9) oder `3` (3.10.1); den Patch-Stand legt
  die Definition fest. Von 2 nach 3 geht es mit
  `cf update-service <name> -c '{"majorVersion":"3"}'`. Das
  Update meldet sofort Erfolg, der Operator tauscht die Knoten danach noch
  minutenlang. Nach dem Wechsel lehnt der Webhook des Operators den Rückweg ab;
  der Broker reicht den Grund durch, aber als `500`, weil Kubernetes ihn als
  „Forbidden“ meldet wie fehlende Rechte. **Während** des Wechsels lässt der
  Webhook den Rückweg zu: dann nicht auf `2` zurückstellen, vermutlich starten
  schon gehobene Knoten sonst nicht mehr (nicht gemessen). Der Broker sichert
  vor dem Wechsel nichts. Was sich in 3 ändert, steht in den
  [Breaking Changes](https://docs.opensearch.org/latest/breaking-changes/).
- **Ein Zugang je Instanz.** Alle Bindings teilen das Admin-Secret
  `<name>-admin-password`. Ein einzelnes Binding lässt sich weder sperren noch
  rotieren. Zugänge je Binding gibt der Operator nicht her: `OpensearchUser`
  ist deprecated und verlangt ein vorgegebenes Passwort-Secret (ADR 0011).
- **TLS ohne CA im Binding.** Der Operator signiert das HTTP-Zertifikat mit
  einer eigenen CA (`<name>-ca`). Das Binding liefert sie nicht mit; ein Client
  kann das Zertifikat damit nicht prüfen.
- **Der Host ist clusterintern** (`<name>.<namespace>.svc`). Erreichbar ist er
  nur für Workloads mit Zugang zum Cluster-Netz.
- **Ein Secret bleibt nach dem Deprovision stehen:** `<name>-dashboards-password`.
  Der Operator legt es ohne ownerReference an. Das PVC geht im Plan `dev` mit,
  weil die Definition `persistentVolumeClaimRetentionPolicy.whenDeleted: Delete`
  setzt. Im Plan `prod` (`retainOnDeprovision: true`) löscht der Broker das CR
  nicht; CR, PVCs und Secrets bleiben gewollt stehen (bei der Abnahme belegt:
  CR und drei PVCs). Wer die Daten nicht mehr braucht, löscht das CR von Hand;
  die PVCs gehen dann mit.
- **Ein privilegierter Init-Container.** Der Operator setzt
  `vm.max_map_count` per Vorgabe (`general.setVMMaxMapCount: true`) über einen
  privilegierten Init-Container. Ein Namespace mit Pod Security `restricted`
  lässt ihn nicht zu; dort muss der Knoten den Wert selbst mitbringen.
- **Die `uri` im Binding kodiert die Zugangsdaten nicht.** Benutzer und
  Passwort stehen roh im Userinfo-Teil; ein Zeichen wie `/` oder `@` im
  Passwort machte die URI ungültig. Dasselbe gilt für `rabbitmq-cluster`. Ob
  die Operatoren solche Zeichen erzeugen, ist nicht geprüft. Abhilfe braucht
  eine Template-Funktion zum Kodieren in der Engine; bis dahin sind `username`
  und `password` die verlässlichen Schlüssel.

**`Dockerfile` gibt `EXPOSE 8080` an**, während das Chart mit TLS auf 8443
lauscht. Folgenlos, aber irreführend.

**Ein Datensatz ohne Plan-ID verliert den Löschschutz.** Das Schema der
Instanz-CRD erlaubt `planID` leer. Der Broker schreibt beim Provision immer
Service und Plan; ein leerer Wert entsteht nur durch einen beschädigten oder
von Hand angelegten Datensatz. Dann ist der Plan unbekannt, und das
Deprovision löscht wie dokumentiert — auch bei einem Plan mit
`retainOnDeprovision`. Abhilfe wäre, `planID` im Schema zur Pflicht zu machen.

**Ein Planwechsel parallel zum Deprovision kann den Löschschutz verfehlen.**
Das Deprovision liest den Datensatz einmal und entscheidet danach. Stellt ein
gleichzeitiges `PATCH` dieselbe Instanz in diesem Augenblick auf einen Plan
mit `retainOnDeprovision` um, gilt noch der alte Plan. Das Fenster ist kurz
(zwischen Lesen und Löschen liegt nur Nachschlagen im Speicher), aber nicht
null. Ob Cloud Foundry zwei Operationen auf derselben Instanz gleichzeitig
zulässt, ist hier nicht geprüft. Schließen ließe es sich mit einer
Versionsprüfung auf dem Datensatz (Review Codex 2026-12-11, bewusst
zurückgestellt).

## Toter Code

Nichts davon schadet, alles davon kostet Lesezeit:

| Stelle | Zustand |
|---|---|
| `internal/definition/operator.go` | `ApplyCR` und `ApplyManifests` nur noch aus Tests gerufen; `jsonField` ungenutzt |
| `internal/definition/render.go` | die Methoden `instanceID()` und `safeName()` sind unerreichbar; der Mechanismus ist `lowerCase()` |
| `internal/definition/engine.go`, `internal/handlers/*` | `var _ = …` als Import-Halter |
| `internal/handlers/engine.go` | `NewEngineHolder` nimmt einen Namespace entgegen und verwendet ihn nicht |
| `.github/workflows/ci.yml` | `actions/setup-go` steht im Job `conformance` doppelt |

## Die Entwicklungsplattform

Die Entwicklungsplattform ist **echtes Cloud Foundry auf kind** —
`cloud_controller_ng`, UAA, Diego, gorouter. Was sie über das Protokoll sagt,
gilt auch auf einem Zielsystem, weil es dieselbe Software ist.

**Zwei Dinge kann sie trotzdem nicht sagen.** Der Broker liegt dort im selben
Kubernetes-Cluster wie die Plattform; auf einem Zielsystem läuft er getrennt
([ADR 0009](adr/0009-deployment-model.md)). Und der Cloud Controller prüft dort
das Zertifikat des Brokers nicht — er läuft mit `skip_cert_verify: true`. Eine
gelungene Registrierung über `https` ist deshalb **keine** Aussage über den
Vertrauensanker. Einordnung in [target-platforms.md](target-platforms.md).

## Empfohlene Reihenfolge

1. **Ein Durchlauf gegen ein Zielsystem.** Alles bisher Belegte stammt von der
   Entwicklungsplattform. Was dort nicht entschieden werden kann, ist der
   **Vertrauensanker**: eine fremde Plattform prüft das Zertifikat des Brokers
   gegen ihren eigenen Speicher, und welcher der drei Wege gilt, entscheidet
   der Betreiber des Zielsystems — das ist eine Absprache, kein Code.

   Die Bauform steht dagegen fest: der Broker läuft als Kubernetes-Deployment
   im Cluster der Operatoren ([ADR 0009](adr/0009-deployment-model.md)). Damit
   ist auch entschieden, dass er ein Controller sein darf.
2. **Was ein managed Dienst braucht.** Kontingente, Löschschutz und die
   Bestandsübersicht stehen; offen sind Sicherung und Wiederherstellung,
   Point-in-Time-Recovery und Upgrades bestehender Instanzen. Die Liste mit
   dem jeweiligen Stand steht in
   [target-platforms.md](target-platforms.md); seit
   [ADR 0008](adr/0008-depth-over-breadth.md) geht die Arbeit dorthin und nicht
   in weitere Katalogeinträge.

   **Upgrades gehen über das Protokoll.** `maintenanceInfo` je Plan: der
   Katalog nennt den Stand, die Instanz merkt sich den angewendeten,
   `cf services` zeigt die Differenz als `upgrade available`,
   `cf upgrade-service` löst aus, und ein veralteter Stand ist
   `422 MaintenanceInfoConflict`. Der Broker **bietet an**, statt zu verhängen,
   und ändert keine Instanz ohne Request.

   **Was dabei entfällt, ist eine Beobachtung.** Ein periodischer Durchlauf
   meldete auch Datensätze ohne Definition und Ressourcen, die verschwunden
   sind. Diese Zahlen gibt es nicht mehr; ein einmaliger Prüflauf auf Abruf
   wäre der Weg, sie zurückzuholen, ohne den Zeitgeber zurückzuholen.

   **Vier der fünf Definitionen nennen einen Stand**, `seaweedfs-s3` nicht: dort
   gehört die Version zum gemeinsamen Speicher der Plattform, nicht zur Instanz.
   Kein automatischer Test fährt ein Upgrade gegen einen laufenden Operator;
   wer einen Stand hebt, belegt den Übergang vor dem Ausrollen selbst. Zurück
   geht es nicht überall: der OpenSearch-Operator lehnt ein Downgrade ab, und
   die pgvector-Erweiterung kennt keins.

   **Der Planwechsel ist möglich und wird nicht zugesagt.** Die Zusage steht je
   Plan und gilt dem Plan, den eine Instanz *verlässt* — darin liegt die
   Richtung, die es braucht: aus dem dev-Plan heraus ist der Wechsel
   sicher, aus dem prod-Plan heraus schrumpfte der Speicher, den CloudNativePG
   nicht schrumpfen lässt, und die Instanz verlöre ihren Löschschutz. Keine
   ausgelieferte Definition setzt `planUpdateable`, weil kein Übergang gegen
   einen laufenden Operator belegt ist; bis dahin bleibt der Wechsel `422`.
3. **Objektspeicher: ein gemeinsames SeaweedFS, kein eigenes je Instanz.**
   `seaweedfs-s3` legt je Instanz Identität, Bucket mit Kontingent und Zugang in
   einem SeaweedFS an, das die Plattform unter dem Namen `osb-seaweedfs` im
   Instanz-Namespace bereitstellt. Die Grenzen:
   - Ein Zugang je Instanz, nicht je Binding. Ein Unbind entzieht ihn nicht —
     wie bei RabbitMQ und OpenSearch.
   - **Eigene Zusatzschlüssel:** Über die IAM-Schnittstelle auf Port 8333
     kann eine App mit ihrem Schlüssel weitere Schlüssel für die eigene
     Identität anlegen, auflisten und löschen. Für eine fremde Identität
     wurde das abgewiesen (403), ebenso jede Rechteänderung an der eigenen
     (`PutUserPolicy`, `CreatePolicy`, `AttachUserPolicy`, `UpdateUser`,
     `CreateUser`, `ListUsers`); lesen darf sie nur sich selbst (`GetUser`).
     Ein Zusatzschlüssel hat also dieselben Rechte wie der Instanzschlüssel.
     Er überlebt den Unbind und wurde im Plan `dev` mit dem Löschen der
     Instanz ungültig; im Plan `standard-retain` bleibt die Identität stehen
     und mit ihr vermutlich der Schlüssel (nicht gemessen). Die Plattform
     sieht solche Schlüssel nicht (kein Objekt, kein Secret); eine spätere
     Rotation oder Zugänge je Binding müssten das schließen, etwa über
     `-s3.iam.readOnly` — nicht geprüft.
   - **Trennung gemessen:** Mit dem Schlüssel einer Instanz wurden Auflisten,
     Lesen und Schreiben im Bucket einer anderen abgewiesen (403), ebenso
     anonymer Zugriff.
   - Die Instanzen teilen Platte und Rechenzeit; getrennt sind sie über
     Identität, Bucket-Rechte und Kontingent.
   - Werden Instanzen je Space in eigene Namespaces gelegt
     ([ADR 0010](adr/0010-instance-namespace.md)), braucht jeder davon ein
     eigenes `osb-seaweedfs`; ein Verweis über Namespace-Grenzen ist nicht
     geprüft.
   - Ein SeaweedFS je Instanz wäre die stärkere Trennung, aber je Instanz
     mehrere Pods und eine Platte; sie steht auf der Roadmap, angeboten ist
     sie nicht.
   - **Was die Plattform liefern muss:** S3 im Filer (`spec.filer.s3`), mit
     IAM, sodass Identitäten aus `S3Identity` gelten. Der Endpunkt im Binding
     ist `http://<filer-service>.<namespace>.svc:8333` — clusterintern und
     ohne TLS. Ein eigenständiges S3-Gateway passt nicht dazu.
   - **Die Readiness hängt nur am Zugang.** Der Bucket wird nicht abgewartet;
     scheitert er, meldet die Instanz vermutlich trotzdem Erfolg, und erst der
     Bind scheitert an `status.bucketName` (nicht gemessen).
   - **Plan `standard-retain`:** nach `cf delete-service` bleiben Zugang und
     Secret stehen, der Schlüssel gilt also weiter — wie bei CNPG und RabbitMQ.
   - **Das Kontingent griff nachträglich, nicht je Schreibzugriff** (je ein
     Bucket unter SeaweedFS 4.56 und 4.59, je einmal gemessen). Unter 4.56
     nahm ein Bucket mit 20Mi noch 36 MB an; beim nächsten Lauf kurz darauf
     wies er jeden Schreibzugriff mit `403 AccessDenied` ab, Lesen, Auflisten
     und Löschen gingen weiter. Nach `cf update-service -c
     '{"quota":"100Mi"}'` war er wieder beschreibbar. Die App sieht nur
     `AccessDenied`, keinen Hinweis auf das Kontingent. Die Belegung steht
     verzögert im Status des Bucket-Objekts (`status.usage`), das nur die
     Plattform sieht.
     Unter 4.59 nahm ein Bucket mit 20Mi 38 MB an und wies rund 47 Sekunden
     nach Schreibbeginn jeden Schreibzugriff ab, auch das Überschreiben.
     Wieder beschreibbar war er rund 50 Sekunden nach dem Erhöhen des
     Kontingents und ebenso nach dem Löschen von 33 der 38 Objekte. Ein unter
     die Belegung verkleinertes Kontingent sperrte nach rund einer Minute. Wer
     bis zur Sperre schneller schreibt, überschreitet das Kontingent
     vermutlich entsprechend weiter (nicht gemessen).
   - **Kapazität:** Nichts begrenzt die Summe der Kontingente im gemeinsamen
     SeaweedFS; die Plattform muss dessen Platte danach bemessen.
   - **Update und Finalizer:** Der Broker schreibt bei einem Update das ganze
     Objekt neu. Nach einem `cf update-service` trugen alle drei Objekte ihre
     Finalizer, und das Löschen räumte den Bucket im SeaweedFS ab — gemessen
     einmal, nicht unter Last.
   - **Netz:** Die App erreicht den Filer auf Port 8333; die Plattform muss
     ihn in den Application Security Groups freigeben.
   - **Nicht gemessen:** ein Bucket, der scheitert, während der Zugang `Ready`
     wird.
