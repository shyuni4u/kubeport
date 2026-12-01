package api_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
	"kubeport/internal/api"
	"kubeport/internal/config"
	"kubeport/internal/store"
)

type failingReleaseUpdateDB struct {
	*pgxpool.Pool
	cancel context.CancelFunc
	calls  int
}

func (db *failingReleaseUpdateDB) Exec(ctx context.Context, query string, args ...interface{}) (pgconn.CommandTag, error) {
	if strings.Contains(query, "-- name: UpdateReleaseValuesAndVersion :exec") {
		db.calls++
		db.cancel() // A disconnected caller must not cancel rollback.
		return pgconn.CommandTag{}, errors.New("private database failure")
	}
	return db.Pool.Exec(ctx, query, args...)
}

type rollbackApplier struct {
	fakeK8sApplier
	contexts  []error
	deadlines []time.Time
}

func (a *rollbackApplier) ApplyAll(ctx context.Context, ns string, yaml []byte) error {
	a.contexts = append(a.contexts, ctx.Err())
	deadline, _ := ctx.Deadline()
	a.deadlines = append(a.deadlines, deadline)
	return a.fakeK8sApplier.ApplyAll(ctx, ns, yaml)
}

type rollbackFactory struct{ applier *rollbackApplier }

func (f rollbackFactory) NewWithToken(_, _, _ string) (api.K8sApplier, error) { return f.applier, nil }

// Use the real advisory lock and generated queries, failing only the final
// UPDATE after Kubernetes accepted the new manifest.
func TestUpdateReleaseRollsBackAfterDatabaseFailure(t *testing.T) {
	s := testStore(t)
	applier := &rollbackApplier{}
	router := api.NewRouter(config.Config{}, api.Deps{Verifier: adminVerifier{}, Store: s, K8sFactory: rollbackFactory{applier}})
	cluster := seedCluster(t, router)
	tpl := seedPublishedTemplate(t, router)
	id := createRelease(t, router, tpl, cluster, "rollback-"+randSuffix(), map[string]any{"Deployment[web].spec.replicas": 1})
	old := append([]byte(nil), applier.applied[len(applier.applied)-1]...)
	applier.applied = nil
	applier.contexts = nil
	applier.deadlines = nil
	pool, err := pgxpool.New(context.Background(), testDatabaseURL())
	require.NoError(t, err)
	defer pool.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	db := &failingReleaseUpdateDB{Pool: pool, cancel: cancel}
	s.Queries = store.New(db)
	req := httptest.NewRequest(http.MethodPut, "/v1/releases/"+id, strings.NewReader(`{"version":1,"values":{"Deployment[web].spec.replicas":2}}`)).WithContext(ctx)
	req.Header.Set("Authorization", "Bearer test")
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	require.Equal(t, 1, db.calls)
	require.Equal(t, 500, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), `"title":"internal"`)
	require.NotContains(t, w.Body.String(), "private database failure")
	require.ErrorIs(t, ctx.Err(), context.Canceled)
	require.Len(t, applier.applied, 2)
	require.NotEqual(t, old, applier.applied[0])
	require.Equal(t, old, applier.applied[1])
	require.NoError(t, applier.contexts[1])
	require.WithinDuration(t, time.Now().Add(30*time.Second), applier.deadlines[1], 5*time.Second)
}
