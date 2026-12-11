package handlers

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cyrano-janus/osb-broker-go/internal/broker"
)

// Review Codex (2026-12-11): der Handler las den Datensatz, die Engine las ihn
// ein zweites Mal. Scheiterte der zweite Zugriff - ein paralleles DELETE hatte
// den Datensatz eben entfernt, oder der Speicher antwortete nicht -, kannte die
// Engine den Plan nicht mehr und loeschte das CR trotz retainOnDeprovision.

// blindRegistryStore laesst GetInstance scheitern, sobald blind gesetzt ist.
// Alles andere geht an den echten Speicher.
type blindRegistryStore struct {
	broker.StateStore
	blind bool
	err   error
}

func (s *blindRegistryStore) GetInstance(ctx context.Context, id string) (*broker.Instance, error) {
	if s.blind {
		return nil, s.err
	}
	return s.StateStore.GetInstance(ctx, id)
}

func TestDeprovision_LoeschschutzHaeltOhneZweitenLesezugriff(t *testing.T) {
	retainYAML := strings.Replace(testDefYAML,
		"        params:\n          size: large\n",
		"        params:\n          size: large\n        retainOnDeprovision: true\n", 1)
	require.NotEqual(t, testDefYAML, retainYAML, "der Plan paid muss zurueckhalten")

	for name, regErr := range map[string]error{
		"paralleles DELETE": broker.ErrNotFound,
		"Speicherfehler":    errors.New("voruebergehend nicht erreichbar"),
	} {
		t.Run(name, func(t *testing.T) {
			reg := &blindRegistryStore{err: regErr}
			router, oc := routerForYAMLWithRegistry(t, retainYAML, func(s broker.StateStore) broker.StateStore {
				reg.StateStore = s
				return reg
			})
			ctx := context.Background()

			w := provisionJSON(router, "/v2/service_instances/inst-keep", map[string]interface{}{
				"service_id": "def-svc-0001",
				"plan_id":    "def-plan-paid",
				"context":    map[string]interface{}{"platform": "cloudfoundry"},
			})
			require.Equal(t, http.StatusAccepted, w.Code, "body: %s", w.Body.String())
			_, err := oc.GetCR(ctx, "test.example.com/v1", "Database", "default", "osb-inst-keep")
			require.NoError(t, err)

			// Ab jetzt sieht nur die Engine den Datensatz nicht mehr.
			reg.blind = true

			w = httptest.NewRecorder()
			req, _ := http.NewRequest("DELETE", "/v2/service_instances/inst-keep?service_id=def-svc-0001&plan_id=def-plan-paid", nil)
			req.Header.Set("X-Broker-API-Version", "2.17")
			router.ServeHTTP(w, req)
			assert.Equal(t, http.StatusOK, w.Code, "body: %s", w.Body.String())

			_, err = oc.GetCR(ctx, "test.example.com/v1", "Database", "default", "osb-inst-keep")
			assert.NoError(t, err, "retainOnDeprovision: das CR muss stehen bleiben")
		})
	}
}
