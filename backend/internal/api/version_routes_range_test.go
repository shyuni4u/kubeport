package api_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"kubeport/internal/api"
	"kubeport/internal/config"
)

func TestAllVersionRoutesRejectOutOfRange(t *testing.T) {
	s := testStore(t)
	r := api.NewRouter(config.Config{}, api.Deps{Verifier: adminVerifier{}, Store: s})
	name := seedGlobalTemplate(t, r)
	for _, route := range r.Routes() {
		if !strings.Contains(route.Path, "/versions/:v") {
			continue
		}
		for _, v := range []string{"0", "-1", "2147483648", "4294967297", "-4294967295"} {
			path := strings.ReplaceAll(strings.ReplaceAll(route.Path, ":name", name), ":v", v)
			w := do(t, r, route.Method, path, strings.NewReader(`{"notes":"range regression"}`))
			require.Equal(t, http.StatusBadRequest, w.Code, "%s %s: %s", route.Method, path, w.Body.String())
		}
	}
	for _, v := range []string{"0", "-1", "2147483648", "4294967297", "-4294967295"} {
		w := do(t, r, http.MethodPost, "/v1/templates/"+name+"/render?version="+v, strings.NewReader(`{"values":{}}`))
		require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
	}

	// The largest supported version is valid input, even when no row exists.
	for _, path := range []string{"/v1/templates/" + name + "/versions/2147483647", "/v1/templates/" + name + "/render?version=2147483647"} {
		method := http.MethodGet
		if strings.Contains(path, "/render?") {
			method = http.MethodPost
		}
		w := do(t, r, method, path, strings.NewReader(`{"values":{}}`))
		require.Equal(t, http.StatusNotFound, w.Code, w.Body.String())
	}

	w := do(t, r, http.MethodGet, "/v1/templates/"+name+"/versions/1", nil)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
}
