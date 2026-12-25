// Package chart traegt die Waechter ueber das Helm-Chart.
//
// Das Chart liefert die ServiceDefinitions als eingebettete Zeichenketten in
// einer Wertedatei aus. Zwei Kopien desselben Inhalts driften auseinander,
// sobald jemand nur eine anfasst - und niemand merkt es, weil beide fuer sich
// gelesen stimmig bleiben. Genau das war der Fall: die eingebettete
// RabbitMQ-Definition fehlten drei Felder, drei Schluessel kamen doppelt vor,
// und eine Definition nannte eine andere CRD-Gruppe als die Datei unter
// definitions/.
//
// Die Waechter hier machen das unmoeglich, ohne die Auslieferung umzubauen:
// die eingebetteten Kopien muessen zeichengleich mit definitions/ sein, jeder
// Schluessel darf genau einmal vorkommen, und die RBAC-Liste muss genau die
// CRD-Gruppen abdecken, die die Definitionen anfassen - nicht weniger (403
// beim Provision) und nicht mehr (unnoetige clusterweite Rechte).
package chart

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

const (
	repoRoot       = "../.."
	definitionsDir = "definitions"
	chartDir       = "deploy/helm/osb-broker-go"
)

func read(t *testing.T, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(repoRoot, rel))
	require.NoError(t, err)
	return string(b)
}

// shippedDefinitions liest die Definitionen, die das Repo ausliefert.
func shippedDefinitions(t *testing.T) map[string]string {
	t.Helper()
	entries, err := filepath.Glob(filepath.Join(repoRoot, definitionsDir, "*.yaml"))
	require.NoError(t, err)
	require.NotEmpty(t, entries, "es muss Definitionen geben")

	out := map[string]string{}
	for _, e := range entries {
		b, err := os.ReadFile(e)
		require.NoError(t, err)
		out[filepath.Base(e)] = string(b)
	}
	return out
}

// embeddedDefinitions liest die in eine Wertedatei eingebetteten Definitionen
// aus dem Rohtext - nicht ueber den YAML-Parser, denn der schluckt doppelte
// Schluessel stillschweigend und laesst genau den Fehler verschwinden, um den
// es hier geht.
func embeddedDefinitions(raw string) map[string][]string {
	out := map[string][]string{}
	lines := strings.Split(raw, "\n")
	key := regexp.MustCompile(`^    ([a-z0-9.-]+\.yaml): \|-?$`)

	for i := 0; i < len(lines); i++ {
		m := key.FindStringSubmatch(lines[i])
		if m == nil {
			continue
		}
		var body []string
		for j := i + 1; j < len(lines); j++ {
			l := lines[j]
			if strings.TrimSpace(l) == "" {
				body = append(body, "")
				continue
			}
			if !strings.HasPrefix(l, "      ") {
				break
			}
			body = append(body, strings.TrimPrefix(l, "      "))
		}
		// Leerzeilen am Ende gehoeren zum Blockende, nicht zum Inhalt.
		for len(body) > 0 && body[len(body)-1] == "" {
			body = body[:len(body)-1]
		}
		out[m[1]] = append(out[m[1]], strings.Join(body, "\n")+"\n")
	}
	return out
}

func TestChart_KeinSchluesselKommtDoppeltVor(t *testing.T) {
	for _, f := range []string{"values-kind.yaml", "values-ci.yaml"} {
		path := filepath.Join(chartDir, f)
		if _, err := os.Stat(filepath.Join(repoRoot, path)); err != nil {
			continue
		}
		for name, bodies := range embeddedDefinitions(read(t, path)) {
			assert.Len(t, bodies, 1,
				"%s: %q kommt %d mal vor - YAML nimmt den letzten, und welcher das ist, sieht niemand",
				f, name, len(bodies))
		}
	}
}

func TestChart_EingebetteteDefinitionenSindZeichengleich(t *testing.T) {
	shipped := shippedDefinitions(t)
	embedded := embeddedDefinitions(read(t, filepath.Join(chartDir, "values-kind.yaml")))

	require.NotEmpty(t, embedded, "values-kind.yaml muss Definitionen einbetten")

	for name, bodies := range embedded {
		want, ok := shipped[name]
		if !assert.True(t, ok, "values-kind.yaml bettet %q ein, das es unter definitions/ nicht gibt", name) {
			continue
		}
		assert.Equal(t, want, bodies[len(bodies)-1],
			"%q weicht von definitions/%s ab - eine Auslieferung damit verhaelt sich anders als das Repo", name, name)
	}

	var missing []string
	for name := range shipped {
		if _, ok := embedded[name]; !ok {
			missing = append(missing, name)
		}
	}
	sort.Strings(missing)
	assert.Empty(t, missing, "definitions/ enthaelt Dateien, die values-kind.yaml nicht ausliefert")
}

// provisionGroups liefert die CRD-Gruppen, die die Definitionen anfassen.
func provisionGroups(t *testing.T) map[string]string {
	t.Helper()
	out := map[string]string{}
	for group, defs := range provisionResources(t) {
		for _, d := range defs {
			out[group] = d.definition
			break
		}
	}
	return out
}

// templateKind ist ein Objekt, das eine Vorlage anlegt.
type templateKind struct {
	kind       string
	definition string
}

// provisionResources liest, was die Vorlagen wirklich anlegen - nicht nur
// spec.provision.apiVersion.
//
// Eine Vorlage darf mehrere Dokumente rendern, und ein zweites Dokument darf
// eine andere Art tragen: cnpg-pgvector legt neben dem Cluster eine Database
// an, die die Erweiterung aktiviert. Wer nur den Vorgabewert liest, uebersieht
// genau das - und ein fehlendes Recht faellt dann beim ersten Provision auf,
// also beim Kunden.
func provisionResources(t *testing.T) map[string][]templateKind {
	t.Helper()
	out := map[string][]templateKind{}
	for name, body := range shippedDefinitions(t) {
		var d struct {
			Spec struct {
				Provision struct {
					APIVersion string `yaml:"apiVersion"`
					Kind       string `yaml:"kind"`
					Template   string `yaml:"template"`
				} `yaml:"provision"`
			} `yaml:"spec"`
		}
		require.NoError(t, yaml.Unmarshal([]byte(body), &d), name)
		pv := d.Spec.Provision
		require.NotEmpty(t, pv.APIVersion, "%s: spec.provision.apiVersion fehlt", name)

		seen := map[string]bool{}
		add := func(apiVersion, kind string) {
			if apiVersion == "" || kind == "" || seen[apiVersion+"/"+kind] {
				return
			}
			seen[apiVersion+"/"+kind] = true
			group, _, _ := strings.Cut(apiVersion, "/")
			out[group] = append(out[group], templateKind{kind: kind, definition: name})
		}
		add(pv.APIVersion, pv.Kind)

		// Jedes Dokument der Vorlage. Ein Dokument, das apiVersion oder kind
		// weglaesst, erbt den Vorgabewert - der steht schon drin.
		for _, doc := range strings.Split(pv.Template, "\n---") {
			av := firstYAMLValue(doc, "apiVersion:")
			k := firstYAMLValue(doc, "kind:")
			if av != "" && k != "" {
				add(av, k)
			}
		}
	}
	return out
}

// firstYAMLValue liest den ersten Wert eines Schluessels auf oberster Ebene.
// Kein YAML-Parser: die Vorlage ist ein Go-Template und vor dem Rendern kein
// gueltiges YAML.
func firstYAMLValue(doc, key string) string {
	for _, line := range strings.Split(doc, "\n") {
		if strings.HasPrefix(line, key) {
			return strings.TrimSpace(strings.Trim(strings.TrimPrefix(line, key), `"'`))
		}
	}
	return ""
}

// chartRBACResources liefert je Gruppe die gewaehrten Ressourcen.
func chartRBACResources(t *testing.T) map[string]map[string]bool {
	t.Helper()
	var v struct {
		RBAC struct {
			OperatorCRDs []struct {
				Group     string   `yaml:"group"`
				Resources []string `yaml:"resources"`
			} `yaml:"operatorCRDs"`
		} `yaml:"rbac"`
	}
	require.NoError(t, yaml.Unmarshal([]byte(read(t, filepath.Join(chartDir, "values.yaml"))), &v))
	out := map[string]map[string]bool{}
	for _, e := range v.RBAC.OperatorCRDs {
		if out[e.Group] == nil {
			out[e.Group] = map[string]bool{}
		}
		for _, r := range e.Resources {
			out[e.Group][r] = true
		}
	}
	return out
}

// Die Mehrzahl legt das CRD fest (spec.names.plural), nicht die Grammatik.
// Meist ist es der kleingeschriebene Kind mit angehaengtem "s"; wo nicht,
// steht der Wert aus `kubectl api-resources` hier. Der Waechter prueft nur,
// dass Tabelle und values.yaml zusammenpassen; ob der Name stimmt, zeigt erst
// ein Lauf gegen den Operator.
var crdPlural = map[string]string{
	"S3Credentials": "s3credentials",
	"S3Identity":    "s3identities",
}

func pluralResource(kind string) string {
	if p, ok := crdPlural[kind]; ok {
		return p
	}
	return strings.ToLower(kind) + "s"
}

// Nicht nur die Gruppe, auch die Ressource. Ein Recht auf `clusters` deckt
// keine `databases`, und der Unterschied faellt sonst erst beim Provision auf.
func TestChart_RBACDecktJedesAngelegteObjektAb(t *testing.T) {
	granted := chartRBACResources(t)

	for group, kinds := range provisionResources(t) {
		for _, tk := range kinds {
			resource := pluralResource(tk.kind)
			assert.True(t, granted[group][resource],
				"rbac.operatorCRDs gewaehrt %q in %q nicht - %s legt es an, das Provision waere 403",
				resource, group, tk.definition)
		}
	}
}

func chartRBACGroups(t *testing.T) map[string]bool {
	t.Helper()
	var v struct {
		RBAC struct {
			OperatorCRDs []struct {
				Group string `yaml:"group"`
			} `yaml:"operatorCRDs"`
		} `yaml:"rbac"`
	}
	require.NoError(t, yaml.Unmarshal([]byte(read(t, filepath.Join(chartDir, "values.yaml"))), &v))
	out := map[string]bool{}
	for _, e := range v.RBAC.OperatorCRDs {
		out[e.Group] = true
	}
	return out
}

// fromStatusGruppen liest, welche Arten eine Definition beim BIND liest.
//
// **Das ist eine zweite Quelle fuer Rechte, und sie wurde uebersehen.**
// spec.bind.fromStatus holt Werte aus dem Status anderer Objekte - etwa die
// externe Adresse eines Service. Ohne Leserecht darauf scheitert nicht das
// Provision, sondern der BIND, und zwar erst dann, wenn ein Kunde ihn aufruft.
func fromStatusGruppen(t *testing.T) map[string]string {
	t.Helper()
	out := map[string]string{}
	eintraege, err := os.ReadDir(filepath.Join(repoRoot, "definitions"))
	require.NoError(t, err)
	for _, e := range eintraege {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".yaml") {
			continue
		}
		var d struct {
			Spec struct {
				Bind struct {
					FromStatus []struct {
						APIVersion string `yaml:"apiVersion"`
					} `yaml:"fromStatus"`
				} `yaml:"bind"`
			} `yaml:"spec"`
		}
		require.NoError(t, yaml.Unmarshal([]byte(read(t,
			filepath.Join("definitions", e.Name()))), &d))
		for _, q := range d.Spec.Bind.FromStatus {
			gruppe := ""
			if i := strings.Index(q.APIVersion, "/"); i >= 0 {
				gruppe = q.APIVersion[:i]
			}
			// Die Kerngruppe heisst "" - sie deckt Service, Secret und
			// dergleichen ab und steht nicht als eigener Eintrag in
			// operatorCRDs.
			if gruppe == "" {
				continue
			}
			out[gruppe] = e.Name()
		}
	}
	return out
}

// Was eine Definition beim Bind liest, braucht ebenfalls ein Recht.
func TestChart_RBACDecktAuchDieBindQuellenAb(t *testing.T) {
	granted := chartRBACGroups(t)

	for group, def := range fromStatusGruppen(t) {
		assert.True(t, granted[group],
			"rbac.operatorCRDs deckt %q nicht ab (von %s in spec.bind.fromStatus gelesen) - "+
				"der Bind waere 403, und zwar erst beim Kunden", group, def)
	}
}

// Eine Definition, deren CRD-Gruppe nicht in rbac.operatorCRDs steht, laesst
// sich ausliefern und scheitert beim Provision mit 403 - also erst beim
// Kunden.
func TestChart_RBACDecktJedeAusgelieferteDefinitionAb(t *testing.T) {
	granted := chartRBACGroups(t)

	for group, def := range provisionGroups(t) {
		assert.True(t, granted[group],
			"rbac.operatorCRDs deckt %q nicht ab (gebraucht von %s) - jedes Provision waere 403", group, def)
	}
}

// Und andersherum: ein clusterweites Recht auf eine Gruppe, die keine
// mitgelieferte Definition anfasst, ist ein Recht zu viel.
func TestChart_RBACGewaehrtNichtsUeberfluessiges(t *testing.T) {
	needed := provisionGroups(t)
	// Auch die Bind-Quellen zaehlen als Nutzung - sonst meldet dieser Waechter
	// ein Recht als ueberfluessig, das der Bind braucht.
	for g, d := range fromStatusGruppen(t) {
		needed[g] = d
	}

	for group := range chartRBACGroups(t) {
		_, used := needed[group]
		assert.True(t, used,
			"rbac.operatorCRDs gewaehrt %q, aber keine mitgelieferte Definition fasst diese Gruppe an", group)
	}
}

// helmAvailable meldet, ob helm im Pfad liegt. Ohne helm werden die
// Render-Waechter uebersprungen statt fehlzuschlagen: sie pruefen das Chart,
// nicht die Werkzeugausstattung des Rechners.
func helmAvailable() bool {
	_, err := exec.LookPath("helm")
	return err == nil
}

func helmTemplate(t *testing.T, valuesFiles ...string) (string, error) {
	return helmTemplateArgs(t, valuesFiles)
}

func helmTemplateArgs(t *testing.T, valuesFiles []string, extra ...string) (string, error) {
	t.Helper()
	args := []string{"template", "guard", chartDir}
	for _, f := range valuesFiles {
		args = append(args, "-f", filepath.Join(chartDir, f))
	}
	args = append(args, extra...)
	cmd := exec.Command("helm", args...)
	cmd.Dir = repoRoot
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// Jede mitgelieferte Wertedatei muss rendern. Eine, die es nicht tut, faellt
// erst bei dem auf, der sie benutzt.
func TestChart_MitgelieferteWertedateienRendern(t *testing.T) {
	if !helmAvailable() {
		t.Skip("helm ist nicht installiert")
	}
	for _, f := range []string{"values-kind.yaml", "values-ci.yaml"} {
		if _, err := os.Stat(filepath.Join(repoRoot, chartDir, f)); err != nil {
			continue
		}
		out, err := helmTemplate(t, f)
		assert.NoError(t, err, "%s rendert nicht:\n%s", f, out)
	}
}

// Das Chart rendert mit seinen Vorgaben absichtlich NICHT: der Aussteller des
// Broker-Zertifikats ist standortabhaengig und laesst sich nicht raten. Ein
// `required` ist die Art, wie Helm "das musst du entscheiden" ausdrueckt.
//
// Geprueft wird deshalb nicht, dass es rendert, sondern dass es aus dem
// richtigen Grund scheitert und den fehlenden Wert beim Namen nennt. Ein
// stilles Rendern mit leerem Aussteller waere schlimmer: das Deployment ginge
// durch und der Broker bekaeme nie ein Zertifikat.
func TestChart_VorgabenScheiternMitAnsage(t *testing.T) {
	if !helmAvailable() {
		t.Skip("helm ist nicht installiert")
	}
	out, err := helmTemplate(t)
	require.Error(t, err, "die Vorgaben duerfen nicht stillschweigend rendern:\n%s", out)
	assert.Contains(t, out, "tls.certManager.issuerRef.name",
		"die Fehlermeldung muss den fehlenden Wert nennen, sonst sucht jemand an der falschen Stelle")
}

// config.logRequests war im Chart dokumentiert, von keinem Template gerendert
// und vom Broker nie gelesen - ein Schalter, den jemand umlegt und der nichts
// tut. Jeder Wert unter config muss als Umgebungsvariable ankommen.
func TestChart_JederConfigWertErreichtDenBroker(t *testing.T) {
	if !helmAvailable() {
		t.Skip("helm ist nicht installiert")
	}
	out, err := helmTemplate(t, "values-kind.yaml")
	require.NoError(t, err, out)

	for key, env := range map[string]string{
		"storeBackend":              "STORE_BACKEND",
		"logRequests":               "LOG_REQUESTS",
		"instanceNamespaceTemplate": "INSTANCE_NAMESPACE_TEMPLATE",
		"instanceNamespaceCreate":   "INSTANCE_NAMESPACE_CREATE",
	} {
		assert.Contains(t, out, "name: "+env,
			"config.%s wird von keinem Template gerendert - der Schalter waere wirkungslos", key)
	}
}

// Die Image-Version stand an drei Stellen und war an zweien verschieden:
// deploy/k8s/broker.yaml nannte v14, Chart.yaml appVersion v9, values-kind.yaml
// pinnte v9. Welche gilt, sieht man dann erst am laufenden Pod.
//
// Eine Quelle: Chart.yaml appVersion. Das Deployment-Template setzt
// `.Values.image.tag | default .Chart.AppVersion`, eine Wertedatei darf also
// schweigen - und tut sie es nicht, muss sie dasselbe sagen.
func TestChart_DieImageVersionStehtAnEinerStelle(t *testing.T) {
	appVersion := regexp.MustCompile(`(?m)^appVersion:\s*"?([^"\n]+)"?`).
		FindStringSubmatch(read(t, filepath.Join(chartDir, "Chart.yaml")))
	require.Len(t, appVersion, 2, "Chart.yaml muss appVersion nennen")
	want := strings.TrimSpace(appVersion[1])

	// Rohmanifest: dieselbe Version, sonst deployt wer es benutzt etwas anderes
	// als wer das Chart benutzt.
	raw := read(t, "deploy/k8s/broker.yaml")
	if m := regexp.MustCompile(`image: osb-broker-go:(\S+)`).FindStringSubmatch(raw); m != nil {
		assert.Equal(t, want, m[1],
			"deploy/k8s/broker.yaml nennt eine andere Version als Chart.yaml appVersion")
	}

	// Wertedateien: entweder schweigen oder dasselbe sagen.
	//
	// values-ci.yaml ist ausgenommen und pinnt "pr": die CI deployt das Image,
	// das sie gerade gebaut hat, und das traegt keine Release-Version. Ein
	// Gleichlauf mit appVersion waere dort nicht nur unnoetig, sondern falsch.
	for _, f := range []string{"values-kind.yaml"} {
		path := filepath.Join(repoRoot, chartDir, f)
		if _, err := os.Stat(path); err != nil {
			continue
		}
		body := read(t, filepath.Join(chartDir, f))
		m := regexp.MustCompile(`(?m)^  tag:\s*"?([^"\n#]+)"?`).FindStringSubmatch(body)
		if m == nil {
			continue // erbt aus Chart.yaml - genau richtig
		}
		if v := strings.TrimSpace(m[1]); v != "" {
			assert.Equal(t, want, v, "%s pinnt eine andere Version als Chart.yaml appVersion", f)
		}
	}
}

// cert-manager mit einem ACME-Issuer bestimmt die Laufzeit nicht selbst: der
// ACME-Server tut es. Ein fest gerendertes `duration` ist dort eine Angabe,
// die nicht gilt - und `renewBefore` wird ungültig, sobald der Server kürzer
// ausstellt als die Vorgabe (Let's Encrypt bietet inzwischen sehr kurze
// Laufzeiten an). Beide Felder müssen weglassbar sein.
func TestChart_ZertifikatsLaufzeitIstWeglassbar(t *testing.T) {
	if !helmAvailable() {
		t.Skip("helm ist nicht installiert")
	}
	out, err := helmTemplateArgs(t, []string{"values-kind.yaml"},
		"--set", "tls.certManager.duration=",
		"--set", "tls.certManager.renewBefore=")
	require.NoError(t, err, out)

	cert := out[strings.Index(out, "kind: Certificate"):]
	assert.NotContains(t, cert, "duration:",
		"ein ACME-Issuer bestimmt die Laufzeit nicht - eine gerenderte Angabe gilt dort nicht")
	assert.NotContains(t, cert, "renewBefore:")
	assert.Contains(t, cert, "issuerRef:", "das Certificate muss trotzdem vollstaendig sein")
}

// deploy/k8s ist der zweite Weg, den Broker auszurollen (und der von CI L2).
// Seine ClusterRole lief dem Chart hinterher: `databases` fehlte, jedes
// pgvector-Provision endete mit 403 - aufgefallen erst, als L2 nach Wochen
// wieder bis zum Gate kam. Gleiche Gruppen, gleiche Ressourcen.
func TestK8s_OperatorRBACDecktDieselbenRessourcenWieDasChart(t *testing.T) {
	type regel struct {
		APIGroups []string `yaml:"apiGroups"`
		Resources []string `yaml:"resources"`
	}
	var role struct {
		Kind  string  `yaml:"kind"`
		Rules []regel `yaml:"rules"`
	}
	dec := yaml.NewDecoder(strings.NewReader(read(t, "deploy/k8s/operator-rbac.yaml")))
	got := map[string]map[string]bool{}
	for {
		role.Kind, role.Rules = "", nil
		err := dec.Decode(&role)
		if errors.Is(err, io.EOF) {
			break
		}
		require.NoError(t, err, "deploy/k8s/operator-rbac.yaml nicht lesbar")
		if role.Kind != "ClusterRole" {
			continue
		}
		for _, r := range role.Rules {
			for _, g := range r.APIGroups {
				if g == "" {
					continue // Kerngruppe (secrets, namespaces) steht nicht in operatorCRDs
				}
				if got[g] == nil {
					got[g] = map[string]bool{}
				}
				for _, res := range r.Resources {
					got[g][res] = true
				}
			}
		}
	}
	assert.Equal(t, chartRBACResources(t), got,
		"deploy/k8s/operator-rbac.yaml und rbac.operatorCRDs im Chart weichen voneinander ab")
}
