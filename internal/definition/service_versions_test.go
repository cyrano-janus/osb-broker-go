package definition

import (
	"regexp"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Die Version eines Dienstes steht an mehreren Stellen: im Manifest und im
// Text, den der Besitzer vor einem Upgrade liest. Laufen sie auseinander,
// verspricht der Katalog etwas anderes, als er liefert. Bei pgvector muessen
// ausserdem Image und Erweiterung zusammenpassen: ein neues Image allein laesst
// bestehende Datenbanken auf dem alten Stand, eine neue Version ohne Image
// scheitert dauerhaft.
func TestDienstversion_ManifestUndKatalogStimmenUeberein(t *testing.T) {
	cases := map[string][]string{
		"cnpg-pgvector":      {`cloudnative-pg/pgvector:([0-9.]+)-`, `(?s)name: vector.*?version: "([0-9.]+)"`},
		"rabbitmq-cluster":   {`image: rabbitmq:([0-9.]+)-management`},
		"opensearch-cluster": {`version: "([0-9.]+)"`},
	}
	for name, patterns := range cases {
		t.Run(name, func(t *testing.T) {
			sd := loadShippedDefinition(t, name)
			for _, p := range sd.Spec.Offering.Plans {
				out, err := RenderProvision(sd, "inst-1", p.Params, nil)
				require.NoError(t, err)
				require.NotNil(t, p.MaintenanceInfo, "%s: ohne Stand sieht kein Besitzer das Upgrade", p.Name)
				for _, pattern := range patterns {
					m := regexp.MustCompile(pattern).FindStringSubmatch(out)
					require.NotNil(t, m, "%s: %s fehlt im Manifest", p.Name, pattern)
					assert.Regexp(t, " "+regexp.QuoteMeta(m[1])+"[., ]", p.MaintenanceInfo.Description, "%s: %s", p.Name, pattern)
				}
			}
		})
	}
}

// OpenSearch: der Besitzer waehlt 2 oder 3, sonst nichts. Cloud Foundry reicht
// die Major als Zahl oder als Zeichenkette durch, beides muss dieselbe Version
// ergeben - und zwar die, die der Stand des Plans nennt.
func TestOpenSearch_MajorWaehlbar(t *testing.T) {
	sd := loadShippedDefinition(t, "opensearch-cluster")
	version := regexp.MustCompile(`version: "([0-9.]+)"`)
	for i := range sd.Spec.Offering.Plans {
		p := &sd.Spec.Offering.Plans[i]
		t.Run(p.Name, func(t *testing.T) {
			for _, c := range []struct {
				wert  interface{}
				major string
			}{{nil, "2"}, {"2", "2"}, {float64(2), "2"}, {"3", "3"}, {float64(3), "3"}, {3, "3"}} {
				params := map[string]interface{}{}
				if c.wert != nil {
					params["majorVersion"] = c.wert
				}
				require.NoError(t, ValidatePlanParams(p, params), "wert %v (%T)", c.wert, c.wert)
				out, err := RenderProvision(sd, "inst-1", p.Params, params)
				require.NoError(t, err)
				m := version.FindStringSubmatch(out)
				require.NotNil(t, m, out)
				assert.Equal(t, c.major+".", m[1][:2], "wert %v (%T)", c.wert, c.wert)
				assert.Contains(t, p.MaintenanceInfo.Description, "OpenSearch "+m[1])
			}
			for _, falsch := range []interface{}{"1", "4", "3.10.1", float64(2.5), "drei", ""} {
				assert.ErrorIs(t, ValidatePlanParams(p, map[string]interface{}{"majorVersion": falsch}),
					ErrParameterNotAllowed, "wert %v (%T) muss abgelehnt werden", falsch, falsch)
			}
		})
	}
}

// Wer auf 3 steht und nur den Speicher aendert, bleibt auf 3. Fiele die Major
// auf die Vorgabe zurueck, waere jede Aenderung ein Rueckschritt.
func TestOpenSearch_TeilUpdateBehaeltDieMajor(t *testing.T) {
	sd := loadShippedDefinition(t, "opensearch-cluster")
	merged := overlay(map[string]interface{}{"majorVersion": "3"}, map[string]interface{}{"storageSize": "10Gi"})
	out, err := RenderProvision(sd, "inst-1", sd.Spec.Offering.Plans[0].Params, merged)
	require.NoError(t, err)
	assert.Regexp(t, `version: "3\.`, out)
	assert.Contains(t, out, `diskSize: "10Gi"`)
}
