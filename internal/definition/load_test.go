package definition

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoadFromDir_ReadsYAMLFiles(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "a.yaml"), []byte(validYAML), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("skip me"), 0o600))

	sds, err := LoadFromDir(dir)
	require.NoError(t, err)
	assert.Len(t, sds, 1)
	assert.Equal(t, "cnpg-postgresql", sds[0].Metadata.Name)
}

func TestLoadFromDir_MissingDirIsEmpty(t *testing.T) {
	sds, err := LoadFromDir("/nonexistent/dir/xyz")
	require.NoError(t, err)
	assert.Empty(t, sds)
}

func TestLoadFromDir_InvalidDefinitionFails(t *testing.T) {
	dir := t.TempDir()
	bad := strings.Replace(validYAML, "id: f48a9e21-cnpg-0000-0000-000000000001", "id: \"\"", 1)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "bad.yaml"), []byte(bad), 0o600))
	_, err := LoadFromDir(dir)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "bad.yaml")
}

// Service- und Plan-IDs muessen ueber alle Definitionen eindeutig sein: am
// Plan eines Datensatzes haengt der Loeschschutz (Nachpruefung Codex
// 2026-12-11), und doppelte Service-IDs ueberschrieben sich in der Engine.
func TestLoadFromDir_IDsSindUeberAlleDefinitionenEindeutig(t *testing.T) {
	other := strings.NewReplacer(
		"id: f48a9e21-cnpg-0000-0000-000000000001", "id: f48a9e21-cnpg-0000-0000-000000000099",
		"name: cnpg-postgresql", "name: other-postgresql",
	).Replace(validYAML)
	require.NotEqual(t, validYAML, other)
	newPlanIDs := strings.NewReplacer(
		"plan-small-0000-0000-000000000001", "plan-small-0000-0000-000000000099",
		"plan-large-0000-0000-000000000002", "plan-large-0000-0000-000000000099",
	)

	for name, second := range map[string]string{
		"gleiche Plan-ID":    other,
		"gleiche Service-ID": newPlanIDs.Replace(validYAML),
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			require.NoError(t, os.WriteFile(filepath.Join(dir, "a.yaml"), []byte(validYAML), 0o600))
			require.NoError(t, os.WriteFile(filepath.Join(dir, "b.yaml"), []byte(second), 0o600))
			_, err := LoadFromDir(dir)
			assert.Error(t, err)
		})
	}

	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "a.yaml"), []byte(validYAML), 0o600))
	unique := newPlanIDs.Replace(other)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "b.yaml"), []byte(unique), 0o600))
	defs, err := LoadFromDir(dir)
	require.NoError(t, err, "eindeutige IDs laden")
	assert.Len(t, defs, 2)
}

func TestEngine_DefinitionByPlanID(t *testing.T) {
	e := NewEngine(nil, testDefinition(t))
	d, err := e.DefinitionByPlanID(planSmall)
	require.NoError(t, err)
	assert.Equal(t, cnpgServiceID, d.Spec.Offering.ID)

	_, err = e.DefinitionByPlanID("gibt-es-nicht")
	assert.ErrorIs(t, err, ErrPlanUnknown)
}
