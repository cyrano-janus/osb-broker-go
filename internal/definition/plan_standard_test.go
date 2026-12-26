package definition

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

// Jeder Clusterdienst bietet genau dev (1 Knoten) und prod (3 Knoten). Die
// Plan-IDs sind festgenagelt: ein Name darf sich aendern, eine ID nie.
// seaweedfs-s3 steht extra: dort ist ein Plan ein Bucket in einem gemeinsamen
// SeaweedFS mit einem Knoten. Es darf kein prod geben, solange das so ist.
func TestPlaene_DevEinKnotenProdDreiKnoten(t *testing.T) {
	want := map[string]map[string]string{
		"cnpg-postgresql":    {"dev": "plan-small-0000-0000-000000000001", "prod": "plan-large-0000-0000-000000000002"},
		"cnpg-pgvector":      {"dev": "plan-pgvector-small-0000-000000000001", "prod": "plan-pgvector-large-0000-000000000002"},
		"rabbitmq-cluster":   {"dev": "plan-rabbit-dev-0000-0000-000000000001", "prod": "plan-rabbit-prod-0000-0000-000000000002"},
		"opensearch-cluster": {"dev": "a2954e26-d975-42e6-bcb9-b9f4295a541c", "prod": "30200032-100e-469a-a45f-6c2986a475bf"},
	}

	defs, err := LoadFromDir("../../definitions")
	require.NoError(t, err)
	for _, sd := range defs {
		name := sd.Spec.Offering.Name
		if name == "seaweedfs-s3" {
			ids := map[string]string{}
			for _, p := range sd.Spec.Offering.Plans {
				ids[p.Name] = p.ID
			}
			assert.Equal(t, map[string]string{
				"dev":             "fea11837-01ef-428c-8b39-9397a7ef9f27",
				"standard-retain": "0d350154-2f3d-4d2e-a0e0-15d8bdd996cf",
			}, ids)
			continue
		}
		require.Contains(t, want, name, "neuer Dienst: Plaene dev/prod hier eintragen")
		got := map[string]string{}
		for _, p := range sd.Spec.Offering.Plans {
			got[p.Name] = p.ID
			nodes, spread := renderedNodes(t, name, p)
			if p.Name == "prod" {
				assert.Equal(t, 3, nodes, "%s/prod", name)
				assert.True(t, spread, "%s/prod muss die Knoten verteilen", name)
			} else {
				assert.Equal(t, 1, nodes, "%s/%s", name, p.Name)
				assert.False(t, spread, "%s/%s: ein Knoten braucht keine Verteilung", name, p.Name)
			}
		}
		assert.Equal(t, want[name], got, name)
	}
}

// renderedNodes liest Knotenzahl und Verteilungsregel aus dem gerenderten CR.
func renderedNodes(t *testing.T, service string, p Plan) (int, bool) {
	t.Helper()
	out, err := RenderProvision(loadShippedDefinition(t, service), "inst-1", p.Params, nil)
	require.NoError(t, err)
	var cr struct {
		Metadata struct{ Name string }
		Spec     map[string]interface{}
	}
	// Bei mehreren Dokumenten liest Unmarshal das erste - den Cluster.
	require.NoError(t, yaml.Unmarshal([]byte(out), &cr), out)

	spec := cr.Spec
	key := "replicas"
	var want map[string]interface{}
	switch service {
	case "cnpg-postgresql", "cnpg-pgvector":
		key = "instances"
		want = map[string]interface{}{"cnpg.io/cluster": cr.Metadata.Name, "cnpg.io/podRole": "instance"}
	case "opensearch-cluster":
		spec = spec["nodePools"].([]interface{})[0].(map[string]interface{})
		want = map[string]interface{}{
			"opensearch.org/opensearch-cluster":  cr.Metadata.Name,
			"opensearch.org/opensearch-nodepool": spec["component"],
		}
	case "rabbitmq-cluster":
		// Die Zonen verteilt der Operator selbst; hier zaehlt die Knotenregel.
		affinity, ok := spec["affinity"]
		if ok {
			assert.Equal(t, map[string]interface{}{"podAntiAffinity": map[string]interface{}{
				"preferredDuringSchedulingIgnoredDuringExecution": []interface{}{map[string]interface{}{
					"weight": 100,
					"podAffinityTerm": map[string]interface{}{
						"topologyKey": "kubernetes.io/hostname",
						"labelSelector": map[string]interface{}{
							"matchLabels": map[string]interface{}{"app.kubernetes.io/name": cr.Metadata.Name},
						},
					},
				}},
			}}, affinity)
		}
		return spec["replicas"].(int), ok
	}

	constraints, ok := spec["topologySpreadConstraints"].([]interface{})
	if !ok {
		return spec[key].(int), false
	}
	require.Len(t, constraints, 1)
	c := constraints[0].(map[string]interface{})
	assert.Equal(t, "topology.kubernetes.io/zone", c["topologyKey"])
	assert.Equal(t, "ScheduleAnyway", c["whenUnsatisfiable"], "ohne Zonen-Label darf nichts haengen bleiben")
	assert.Equal(t, 1, c["maxSkew"])
	assert.Equal(t, want, c["labelSelector"].(map[string]interface{})["matchLabels"],
		"der Selektor muss genau die eigenen Pods treffen")
	return spec[key].(int), true
}
