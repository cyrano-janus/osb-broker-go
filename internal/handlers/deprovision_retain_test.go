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

// Eine fremde service_id darf nicht zu einer Definition fuehren, die den Plan
// der Instanz nicht kennt: sonst griffe der Loeschschutz nicht (Review Codex
// 2026-12-11). Ohne service_id wird weiter geloescht - mit dem Schutz.
func TestDeprovision_FremdeServiceIDUmgehtDenLoeschschutzNicht(t *testing.T) {
	retainYAML := strings.Replace(testDefYAML,
		"        params:\n          size: large\n",
		"        params:\n          size: large\n        retainOnDeprovision: true\n", 1)
	otherYAML := strings.NewReplacer(
		"id: def-svc-0001", "id: def-svc-0002",
		"name: test-db\n", "name: other-db\n",
		"name: test-db\n    description", "name: other-db\n    description",
		"id: def-plan-free", "id: other-plan-free",
		"id: def-plan-paid", "id: other-plan-paid",
	).Replace(testDefYAML)
	require.Contains(t, otherYAML, "def-svc-0002")

	router, oc := routerForYAMLWithRegistry(t, retainYAML, nil, otherYAML)
	ctx := context.Background()

	w := provisionJSON(router, "/v2/service_instances/inst-sid", map[string]interface{}{
		"service_id": "def-svc-0001",
		"plan_id":    "def-plan-paid",
		"context":    map[string]interface{}{"platform": "cloudfoundry"},
	})
	require.Equal(t, http.StatusAccepted, w.Code, "body: %s", w.Body.String())

	del := func(query string) int {
		w := httptest.NewRecorder()
		req, _ := http.NewRequest("DELETE", "/v2/service_instances/inst-sid"+query, nil)
		req.Header.Set("X-Broker-API-Version", "2.17")
		router.ServeHTTP(w, req)
		return w.Code
	}

	assert.Equal(t, http.StatusBadRequest, del("?service_id=def-svc-0002&plan_id=other-plan-paid"))
	_, err := oc.GetCR(ctx, "test.example.com/v1", "Database", "default", "osb-inst-sid")
	require.NoError(t, err, "die fremde service_id darf nichts loeschen")

	assert.Equal(t, http.StatusOK, del(""), "ohne service_id gilt der Datensatz")
	_, err = oc.GetCR(ctx, "test.example.com/v1", "Database", "default", "osb-inst-sid")
	assert.NoError(t, err, "retainOnDeprovision gilt auch ohne service_id")
}

// Variante A (Nutzerentscheid 2026-12-11): ein Datensatz ohne ServiceID
// bestimmt seinen Service ueber die Plan-ID, nicht ueber die Anfrage. Und eine
// Instanz, deren Plan aus der Definition entfernt wurde, laesst sich weiter
// aufraeumen.
func TestDeprovision_DatensatzOhneServiceIDUndEntfernterPlan(t *testing.T) {
	retainYAML := strings.Replace(testDefYAML,
		"        params:\n          size: large\n",
		"        params:\n          size: large\n        retainOnDeprovision: true\n", 1)
	otherYAML := strings.NewReplacer(
		"id: def-svc-0001", "id: def-svc-0002",
		"name: test-db\n", "name: other-db\n",
		"id: def-plan-free", "id: other-plan-free",
		"id: def-plan-paid", "id: other-plan-paid",
	).Replace(testDefYAML)

	router, oc := routerForYAMLWithRegistry(t, retainYAML, nil, otherYAML)
	ctx := context.Background()

	provision := func(id, plan string) {
		w := provisionJSON(router, "/v2/service_instances/"+id, map[string]interface{}{
			"service_id": "def-svc-0001",
			"plan_id":    plan,
			"context":    map[string]interface{}{"platform": "cloudfoundry"},
		})
		require.Equal(t, http.StatusAccepted, w.Code, "body: %s", w.Body.String())
	}
	rewrite := func(id string, f func(*broker.Instance)) {
		inst, err := testStore.GetInstance(ctx, id)
		require.NoError(t, err)
		f(inst)
		require.NoError(t, testStore.PutInstance(ctx, inst))
	}
	del := func(id, query string) int {
		w := httptest.NewRecorder()
		req, _ := http.NewRequest("DELETE", "/v2/service_instances/"+id+query, nil)
		req.Header.Set("X-Broker-API-Version", "2.17")
		router.ServeHTTP(w, req)
		return w.Code
	}
	crExists := func(id string) bool {
		_, err := oc.GetCR(ctx, "test.example.com/v1", "Database", "default", "osb-"+id)
		return err == nil
	}

	t.Run("ohne ServiceID entscheidet die Plan-ID", func(t *testing.T) {
		provision("inst-old", "def-plan-paid")
		rewrite("inst-old", func(i *broker.Instance) { i.ServiceID = "" })

		assert.Equal(t, http.StatusBadRequest, del("inst-old", "?service_id=def-svc-0002&plan_id=other-plan-paid"))
		require.True(t, crExists("inst-old"), "die fremde service_id darf nichts loeschen")

		assert.Equal(t, http.StatusOK, del("inst-old", ""))
		assert.True(t, crExists("inst-old"), "ueber die Plan-ID greift der Loeschschutz")
	})

	t.Run("entfernter Plan wird weiter aufgeraeumt", func(t *testing.T) {
		provision("inst-gone", "def-plan-free")
		rewrite("inst-gone", func(i *broker.Instance) { i.PlanID = "plan-gibt-es-nicht-mehr" })

		assert.Equal(t, http.StatusOK, del("inst-gone", "?service_id=def-svc-0001&plan_id=plan-gibt-es-nicht-mehr"))
		assert.False(t, crExists("inst-gone"), "ohne bekannten Plan wird geloescht, wie dokumentiert")
	})
}
