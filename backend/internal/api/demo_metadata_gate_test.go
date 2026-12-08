package api_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"kubeport/internal/api"
	"kubeport/internal/config"
)

func TestDemoMetadataGateRunsBeforeTemplateLookup(t *testing.T) {
	// No Store: default refusal must occur before revealing or changing a row.
	r := api.NewRouter(config.Config{}, api.Deps{Verifier: demoVerifier{email: "demo-admin@demo.kubeport"}, DemoEmailDomain: "demo.kubeport"})
	req := httptest.NewRequest(http.MethodPatch, "/v1/templates/web-app", strings.NewReader(`{"display_name":"changed"}`))
	req.Header.Set("Authorization", "Bearer x")
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	require.Equal(t, 403, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), `"title":"demo-restricted"`)
}

func TestDemoMetadataGatePreservesOptIn(t *testing.T) {
	s := testStore(t)
	optedIn := newDemoAdminRouterWithTemplateCreate(t, s)
	name := "demo-meta-" + randSuffix()
	w := do(t, optedIn, http.MethodPost, "/v1/templates", strings.NewReader(string(createTemplateBody(name))))
	require.Equal(t, 201, w.Code, w.Body.String())
	publishV1(t, optedIn, name)
	gated := newDemoAdminRouter(t, s, &fakeK8sApplier{})
	w = do(t, gated, http.MethodPatch, "/v1/templates/"+name, strings.NewReader(`{"display_name":"blocked"}`))
	require.Equal(t, 403, w.Code, w.Body.String())
	w = do(t, gated, http.MethodGet, "/v1/templates/"+name, nil)
	require.NotContains(t, w.Body.String(), "blocked")
	w = do(t, optedIn, http.MethodPatch, "/v1/templates/"+name, strings.NewReader(`{"display_name":"allowed metadata"}`))
	require.Equal(t, 200, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), "allowed metadata")
}
