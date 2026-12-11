package definition

import (
	"context"
	"fmt"
	"time"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

// Engine drives the generic lifecycle: it owns the ServiceDefinitions and
// applies them through an OperatorClient. It is storage-agnostic — the
// broker keeps its own bookkeeping via its StateStore.
type Engine struct {
	op          *OperatorClient
	definitions []*ServiceDefinition
	byServiceID map[string]*ServiceDefinition
	// InstanceRegistry lets the engine record provisioned/deprovisioned
	// instances in the broker's persistent state (decoupled via interface).
	reg InstanceRegistry
}

// InstanceRegistry is the subset of the broker's StateStore the engine needs
// to keep its bookkeeping consistent with CR lifecycle.
type InstanceRegistry interface {
	PutInstance(ctx context.Context, inst *InstanceRecord) error
	DeleteInstance(ctx context.Context, instanceID string) error
	// GetInstance returns the record for the instance (registry lookup).
	GetInstance(ctx context.Context, instanceID string) (*InstanceRecord, error)
}

// InstanceRecord is a minimal instance record persisted by the registry.
type InstanceRecord struct {
	ID        string `json:"id"`
	ServiceID string `json:"serviceId"`
	PlanID    string `json:"planId"`
	// Namespace der Operator-Ressourcen dieser Instanz (FINDINGS #7/#16).
	Namespace string `json:"namespace,omitempty"`
	// AppliedObjects lists the K8s object names created for this instance
	// (multi-doc, 4.6). Single-doc templates produce exactly one entry.
	// Deprovision uses it to remove every object; empty = legacy behaviour
	// (delete the single sanitized safeName CR).
	AppliedObjects []string `json:"appliedObjects,omitempty"`
	// AppliedRefs carries the same objects including their own GVK. A
	// multi-doc template may mix kinds, so deprovision cannot fall back to
	// the definition's provision apiVersion/kind for every name.
	AppliedRefs []ObjectRef `json:"appliedRefs,omitempty"`
	// Parameters sind die Benutzerparameter, unter denen die Instanz zuletzt
	// gerendert wurde. Sie muessen gespeichert werden, weil ein PATCH nur die
	// geaenderten Schluessel traegt und GET /v2/service_instances den
	// vollstaendigen Satz zurueckgeben soll.
	Parameters map[string]interface{} `json:"parameters,omitempty"`
	// MaintenanceInfoVersion ist der Stand, unter dem die Instanz zuletzt
	// gerendert wurde - nicht der, den ihr Plan heute nennt.
	//
	// Genau die Differenz ist die Aussage: weichen beide ab, liegt ein neuer
	// Stand vor, und Cloud Foundry meldet ihn dem Besitzer als
	// `upgrade available`. Gespeichert wird, was angewendet wurde, nicht was
	// die Plattform im Request behauptet hat.
	MaintenanceInfoVersion string `json:"maintenanceInfoVersion,omitempty"`
}

// SetInstanceRegistry attaches an instance registry (broker state store
// adapter). Optional — without it the engine does no bookkeeping.
func (e *Engine) SetInstanceRegistry(reg InstanceRegistry) {
	e.reg = reg
}

// regGet looks up the instance record; error when no registry is wired or
// the record does not exist.
func (e *Engine) regGet(ctx context.Context, instanceID string) (*InstanceRecord, error) {
	if e.reg == nil {
		return nil, ErrNotFound
	}
	return e.reg.GetInstance(ctx, instanceID)
}

// NewEngine wires definitions with the operator client (nil client is only
// valid for catalog-only usage).
func NewEngine(op *OperatorClient, defs ...*ServiceDefinition) *Engine {
	e := &Engine{op: op, byServiceID: map[string]*ServiceDefinition{}}
	for _, d := range defs {
		e.definitions = append(e.definitions, d)
		e.byServiceID[d.Spec.Offering.ID] = d
	}
	return e
}

// CatalogEntry is a minimal view for building the OSB catalog.
//
// Der Katalog ist das Einzige, was ein Marktplatz vom Broker sieht, bevor er
// ihn benutzt. Was hier fehlt, bleibt ungenutzt: eine Faehigkeit, die der
// Broker hat und nicht anmeldet, lehnt die Plattform ab, bevor der Broker
// gefragt wird.
type CatalogEntry struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Bindable    bool     `json:"bindable"`
	Tags        []string `json:"tags,omitempty"`
	// Metadata ist der Anzeigeblock des Marktplatzes, unveraendert aus der
	// Definition uebernommen.
	Metadata map[string]interface{} `json:"metadata,omitempty"`
	// PlanUpdateable ist die Zusage des Angebots - und sie sagt nur zu, was
	// JEDER Plan haelt.
	//
	// OSB laesst den Plan das Angebot ueberschreiben, aber eine Plattform, die
	// diesen Vorrang nicht umsetzt, liest hier. Stuende hier `true`, waehrend
	// ein Plan die Zusage zurueckzieht, erlaubte sie genau den Wechsel, den
	// der Plan verbietet. Die Ableitung ist deshalb das UND ueber die Plaene.
	PlanUpdateable bool `json:"plan_updateable"`
	// InstancesRetrievable und BindingsRetrievable sind Aussagen ueber den
	// Broker, nicht ueber den Operator - die GET-Endpunkte sind fuer jede
	// Definition registriert. Sie sind deshalb fest und stehen nicht in der
	// Definition; TestKatalogzusage_* in internal/handlers haelt sie gegen
	// die Routen.
	InstancesRetrievable bool          `json:"instances_retrievable"`
	BindingsRetrievable  bool          `json:"bindings_retrievable"`
	Plans                []CatalogPlan `json:"plans"`
}

// CatalogPlan is the plan entry inside a CatalogEntry.
type CatalogPlan struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	// Free wird immer ausgegeben, auch als false. Fehlt das Feld, gilt laut
	// OSB 2.17 `true` - ein weggelassenes false bewirbt einen
	// kostenpflichtigen Plan als kostenlos.
	Free bool `json:"free"`
	// Metadata ist der Anzeigeblock des Plans - bullets, costs, displayName.
	Metadata map[string]interface{} `json:"metadata,omitempty"`
	// MaximumPollingDuration sagt der Plattform, wie lange sie last_operation
	// abfragen soll. Die Zahl ist die Bereitschaftsfrist des Brokers: fragt
	// die Plattform laenger, wartet sie auf eine Antwort, die nicht mehr
	// kommt; hoert sie frueher auf, meldet sie einen Fehlschlag, den der
	// Broker nicht sieht.
	MaximumPollingDuration int `json:"maximum_polling_duration,omitempty"`
	// Schemas beschreibt die Parameter, die dieser Plan annimmt - abgeleitet
	// aus allowedParameters und parameterLimits, also aus dem, was der Broker
	// ohnehin durchsetzt.
	Schemas *PlanSchemas `json:"schemas,omitempty"`
	// PlanUpdateable sagt, ob eine Instanz diesen Plan verlassen darf. Der
	// aufgeloeste Wert steht immer da, auch wenn er dem Angebot entspricht:
	// die Zusage ist plan-genau, und eine Plattform soll sie nicht aus zwei
	// Stellen zusammenrechnen muessen.
	PlanUpdateable bool `json:"plan_updateable"`
	// MaintenanceInfo fehlt ganz, wenn der Plan keinen Stand nennt. Ein leerer
	// Block waere eine Aussage - er hiesse "es gibt einen Stand", und eine
	// Plattform verglichene ihn gegen den der Instanz.
	MaintenanceInfo *MaintenanceInfo `json:"maintenance_info,omitempty"`
}

// Catalog converts all definitions into catalog entries.
func (e *Engine) Catalog() []CatalogEntry {
	out := make([]CatalogEntry, 0, len(e.definitions))
	for _, d := range e.definitions {
		entry := CatalogEntry{
			ID:                   d.Spec.Offering.ID,
			Name:                 d.Spec.Offering.Name,
			Description:          d.Spec.Offering.Description,
			Bindable:             d.Spec.Offering.Bindable == nil || *d.Spec.Offering.Bindable,
			Tags:                 d.Spec.Offering.Tags,
			Metadata:             d.Spec.Offering.Metadata,
			InstancesRetrievable: true,
			BindingsRetrievable:  true,
		}
		// Die Zusage des Angebots ist das UND ueber die Plaene: sie gilt nur,
		// wenn jeder Plan sie haelt. Ohne Angabe gilt sie als nicht gegeben -
		// was der Operator nicht nachweislich kann, darf der Katalog nicht
		// versprechen.
		entry.PlanUpdateable = len(d.Spec.Offering.Plans) > 0
		for _, p := range d.Spec.Offering.Plans {
			if !PlanChangeAllowed(d, p.ID) {
				entry.PlanUpdateable = false
				break
			}
		}
		polling := int(ReadinessTimeout(d).Seconds())
		for _, p := range d.Spec.Offering.Plans {
			schema := p.ParameterSchema()
			entry.Plans = append(entry.Plans, CatalogPlan{
				ID:          p.ID,
				Name:        p.Name,
				Description: p.Description,
				// Ohne Angabe ist ein Plan laut OSB kostenlos.
				Free:                   p.Free == nil || *p.Free,
				Metadata:               p.Metadata,
				MaximumPollingDuration: polling,
				// Dasselbe Schema fuer create und update: die Allowlist und
				// die Grenzen gelten fuer beide Wege gleichermassen.
				Schemas: &PlanSchemas{ServiceInstance: InstanceSchemas{
					Create: SchemaHolder{Parameters: schema},
					Update: SchemaHolder{Parameters: schema},
				}},
				PlanUpdateable:  PlanChangeAllowed(d, p.ID),
				MaintenanceInfo: p.MaintenanceInfo,
			})
		}
		out = append(out, entry)
	}
	return out
}

// DefinitionByServiceID resolves a definition via its offering id.
func (e *Engine) DefinitionByServiceID(serviceID string) (*ServiceDefinition, error) {
	d, ok := e.byServiceID[serviceID]
	if !ok {
		return nil, fmt.Errorf("%w: service %q", ErrServiceUnknown, serviceID)
	}
	return d, nil
}

// DefinitionByPlanID findet die Definition, zu der eine Plan-ID gehoert.
// Plan-IDs sind ueber alle geladenen Definitionen eindeutig (LoadFromDir
// prueft das); gehoert eine ID trotzdem zu mehreren, ist das ein Fehler und
// keine Wahl.
func (e *Engine) DefinitionByPlanID(planID string) (*ServiceDefinition, error) {
	var found *ServiceDefinition
	for _, d := range e.definitions {
		if _, err := d.PlanByID(planID); err != nil {
			continue
		}
		if found != nil {
			return nil, fmt.Errorf("%w: plan %q belongs to more than one service", ErrPlanUnknown, planID)
		}
		found = d
	}
	if found == nil {
		return nil, fmt.Errorf("%w: plan %q", ErrPlanUnknown, planID)
	}
	return found, nil
}

// ProvisionInstance resolves the definition via serviceID and applies the CR.
func (e *Engine) ProvisionInstance(ctx context.Context, serviceID, instanceID, namespace, planID string, parameters map[string]interface{}) error {
	sd, err := e.DefinitionByServiceID(serviceID)
	if err != nil {
		return err
	}
	return e.provisionDefinition(ctx, sd, instanceID, namespace, planID, parameters)
}

func (e *Engine) provisionDefinition(ctx context.Context, sd *ServiceDefinition, instanceID, namespace, planID string, parameters map[string]interface{}) error {
	plan, err := sd.PlanByID(planID)
	if err != nil {
		return err
	}
	// Die Engine prueft die Whitelist selbst. Sie ist exportiert und darf
	// sich nicht darauf verlassen, dass ein Aufrufer das vorher getan hat.
	if err := ValidatePlanParams(plan, parameters); err != nil {
		return err
	}
	rendered, err := RenderProvision(sd, instanceID, plan.Params, parameters)
	if err != nil {
		return err
	}
	// Multi-doc aware apply: every document in the template is applied in
	// order. Single-doc templates produce exactly one object — identical
	// behaviour to the previous ApplyCR path.
	applied, err := e.op.ApplyManifestRefs(ctx,
		sd.Spec.Provision.APIVersion, sd.Spec.Provision.Kind, namespace, rendered)
	if err != nil {
		// Abbruch mitten im Anwenden: was schon steht, gehoert weg. Sonst
		// laeuft der Operator fuer eine Instanz, die es fuer den Broker nie
		// gab - kein Datensatz verweist darauf, also findet auch kein
		// Deprovision sie je wieder (FINDINGS #6).
		return e.rollbackPartialProvision(ctx, namespace, applied, err)
	}
	// Record the instance so deprovision/bind existence checks work. The
	// applied-object list enables multi-doc deprovision.
	if e.reg != nil {
		if err := e.reg.PutInstance(ctx, &InstanceRecord{
			ID:        instanceID,
			ServiceID: sd.Spec.Offering.ID,
			PlanID:    planID,
			// Ohne diesen Eintrag muesste jeder spaetere Aufruf den Namespace
			// aus den angelegten Objekten erschliessen - was nur solange
			// traegt, wie ueberhaupt welche angelegt wurden (FINDINGS #7/#16).
			Namespace:              namespace,
			AppliedObjects:         refNames(applied),
			AppliedRefs:            applied,
			Parameters:             parameters,
			MaintenanceInfoVersion: MaintenanceVersion(sd, planID),
		}); err != nil {
			// Objekte ohne Datensatz sind derselbe Fall: das Deprovision
			// antwortet 410 und findet nie etwas zum Loeschen.
			return e.rollbackPartialProvision(ctx, namespace, applied,
				fmt.Errorf("record instance: %w", err))
		}
	}
	return nil
}

// rollbackPartialProvision entfernt, was ein abgebrochenes Provision angelegt
// hat, und gibt den Grund des Abbruchs zurueck.
//
// Der Grund gewinnt: schlaegt auch das Aufraeumen fehl, wird das angehaengt
// statt ihn zu ersetzen. Wer die Meldung liest, soll zuerst erfahren, warum
// das Provision scheiterte, und danach, was liegen blieb - die zweite Angabe
// ist eine Aufforderung zum Nachsehen, nicht die Diagnose.
func (e *Engine) rollbackPartialProvision(ctx context.Context, namespace string, applied []ObjectRef, cause error) error {
	if len(applied) == 0 {
		return cause
	}
	if _, err := e.op.DeleteManifestRefs(ctx, namespace, applied); err != nil {
		return fmt.Errorf("%w (Aufraeumen unvollstaendig, es koennen Objekte zurueckbleiben: %v)", cause, err)
	}
	return cause
}

// DeprovisionInstance removes all objects created for the instance and
// clears the instance record. For single-doc templates this degrades to
// deleting the one sanitized safeName CR (legacy behaviour).
func (e *Engine) DeprovisionInstance(ctx context.Context, sd *ServiceDefinition, namespace, instanceID string) error {
	var rec *InstanceRecord
	if r, err := e.regGet(ctx, instanceID); err == nil {
		rec = r
	}
	return e.deprovision(ctx, sd, namespace, instanceID, rec)
}

// DeprovisionKnownInstance loescht wie DeprovisionInstance, aber mit dem
// Datensatz, den der Aufrufer schon gelesen hat.
//
// Der Handler liest den Datensatz ohnehin, um 410 Gone zu beantworten. Liest
// die Engine ihn ein zweites Mal, kann dieser zweite Zugriff scheitern - ein
// paralleles DELETE hat ihn eben entfernt, oder der Speicher antwortet
// voruebergehend nicht. Ohne Datensatz kennt die Engine den Plan nicht und
// faellt aufs Loeschen zurueck; ein Plan mit retainOnDeprovision verloere so
// seine Daten (Review Codex 2026-12-11). Mit dem schon gelesenen Datensatz
// gibt es diesen zweiten Zugriff nicht.
func (e *Engine) DeprovisionKnownInstance(ctx context.Context, sd *ServiceDefinition, namespace string, rec *InstanceRecord) error {
	if rec == nil || rec.ID == "" {
		return fmt.Errorf("deprovision: instance record required")
	}
	return e.deprovision(ctx, sd, namespace, rec.ID, rec)
}

func (e *Engine) deprovision(ctx context.Context, sd *ServiceDefinition, namespace, instanceID string, rec *InstanceRecord) error {
	safeName := SanitizeInstanceName(instanceID)

	// Loeschschutz: der Plan behaelt seine Ressourcen. Der Broker gibt die
	// Instanz trotzdem auf - OSB kennt kein "teilweise geloescht", und die
	// Plattform muss das Deprovision abschliessen koennen.
	if e.planRetains(sd, rec) {
		markErr := e.markRetained(ctx, namespace, instanceID, retainableRefs(sd, rec, safeName, namespace))
		if err := e.forgetInstance(ctx, instanceID); err != nil {
			return err
		}
		return markErr
	}

	switch {
	case rec != nil && len(rec.AppliedRefs) > 0:
		// Multi-doc: delete every object by its own GVK.
		if _, err := e.op.DeleteManifestRefs(ctx, namespace, rec.AppliedRefs); err != nil {
			return err
		}
	case rec != nil && len(rec.AppliedObjects) > 0:
		// Record written before refs were tracked: all objects are assumed to
		// carry the definition's provision GVK.
		if _, err := e.op.DeleteManifestsByNames(ctx,
			sd.Spec.Provision.APIVersion, sd.Spec.Provision.Kind, namespace, rec.AppliedObjects); err != nil {
			return err
		}
	default:
		// Legacy single-doc: nothing recorded (old records or registry off).
		if err := e.op.DeleteCR(ctx, sd.Spec.Provision.APIVersion, sd.Spec.Provision.Kind, namespace, safeName); err != nil {
			return err
		}
	}

	return e.forgetInstance(ctx, instanceID)
}

// forgetInstance loescht den Datensatz. Ohne Registry gibt es nichts zu tun.
func (e *Engine) forgetInstance(ctx context.Context, instanceID string) error {
	if e.reg == nil {
		return nil
	}
	if err := e.reg.DeleteInstance(ctx, instanceID); err != nil {
		return fmt.Errorf("remove instance record: %w", err)
	}
	return nil
}

// retainableRefs liefert die Objekte, die beim Loeschschutz stehen bleiben -
// dieselbe Dreistufigkeit wie beim Loeschen, damit auch Datensaetze ohne
// Referenzliste erfasst werden.
func retainableRefs(sd *ServiceDefinition, rec *InstanceRecord, safeName, namespace string) []ObjectRef {
	if rec != nil && len(rec.AppliedRefs) > 0 {
		return rec.AppliedRefs
	}
	names := []string{safeName}
	if rec != nil && len(rec.AppliedObjects) > 0 {
		names = rec.AppliedObjects
	}
	out := make([]ObjectRef, 0, len(names))
	for _, n := range names {
		out = append(out, ObjectRef{
			APIVersion: sd.Spec.Provision.APIVersion,
			Kind:       sd.Spec.Provision.Kind,
			Namespace:  namespace,
			Name:       n,
		})
	}
	return out
}

// LastOperation maps CR readiness to OSB operation state:
// succeeded / in progress, mitsamt dem Grund, den die Plattform anzeigt.
func (e *Engine) LastOperation(ctx context.Context, sd *ServiceDefinition, namespace, instanceID string) (string, string, error) {
	cr, err := e.op.GetCR(ctx, sd.Spec.Provision.APIVersion, sd.Spec.Provision.Kind, namespace, SanitizeInstanceName(instanceID))
	if err != nil {
		return "", "", err
	}
	done, reason, err := EvaluateReadiness(sd, cr)
	if err != nil {
		return "", "", err
	}
	if done {
		return "succeeded", "der Dienst ist bereit", nil
	}
	// Ein Operator, der die Bedingung nie erfuellt, ist ein Fehlschlag und kein
	// laufender Vorgang. Ohne diesen Zweig pollte die Plattform bis in ihr
	// eigenes Zeitlimit und meldete dem Benutzer am Ende nichts Brauchbares.
	// Der urspruengliche Grund bleibt in der Meldung stehen - er sagt, woran
	// es haengt, das Zeitlimit sagt nur, dass es lange haengt.
	if exceeded, waited := readinessDeadlineExceeded(sd, cr, time.Now()); exceeded {
		return "failed", fmt.Sprintf(
			"das Zeitlimit von %s ist ueberschritten (%s gewartet): %s",
			ReadinessTimeout(sd), waited.Round(time.Second), reason), nil
	}
	return "in progress", reason, nil
}

// BindCredentials renders the secret name from the definition, reads it and
// returns the credentials map plus the resolved secret name.
func (e *Engine) BindCredentials(ctx context.Context, sd *ServiceDefinition, namespace, instanceID string) (map[string]interface{}, string, error) {
	secretName, err := e.resolveSecretName(ctx, sd, namespace, instanceID)
	if err != nil {
		return nil, "", err
	}
	data, err := e.op.ReadSecret(ctx, namespace, secretName)
	if err != nil {
		return nil, "", err
	}
	ausStatus, err := e.aufloesenStatusQuellen(ctx, sd, namespace, instanceID)
	if err != nil {
		return nil, "", err
	}
	creds, err := shapeCredentials(&sd.Spec.Bind, data, ausStatus)
	if err != nil {
		return nil, "", err
	}
	return creds, secretName, nil
}

var _ = schema.GroupVersionKind{} // placeholder to keep k8s import if unused later
var _ = unstructured.Unstructured{}
