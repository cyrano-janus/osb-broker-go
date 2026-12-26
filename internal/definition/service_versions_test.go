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
					assert.Contains(t, p.MaintenanceInfo.Description, " "+m[1]+".", "%s: %s", p.Name, pattern)
				}
			}
		})
	}
}
