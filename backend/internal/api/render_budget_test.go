package api_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"kubeport/internal/api"
	"kubeport/internal/config"
)

func TestRenderHasIndependentBudget(t *testing.T) {
	r := api.NewRouter(config.Config{}, api.Deps{Verifier: adminVerifier{}})
	// Malformed JSON is rejected before DB access; these requests run only in-process.
	served := 0
	limited := false
	for i := 0; i < 200; i++ {
		w := do(t, r, http.MethodPost, "/v1/templates/web/render", strings.NewReader("{"))
		if w.Code == http.StatusTooManyRequests {
			require.Equal(t, "120", w.Header().Get("X-RateLimit-Limit"))
			require.NotEmpty(t, w.Header().Get("Retry-After"))
			limited = true
			break
		}
		require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
		served++
	}
	require.True(t, limited)
	require.GreaterOrEqual(t, served, 120)
	for _, path := range []string{"/v1/templates/preview", "/v1/selfsubjectaccessreview"} {
		w := do(t, r, http.MethodPost, path, strings.NewReader("{"))
		require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
	}
}
