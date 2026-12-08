package api

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/require"
	"kubeport/internal/auth"
	"kubeport/internal/store"
)

type cancelledDB struct {
	lookupFailureDB
	contexts []context.Context
}

func (db *cancelledDB) QueryRow(ctx context.Context, _ string, _ ...interface{}) pgx.Row {
	db.contexts = append(db.contexts, ctx)
	return lookupFailureRow{context.Canceled}
}
func (db *cancelledDB) Exec(ctx context.Context, _ string, _ ...interface{}) (pgconn.CommandTag, error) {
	db.contexts = append(db.contexts, ctx)
	return pgconn.CommandTag{}, context.Canceled
}
func TestHandlersForwardRequestCancellation(t *testing.T) {
	for _, name := range []string{"me", "teams", "editor", "openapi", "version"} {
		t.Run(name, func(t *testing.T) {
			db := &cancelledDB{}
			h := &Handlers{deps: Deps{Store: &store.Store{Queries: store.New(db)}}}
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			deadline := time.Now().Add(time.Minute)
			ctx, cancel := context.WithDeadline(context.Background(), deadline)
			defer cancel()
			ctx = auth.WithUser(ctx, auth.RequestUser{Claims: auth.Claims{Subject: "test", Email: "test@example.com"}})
			cancel()
			c.Request = httptest.NewRequest("GET", "/", nil).WithContext(ctx)
			c.Params = gin.Params{{Key: "name", Value: "test"}, {Key: "v", Value: "1"}}
			switch name {
			case "me":
				h.GetMe(c)
			case "teams":
				h.ListTeams(c)
			case "editor":
				h.ensureTemplateEditor(c, "test")
			case "openapi":
				h.proxyOpenAPI(c, "v1")
			case "version":
				h.DeleteTemplateVersion(c)
			}
			require.NotEmpty(t, db.contexts)
			for _, got := range db.contexts {
				require.ErrorIs(t, got.Err(), context.Canceled)
				require.Equal(t, ctx.Done(), got.Done())
				at, ok := got.Deadline()
				require.True(t, ok)
				require.Equal(t, deadline, at)
			}
		})
	}
}

// A gin.Context satisfies context.Context even when request-context fallback
// is disabled. Reject it at Store call sites rather than changing Gin globally.
func TestStoreCallsDoNotPassGinContext(t *testing.T) {
	paths, err := filepath.Glob("*.go")
	require.NoError(t, err)
	for _, path := range paths {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		set := token.NewFileSet()
		file, err := parser.ParseFile(set, path, nil, 0)
		require.NoError(t, err)
		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) == 0 {
				return true
			}
			method, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			receiver, ok := method.X.(*ast.SelectorExpr)
			if !ok || receiver.Sel.Name != "Store" {
				return true
			}
			arg, ok := call.Args[0].(*ast.Ident)
			if ok && arg.Name == "c" {
				t.Errorf("%s: pass c.Request.Context() to Store.%s", set.Position(call.Pos()), method.Sel.Name)
			}
			return true
		})
	}
}
