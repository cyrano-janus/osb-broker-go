package definition

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

// Die Waechter fuer opensearch-cluster halten fest, was der Probelauf am
// Operator 3.0.0 ergeben hat. Jeder Fall war in einer frueheren Fassung der
// Definition falsch und waere erst beim Kunden aufgefallen.

func openSearchPlan(t *testing.T, sd *ServiceDefinition, name string) Plan {
	t.Helper()
	for _, p := range sd.Spec.Offering.Plans {
		if p.Name == name {
			return p
		}
	}
	require.FailNow(t, "Plan fehlt", "opensearch-cluster hat keinen Plan %q", name)
	return Plan{}
}

type openSearchCR struct {
	Metadata struct {
		Name string `yaml:"name"`
	} `yaml:"metadata"`
	Spec struct {
		General struct {
			ServiceName string `yaml:"serviceName"`
			PVCPolicy   struct {
				WhenDeleted string `yaml:"whenDeleted"`
			} `yaml:"persistentVolumeClaimRetentionPolicy"`
		} `yaml:"general"`
		Security  map[string]interface{} `yaml:"security"`
		NodePools []struct {
			Replicas    int                    `yaml:"replicas"`
			DiskSize    string                 `yaml:"diskSize"`
			Persistence map[string]interface{} `yaml:"persistence"`
		} `yaml:"nodePools"`
	} `yaml:"spec"`
}

func renderOpenSearch(t *testing.T, plan string, user map[string]interface{}) openSearchCR {
	t.Helper()
	sd := loadShippedDefinition(t, "opensearch-cluster")
	out, err := RenderProvision(sd, "inst-os-1", openSearchPlan(t, sd, plan).Params, user)
	require.NoError(t, err)
	var cr openSearchCR
	require.NoError(t, yaml.Unmarshal([]byte(out), &cr), out)
	return cr
}

// Ein Knotenpool, sonst verdoppelt sich die Knotenzahl des Plans. Und echter
// Speicher: mit emptyDir waere storageSize wirkungslos und jeder Pod-Neustart
// loeschte die Daten.
func TestOpenSearch_KnotenzahlUndSpeicherFolgenDemPlan(t *testing.T) {
	for plan, want := range map[string]struct {
		replicas int
		disk     string
	}{"dev": {1, "5Gi"}, "prod": {3, "20Gi"}} {
		cr := renderOpenSearch(t, plan, nil)
		require.Len(t, cr.Spec.NodePools, 1, "%s: genau ein Knotenpool", plan)
		np := cr.Spec.NodePools[0]
		assert.Equal(t, want.replicas, np.Replicas, plan)
		assert.Equal(t, want.disk, np.DiskSize, plan)
		assert.Contains(t, np.Persistence, "pvc", "%s: Daten gehoeren auf ein PVC", plan)
		assert.NotContains(t, np.Persistence, "emptyDir", plan)
	}

	cr := renderOpenSearch(t, "dev", map[string]interface{}{"storageSize": "15Gi"})
	assert.Equal(t, "15Gi", cr.Spec.NodePools[0].DiskSize, "storageSize muss ankommen")
}

// storageSize hat eine Untergrenze (Review Codex 2026-12-11): ohne sie ging
// -1Gi oder 0 durch die Parameterpruefung bis zum Operator. Und der Wert landet
// als Zeichenkette im CR, auch wenn er wie eine Zahl aussieht.
func TestOpenSearch_SpeicherHatUntergrenzeUndBleibtZeichenkette(t *testing.T) {
	sd := loadShippedDefinition(t, "opensearch-cluster")
	for _, name := range []string{"dev", "prod"} {
		plan := openSearchPlan(t, sd, name)
		for _, bad := range []interface{}{"-1Gi", "0", "1024", 0} {
			assert.Error(t, ValidatePlanParams(&plan, map[string]interface{}{"storageSize": bad}),
				"%s: storageSize %v muss abgelehnt werden", name, bad)
		}
		assert.NoError(t, ValidatePlanParams(&plan, map[string]interface{}{"storageSize": "1Gi"}),
			"%s: die Untergrenze selbst ist erlaubt", name)
	}

	out, err := RenderProvision(sd, "inst-os-1", openSearchPlan(t, sd, "dev").Params,
		map[string]interface{}{"storageSize": "1024"})
	require.NoError(t, err)
	var raw map[string]interface{}
	require.NoError(t, yaml.Unmarshal([]byte(out), &raw), out)
	pools := raw["spec"].(map[string]interface{})["nodePools"].([]interface{})
	assert.IsType(t, "", pools[0].(map[string]interface{})["diskSize"],
		"diskSize muss als Zeichenkette gerendert werden")
}

// Ohne whenDeleted=Delete bleibt das PVC nach dem Deprovision stehen - im
// Probelauf belegt. Beim Plan prod loescht der Broker das CR nicht
// (retainOnDeprovision), dort greift die Policy nicht.
func TestOpenSearch_DeprovisionNimmtDasPVCMit(t *testing.T) {
	cr := renderOpenSearch(t, "dev", nil)
	assert.Equal(t, "Delete", cr.Spec.General.PVCPolicy.WhenDeleted)

	sd := loadShippedDefinition(t, "opensearch-cluster")
	assert.False(t, openSearchPlan(t, sd, "dev").RetainOnDeprovision)
	assert.True(t, openSearchPlan(t, sd, "prod").RetainOnDeprovision)
}

// Der Service heisst wie spec.general.serviceName; der Bind liest genau dieses
// Feld. Ein gesetztes security.config.adminCredentialsSecret liesse den
// Operator das Admin-Secret NICHT erzeugen, und der Bind faende nichts.
func TestOpenSearch_ServicenameUndAdminSecretBleibenDemOperatorUeberlassen(t *testing.T) {
	cr := renderOpenSearch(t, "dev", nil)
	assert.Equal(t, cr.Metadata.Name, cr.Spec.General.ServiceName)
	assert.NotContains(t, cr.Spec.Security, "config",
		"security.config bleibt leer - sonst erzeugt der Operator kein <name>-admin-password")
}

// status.health taugt nicht: ein Einzelknoten steht auf yellow, sobald ein
// Index ein Replikat fuehrt. status.phase steht auf RUNNING, bevor ein Pod
// laeuft. Beide Zustaende sind im Probelauf so aufgetreten.
func TestOpenSearch_ReadinessHaengtAnInitializedUndAdminSecret(t *testing.T) {
	sd := loadShippedDefinition(t, "opensearch-cluster")

	for _, tc := range []struct {
		name   string
		status map[string]interface{}
		ready  bool
	}{
		{"frisch angelegt, Pods noch Pending", map[string]interface{}{
			"phase": "RUNNING", "health": "unknown", "adminsecretcreated": true}, false},
		{"Einzelknoten fertig, aber yellow", map[string]interface{}{
			"phase": "RUNNING", "health": "yellow", "initialized": true, "adminsecretcreated": true, "availableNodes": int64(1)}, true},
		{"fertig und green", map[string]interface{}{
			"phase": "RUNNING", "health": "green", "initialized": true, "adminsecretcreated": true}, true},
		// Der Bind liest das Admin-Secret. Steht initialized vor dem Secret,
		// darf der Broker noch nicht "bereit" melden.
		{"initialized, Admin-Secret noch nicht angelegt", map[string]interface{}{
			"phase": "RUNNING", "health": "green", "initialized": true}, false},
		{"initialized, Admin-Secret ausdruecklich false", map[string]interface{}{
			"phase": "RUNNING", "health": "green", "initialized": true, "adminsecretcreated": false}, false},
		{"Admin-Secret da, initialized false", map[string]interface{}{
			"phase": "RUNNING", "health": "unknown", "initialized": false, "adminsecretcreated": true}, false},
	} {
		cr := &unstructured.Unstructured{Object: map[string]interface{}{}}
		require.NoError(t, unstructured.SetNestedMap(cr.Object, tc.status, "status"))
		ready, reason, err := EvaluateReadiness(sd, cr)
		require.NoError(t, err)
		assert.Equal(t, tc.ready, ready, "%s: %s", tc.name, reason)
	}
}

// Das Mapping kennt kein .safeName - nur .credentials und .fromStatus. Der
// Host kommt deshalb aus dem CR selbst, mit Namespace, damit er auch ausserhalb
// des Instanz-Namespace aufloest.
func TestOpenSearch_BindLiefertErreichbarenHost(t *testing.T) {
	oc, _ := newTestOperatorClient(t)
	sd := loadShippedDefinition(t, "opensearch-cluster")
	e := NewEngine(oc, sd)

	const instanz, ns = "inst-os-bind", "space-ns"
	name := SanitizeInstanceName(instanz)

	cr := &unstructured.Unstructured{}
	cr.SetGroupVersionKind(schema.GroupVersionKind{Group: "opensearch.org", Version: "v1", Kind: "OpenSearchCluster"})
	cr.SetNamespace(ns)
	cr.SetName(name)
	require.NoError(t, unstructured.SetNestedField(cr.Object, name, "spec", "general", "serviceName"))
	require.NoError(t, oc.Client.Create(context.Background(), cr))

	require.NoError(t, oc.Client.Create(context.Background(), &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: name + "-admin-password", Namespace: ns},
		Data:       map[string][]byte{"username": []byte("admin"), "password": []byte("geheim")},
	}))

	creds, _, err := e.BindCredentials(context.Background(), sd, ns, instanz)
	require.NoError(t, err)

	host := name + "." + ns + ".svc"
	assert.Equal(t, map[string]interface{}{
		"username": "admin",
		"password": "geheim",
		"host":     host,
		"port":     "9200",
		"uri":      "https://admin:geheim@" + host + ":9200",
		"type":     "opensearch",
		"provider": "opensearch-k8s-operator",
	}, creds)
}
