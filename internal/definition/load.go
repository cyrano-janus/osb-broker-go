package definition

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// LoadFromDir reads every *.yaml / *.yml file in dir and parses it as a
// ServiceDefinition. Missing dir yields an empty catalog (no error) so the
// broker can start without definitions.
func LoadFromDir(dir string) ([]*ServiceDefinition, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var out []*ServiceDefinition
	var names []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		n := strings.ToLower(e.Name())
		if strings.HasSuffix(n, ".yaml") || strings.HasSuffix(n, ".yml") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	for _, name := range names {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return nil, err
		}
		sd, err := Parse(data)
		if err != nil {
			return nil, fmt.Errorf("definition %s: %w", name, err)
		}
		out = append(out, sd)
	}
	if err := checkUniqueIDs(out); err != nil {
		return nil, err
	}
	return out, nil
}

// checkUniqueIDs verlangt Service- und Plan-IDs, die ueber alle Definitionen
// eindeutig sind - so wie die OSB-Spezifikation sie fuer den Katalog fordert.
// Doppelte Service-IDs ueberschrieben sich in der Engine stillschweigend; eine
// doppelte Plan-ID machte den Plan eines Datensatzes mehrdeutig, und am Plan
// haengt der Loeschschutz.
func checkUniqueIDs(defs []*ServiceDefinition) error {
	services := map[string]string{}
	plans := map[string]string{}
	for _, d := range defs {
		o := d.Spec.Offering
		if prev, ok := services[o.ID]; ok {
			return fmt.Errorf("service id %q used by %q and %q", o.ID, prev, o.Name)
		}
		services[o.ID] = o.Name
		for _, p := range o.Plans {
			if prev, ok := plans[p.ID]; ok {
				return fmt.Errorf("plan id %q used by %q and %q", p.ID, prev, o.Name)
			}
			plans[p.ID] = o.Name
		}
	}
	return nil
}
