package definition

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

// Fuenf der sieben mitgelieferten Definitionen trugen denselben kopierten
// Readiness-Pfad auf `type=="Ready"`, ohne dass je ein CR des jeweiligen
// Operators dagegen gehalten wurde. Drei davon konnten nie zutreffen - das
// laesst sich am CRD des Operators beweisen, ohne einen Controller zu starten:
//
//   - Redis (opstree): status hat KEINE Eigenschaften. Der API-Server schneidet
//     alles weg, was nicht im Schema steht, also gibt es dort nie conditions.
//   - MinIO Tenant: status hat keine conditions, sondern currentState und
//     healthStatus.
//   - Redpanda Cluster (redpanda.vectorized.io): conditions[].type ist ein Enum
//     mit genau einem Wert, ClusterConfigured.
//
// Diese Pruefung macht das dauerhaft: zu jeder Definition liegt unter
// testdata/crds/ der status-Ausschnitt aus dem CRD ihres Operators, und der
// Readiness-Pfad muss dagegen erfuellbar sein. Sie ersetzt keinen Durchlauf
// gegen einen laufenden Operator - ein Schema sagt, was moeglich ist, nicht was
// der Operator tut. Sie schliesst aber die Faelle aus, die nachweislich
// unmoeglich sind, und die waren hier die Mehrheit.

const crdDir = "testdata/crds"

type crdExcerpt struct {
	Group    string `yaml:"group"`
	Kind     string `yaml:"kind"`
	Versions []struct {
		Name   string                 `yaml:"name"`
		Status map[string]interface{} `yaml:"status"`
	} `yaml:"versions"`
}

func loadCRD(t *testing.T, name string) crdExcerpt {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(crdDir, name+".yaml"))
	require.NoError(t, err, "zu jeder Definition muss ein CRD-Ausschnitt liegen")
	var c crdExcerpt
	require.NoError(t, yaml.Unmarshal(b, &c))
	return c
}

func loadShippedDefinition(t *testing.T, name string) *ServiceDefinition {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "definitions", name+".yaml"))
	require.NoError(t, err)
	sd, err := Parse(b)
	require.NoError(t, err)
	return sd
}

func shippedNames(t *testing.T) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join("..", "..", "definitions", "*.yaml"))
	require.NoError(t, err)
	require.NotEmpty(t, files)
	out := make([]string, 0, len(files))
	for _, f := range files {
		out = append(out, strings.TrimSuffix(filepath.Base(f), ".yaml"))
	}
	return out
}

// statusFor liefert das status-Schema der Version, die die Definition anfasst.
func statusFor(t *testing.T, c crdExcerpt, apiVersion string) (map[string]interface{}, bool) {
	t.Helper()
	_, version, _ := strings.Cut(apiVersion, "/")
	for _, v := range c.Versions {
		if v.Name == version {
			return v.Status, true
		}
	}
	return nil, false
}

// conditionType liest den Condition-Typ aus einem gjson-Pfad der Form
// status.conditions.#(type=="X").status. Leer, wenn der Pfad anders gebaut ist.
var conditionTypeRe = regexp.MustCompile(`conditions\.#\(type==["']([^"']+)["']\)`)

func TestReadiness_JedeDefinitionHatEinCRDSchema(t *testing.T) {
	for _, name := range shippedNames(t) {
		_, err := os.Stat(filepath.Join(crdDir, name+".yaml"))
		assert.NoError(t, err,
			"%s hat keinen CRD-Ausschnitt unter %s - dann ist der Readiness-Pfad ungeprueft, "+
				"und ein falscher faellt erst beim Kunden auf", name, crdDir)
	}
}

func TestReadiness_DerPfadPasstZumSchemaDesOperators(t *testing.T) {
	for _, name := range shippedNames(t) {
		t.Run(name, func(t *testing.T) {
			sd := loadShippedDefinition(t, name)
			crd := loadCRD(t, name)

			gotGroup, _, _ := strings.Cut(sd.Spec.Provision.APIVersion, "/")
			require.Equal(t, crd.Group, gotGroup,
				"die Definition zielt auf eine andere CRD-Gruppe als der hinterlegte Ausschnitt")
			require.Equal(t, crd.Kind, sd.Spec.Provision.Kind)

			status, ok := statusFor(t, crd, sd.Spec.Provision.APIVersion)
			require.True(t, ok, "das CRD kennt die Version aus provision.apiVersion nicht")

			props, _ := status["properties"].(map[string]interface{})
			require.NotEmpty(t, props,
				"das status-Schema hat keine Eigenschaften: der API-Server schneidet dort alles weg, "+
					"eine Readiness aus dem Status ist unmoeglich")

			paths := readinessPaths(sd.Spec.Readiness.StatusJSONPath)
			assertMultipathTypes(t, paths, sd.Spec.Readiness.ExpectedValue, props)

			for _, path := range paths {
				root, _, _ := strings.Cut(path, ".")
				require.Equal(t, "status", root, "der Pfad %q muss unter status beginnen", path)

				field, _, _ := strings.Cut(strings.TrimPrefix(path, "status."), ".")
				_, exists := props[field]
				require.True(t, exists,
					"status.%s gibt es im Schema des Operators nicht - vorhanden sind: %s",
					field, sortedKeys(props))

				// Wo der Operator die Condition-Typen enumeriert, muss der gesuchte
				// dabei sein. Genau daran ist Redpanda aufgefallen.
				if m := conditionTypeRe.FindStringSubmatch(path); m != nil {
					if allowed := conditionTypeEnum(props); len(allowed) > 0 {
						assert.Contains(t, allowed, m[1],
							"der Operator fuehrt nur die Condition-Typen %v - %q kann nie zutreffen",
							allowed, m[1])
					}
				}
			}
		})
	}
}

func conditionTypeEnum(props map[string]interface{}) []string {
	cond, _ := props["conditions"].(map[string]interface{})
	items, _ := cond["items"].(map[string]interface{})
	ip, _ := items["properties"].(map[string]interface{})
	typ, _ := ip["type"].(map[string]interface{})
	raw, _ := typ["enum"].([]interface{})
	out := make([]string, 0, len(raw))
	for _, v := range raw {
		if s, ok := v.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func sortedKeys(m map[string]interface{}) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// readinessPaths zerlegt einen gjson-Mehrfachpfad ([a,b]) in seine Teilpfade,
// damit jeder einzeln gegen das Schema geprueft wird. Ein einfacher Pfad kommt
// unveraendert zurueck. Verschachtelte Mehrfachpfade oder Kommas in Filtern
// kennt keine mitgelieferte Definition; sie wuerden hier falsch zerlegt und
// fielen dann an der status-Pruefung auf, nicht still durch.
func readinessPaths(p string) []string {
	p = strings.TrimPrefix(strings.TrimSpace(p), ".")
	if !strings.HasPrefix(p, "[") || !strings.HasSuffix(p, "]") {
		return []string{p}
	}
	parts := strings.Split(strings.TrimSuffix(strings.TrimPrefix(p, "["), "]"), ",")
	out := make([]string, 0, len(parts))
	for _, s := range parts {
		out = append(out, strings.TrimPrefix(strings.TrimSpace(s), "."))
	}
	return out
}

func TestReadinessPaths_ZerlegtMehrfachpfade(t *testing.T) {
	assert.Equal(t, []string{"status.phase"}, readinessPaths(".status.phase"))
	assert.Equal(t, []string{"status.a", "status.b"}, readinessPaths("[status.a, .status.b]"))
	assert.Equal(t, []string{"spec.x", "status.b"}, readinessPaths("[spec.x,status.b]"),
		"ein Teilpfad ausserhalb von status muss erhalten bleiben, damit die Pruefung ihn ablehnt")
}

// assertMultipathTypes: Bei einem Mehrfachpfad vergleicht die Engine das rohe
// JSON-Array (etwa [true,true]) zeichenweise mit expectedValue. Anders als beim
// einfachen Pfad zaehlt dort der JSON-Typ: ein Boolean steht als true, ein
// String als "true" im Array. Passt der Typ in expectedValue nicht zum Schema,
// wird die Instanz nie bereit. Deshalb muss expectedValue ein kompaktes Array
// mit genau einem Wert je Teilpfad sein, und jeder Wert muss den JSON-Typ haben,
// den das Schema fuer sein Feld deklariert.
//
// Beim einfachen Pfad ist das nicht noetig: die Engine vergleicht dort
// res.String() ohne Gross-/Kleinschreibung, true und "true" ergeben beide true.
func assertMultipathTypes(t *testing.T, paths []string, expected string, props map[string]interface{}) {
	t.Helper()
	if len(paths) < 2 {
		return
	}
	var want []interface{}
	require.NoError(t, json.Unmarshal([]byte(expected), &want),
		"ein Mehrfachpfad braucht als expectedValue ein JSON-Array, nicht %q", expected)
	require.Len(t, want, len(paths), "expectedValue nennt nicht genau einen Wert je Teilpfad")
	require.Equal(t, mustCompact(t, expected), expected,
		"expectedValue muss kompakt geschrieben sein - die Engine vergleicht das rohe, kompakte Array")

	for i, path := range paths {
		rest := strings.TrimPrefix(path, "status.")
		require.NotContains(t, rest, ".",
			"%s: die Typpruefung kennt nur direkte status-Felder - fuer verschachtelte "+
				"Felder muss sie erst erweitert werden", path)
		schema, _ := props[rest].(map[string]interface{})
		schemaType, _ := schema["type"].(string)
		assert.True(t, jsonTypeMatchesSchema(want[i], schemaType),
			"%s: expectedValue fuehrt %s (%T), das Schema deklariert %q - der Vergleich kann nie zutreffen",
			path, mustCompactValue(t, want[i]), want[i], schemaType)
	}
}

// jsonTypeMatchesSchema sagt, ob ein aus JSON gelesener Wert so im Status
// stehen kann, wie das OpenAPI-Schema das Feld deklariert.
func jsonTypeMatchesSchema(v interface{}, schemaType string) bool {
	switch x := v.(type) {
	case bool:
		return schemaType == "boolean"
	case string:
		return schemaType == "string"
	case float64:
		if schemaType == "number" {
			return true
		}
		return schemaType == "integer" && x == float64(int64(x))
	default:
		return false // null, Objekte, Arrays: als Readiness-Wert nicht vorgesehen
	}
}

func TestJSONTypeMatchesSchema(t *testing.T) {
	for _, tc := range []struct {
		v          interface{}
		schemaType string
		ok         bool
	}{
		{true, "boolean", true},
		{true, "string", false},
		{"true", "string", true},
		{"true", "boolean", false}, // die Luecke aus der dritten Pruefrunde
		{float64(3), "integer", true},
		{float64(3.5), "integer", false},
		{float64(3.5), "number", true},
		{nil, "boolean", false},
		{true, "", false}, // Feld ohne Typ im Schema: nicht beweisbar, also ablehnen
	} {
		assert.Equal(t, tc.ok, jsonTypeMatchesSchema(tc.v, tc.schemaType), "%#v gegen %q", tc.v, tc.schemaType)
	}
}

func mustCompactValue(t *testing.T, v interface{}) string {
	t.Helper()
	b, err := json.Marshal(v)
	require.NoError(t, err)
	return string(b)
}

func mustCompact(t *testing.T, s string) string {
	t.Helper()
	var v interface{}
	require.NoError(t, json.Unmarshal([]byte(s), &v))
	b, err := json.Marshal(v)
	require.NoError(t, err)
	return string(b)
}
