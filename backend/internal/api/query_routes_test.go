package api_test

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"kubeport/internal/api"
	"kubeport/internal/config"
)

// Enumerate the real router so newly added GET endpoints cannot silently ignore
// misspelled query parameters. No DB or cluster should be reached on this path.
func TestAllGETRoutesRejectUnknownQuery(t *testing.T) {
	r := api.NewRouter(config.Config{}, api.Deps{Verifier: adminVerifier{}})
	params := regexp.MustCompile(`[:*][^/]+`)
	for _, route := range r.Routes() {
		if route.Method != http.MethodGet || !strings.HasPrefix(route.Path, "/v1/") {
			continue
		}
		t.Run(route.Path, func(t *testing.T) {
			path := params.ReplaceAllString(route.Path, "6f1c2a4e-9b3d-4c8a-a1e2-3f4b5c6d7e8f")
			req := httptest.NewRequest(http.MethodGet, path+"?__kbp_typo=1", nil)
			req.Header.Set("Authorization", "Bearer test")
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
			require.Equal(t, 400, w.Code, w.Body.String())
			require.Contains(t, w.Body.String(), "unsupported query parameter")
		})
	}
}
