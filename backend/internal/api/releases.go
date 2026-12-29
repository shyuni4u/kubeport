package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"gopkg.in/yaml.v3"

	"kubeport/internal/auth"
	"kubeport/internal/k8s"
	"kubeport/internal/store"
	"kubeport/internal/template"
)

const defaultPageLimit = 50

type createReleaseReq struct {
	Template  string          `json:"template"  binding:"required"`
	Version   int             `json:"version"   binding:"required,min=1,max=2147483647"`
	Cluster   string          `json:"cluster"   binding:"required"`
	Namespace string          `json:"namespace" binding:"required"`
	Name      string          `json:"name"      binding:"required,hostname_rfc1123"`
	Values    json.RawMessage `json:"values"    binding:"required"`
}

// resolveUser upserts the authenticated user and returns the DB record.
// NOTE: This does NOT participate in a database transaction. Callers inside
// Store.WithTx blocks (e.g. CreateTemplate) should use the transactional
// Queries directly instead of this helper.
func (h *Handlers) resolveUser(c *gin.Context) (store.User, bool) {
	u, _ := auth.UserFrom(c.Request.Context())
	user, err := h.deps.Store.UpsertUser(c.Request.Context(), store.UpsertUserParams{
		OidcSubject: u.Subject,
		Email:       store.PgText(u.Email),
		DisplayName: store.PgText(u.Name),
	})
	if err != nil {
		internalError(c, "resolveUser", err)
		return store.User{}, false
	}
	return user, true
}

// isAdmin returns true if the authenticated user belongs to kubeport-admin.
func isAdmin(c *gin.Context) bool {
	u, _ := auth.UserFrom(c.Request.Context())
	for _, g := range u.Groups {
		if g == "kubeport-admin" {
			return true
		}
	}
	return false
}

// authorizeReleaseAccess returns true if the caller is an admin or the release's
// creator. On denial it writes a 403 response and returns false. Callers that
// already loaded the release should use this before touching k8s / DB so the
// same rule is applied everywhere (Get/Delete/Update/Logs).
func (h *Handlers) authorizeReleaseAccess(c *gin.Context, rel store.GetReleaseByIDRow) bool {
	if isAdmin(c) {
		// Demo admins keep admin UX but only over demo-owned releases.
		if h.isDemoCaller(c) {
			demoOwned, err := h.isDemoOwnedRelease(c.Request.Context(), rel.CreatedByUserID)
			if err != nil {
				log.Printf("authorizeReleaseAccess: resolve owner: %v", err)
				writeError(c, http.StatusInternalServerError, "internal", "failed to resolve release owner")
				return false
			}
			if !demoOwned {
				writeError(c, http.StatusForbidden, "demo-restricted",
					"demo accounts can only access demo-owned releases")
				return false
			}
		}
		return true
	}
	user, ok := h.resolveUser(c)
	if !ok {
		// resolveUser already wrote a 500.
		return false
	}
	if rel.CreatedByUserID != user.ID {
		writeError(c, http.StatusForbidden, "rbac-denied", "not the release owner")
		return false
	}
	return true
}

// requireDeployableVersion writes an error response and returns false when the
// given template version is not in a state that can back a new or updated
// release. Shared by CreateRelease and UpdateRelease so the status gate is
// defined in exactly one place.
//
// templateName is passed explicitly because store.TemplateVersion does not
// carry it (sqlc row shape) and the error message wants to identify the
// template.
func requireDeployableVersion(c *gin.Context, tv store.TemplateVersion, templateName string) bool {
	if tv.Status == "deprecated" {
		writeError(c, http.StatusBadRequest, "validation-error",
			"template "+templateName+" v"+strconv.Itoa(int(tv.Version))+" is deprecated; pick a non-deprecated version")
		return false
	}
	if tv.Status != "published" {
		writeError(c, http.StatusConflict, "conflict", "version not published")
		return false
	}
	return true
}

// parsePagination extracts limit/offset from query params with defaults.
func parsePagination(c *gin.Context) (limit, offset int32) {
	limit = defaultPageLimit
	if v := c.Query("limit"); v != "" {
		if n, err := strconv.ParseInt(v, 10, 32); err == nil && n > 0 && n <= 200 {
			limit = int32(n)
		}
	}
	if v := c.Query("offset"); v != "" {
		if n, err := strconv.ParseInt(v, 10, 32); err == nil && n >= 0 {
			offset = int32(n)
		}
	}
	return
}

func (h *Handlers) CreateRelease(c *gin.Context) {
	var r createReleaseReq
	if !bindJSON(c, &r) {
		return
	}
	if problem := releaseTargetProblem(r.Namespace, r.Name); problem != "" {
		writeError(c, http.StatusBadRequest, "validation-error", problem)
		return
	}
	ctx := c.Request.Context()
	u, _ := auth.UserFrom(ctx)

	tv, err := h.deps.Store.GetTemplateVersion(ctx, store.GetTemplateVersionParams{
		Name:    r.Template,
		Version: int32(r.Version),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(c, http.StatusNotFound, "not-found", "template version")
		return
	}
	if err != nil {
		internalError(c, "CreateRelease", err)
		return
	}
	tpl, err := h.deps.Store.GetTemplateByName(ctx, r.Template)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeError(c, http.StatusNotFound, "not-found", "template version")
			return
		}
		internalError(c, "CreateRelease: template", err)
		return
	}
	// The catalog shows a caller only the templates on their side of the demo
	// line (scopeTemplatesToDemo), and deploying by name must not cross it
	// either (#226). Answered exactly like a missing version, as the list
	// answers by omission — and before the publish check, whose 409 would
	// otherwise confirm the template exists.
	if h.deps.DemoEmailDomain != "" {
		inScope, err := h.inDemoScope(c, nil, tpl.OwnerUserID)
		if err != nil {
			internalError(c, "CreateRelease: demo scope", err)
			return
		}
		if !inScope {
			writeError(c, http.StatusNotFound, "not-found", "template version")
			return
		}
	}
	// Never published and not the caller's to read: not in their catalog, and
	// every read and write already answers it like a name that matches
	// nothing (#238, #244). The publish check's 409 would confirm the name
	// (#252); a caller who can read the drafts keeps it.
	hidden, err := h.neverPublishedAndUnreadable(c, tpl)
	if err != nil {
		internalError(c, "CreateRelease: draft access", err)
		return
	}
	if hidden {
		writeError(c, http.StatusNotFound, "not-found", "template version")
		return
	}
	if !requireDeployableVersion(c, tv, r.Template) {
		return
	}

	cluster, err := h.deps.Store.GetClusterByName(ctx, r.Cluster)
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(c, http.StatusNotFound, "not-found", "cluster")
		return
	}
	if err != nil {
		internalError(c, "CreateRelease", err)
		return
	}

	// Rendered here to refuse bad values before a row or a cluster call exists,
	// and rendered again below once the row gives the release its id, which
	// every object carries (#195).
	labels := template.Labels{
		ReleaseName:     r.Name,
		TemplateName:    r.Template,
		TemplateVersion: int(tv.Version),
		AppliedBy:       u.Email,
		Namespace:       r.Namespace,
	}
	rendered, err := template.Render(tv.ResourcesYaml, tv.UiSpecYaml, r.Values, labels)
	if err != nil {
		renderProblem(c, err)
		return
	}
	// A demo account's manifest is held to the demo's limits (#350), before
	// the row stores it and before the write budget is spent.
	rendered, passed := h.holdToDemoPolicy(c, "CreateRelease", rendered)
	if !passed {
		return
	}

	// The write budget is spent here, past every check that refuses the
	// request without a cluster call — see Handlers.releaseWrite (#232).
	if overBudget(c, h.releaseWrite) {
		return
	}

	caBundle := cluster.CaBundle.String
	cli, err := h.deps.K8sFactory.NewWithToken(cluster.ApiUrl, caBundle, u.IDToken)
	if err != nil {
		internalError(c, "CreateRelease: k8s client", err)
		return
	}

	user, ok := h.resolveUser(c)
	if !ok {
		return
	}

	// The row comes before the ownership check, and the check before the first
	// apply (#161). In that order:
	//
	//   - A release that already exists is answered by the unique constraint as
	//     the name clash it is (409 conflict). The other way round, its own
	//     objects answered first: for a caller who may write a Secret but not
	//     read it, the dry-run probe reports AlreadyExists, that reads as a
	//     resource-conflict, and the demo seeder's ordinary re-run failed
	//     instead of skipping the release it had already made (codex review).
	//     The constraint also settles two creates of the same name racing.
	//   - Nothing has been applied when the check refuses, so undoing the
	//     refusal is deleting this row. That is the only state in which the
	//     failed-apply cleanup below cannot delete another release's objects:
	//     it deletes by label, and an apply that got partway had already
	//     relabelled whatever it overwrote.
	rel, err := h.deps.Store.InsertRelease(ctx, store.InsertReleaseParams{
		Name:              r.Name,
		TemplateVersionID: tv.ID,
		ClusterID:         cluster.ID,
		Namespace:         r.Namespace,
		ValuesJson:        r.Values,
		RenderedYaml:      string(rendered),
		CreatedByUserID:   user.ID,
	})
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == pgUniqueViolation {
			writeError(c, http.StatusConflict, "conflict", "release name already exists in this cluster/namespace")
			return
		}
		log.Printf("InsertRelease error: %v", err)
		writeError(c, http.StatusInternalServerError, "internal", "failed to create release")
		return
	}
	// dropRow removes the row of a create that stops before anything was
	// applied, so no release is left claiming objects it never had.
	dropRow := func() { h.dropReleaseRow(rel.ID, rel.Name) }

	// The release's identity from here on is its id, not its name (#195): a
	// name frees up when a release is deleted, while objects it could not
	// delete still carry it. The stored YAML carries the id too, since an
	// update's rollback re-applies it.
	uid := releaseUID(rel.ID)
	labels.ReleaseID = uid
	rendered, err = template.Render(tv.ResourcesYaml, tv.UiSpecYaml, r.Values, labels)
	if err == nil {
		rendered, err = h.demoPolicyFill(c, rendered)
	}
	if err == nil {
		err = h.deps.Store.UpdateReleaseValuesAndVersion(ctx, store.UpdateReleaseValuesAndVersionParams{
			ID:                rel.ID,
			TemplateVersionID: tv.ID,
			ValuesJson:        r.Values,
			RenderedYaml:      string(rendered),
		})
	}
	if err != nil {
		dropRow()
		internalError(c, "CreateRelease: render with release id", err)
		return
	}
	rel.RenderedYaml = string(rendered)

	// Never NameOnly: an object without an id cannot belong to a release that
	// did not exist until now.
	ref := k8s.ReleaseRef{Namespace: r.Namespace, Name: r.Name, UID: uid}
	// The check and the apply below must not interleave with another
	// request's for this namespace (#191).
	applyCtx, unlock, err := h.lockApply(ctx, cluster.ApiUrl, r.Namespace)
	if err != nil {
		dropRow()
		internalError(c, "CreateRelease: apply lock", err)
		return
	}
	defer unlock()
	if !h.checkOwnership(c, applyCtx, cli, "CreateRelease", ref, rendered) {
		// checkOwnership has answered.
		dropRow()
		return
	}
	if err := cli.ApplyAll(applyCtx, r.Namespace, rendered); err != nil {
		// Clean up partially created k8s resources with an independent context
		// and a timeout so cleanup doesn't hang indefinitely. Only objects with
		// this release's id (ref is not NameOnly): an unstamped object with the
		// same name is an earlier release's.
		cleanupCtx, cancel := context.WithTimeout(context.Background(), releaseCleanupK8sTimeout)
		if delErr := cli.DeleteByRelease(cleanupCtx, ref, rendered); delErr != nil {
			log.Printf("rollback: failed to delete k8s resources for release %s: %v", r.Name, delErr)
		}
		cancel()
		// Its own budget, whatever the cluster cleanup used (#282).
		dropRow()
		// The apply failing is usually the cluster's authorizer saying no. That
		// is the event an operator needs to be able to look up later — "who
		// tried to deploy what, where, and was refused" — and it used to leave
		// no trace at all (#72). The access log has the request id; this line
		// has the target.
		log.Printf("release apply failed id=%s user=%s cluster=%s ns=%s release=%s: %v",
			requestIDFrom(c), u.Email, cluster.Name, r.Namespace, r.Name, err)
		upstreamError(c, "CreateRelease: apply", err)
		return
	}
	// Redacted like every other read of a release (#196).
	rel.ValuesJson = redactSecretValues(rel.ValuesJson)
	rel.RenderedYaml = redactRenderedSecrets(rel.RenderedYaml)
	c.JSON(http.StatusCreated, rel)
}

// isDemoCaller reports whether the authenticated caller is a demo-domain
// account. Demo accounts are granted kubeport-admin (they must be able to
// author templates for the demo) but their admin powers are deliberately
// scoped to demo-owned objects - see internal/api/permissions.go.
func (h *Handlers) isDemoCaller(c *gin.Context) bool {
	u, _ := auth.UserFrom(c.Request.Context())
	return auth.IsDemoEmail(u.Email, h.deps.DemoEmailDomain)
}

// isDemoOwnedRelease reports whether the release was created by a demo-domain
// user. The bool is only meaningful when err == nil.
func (h *Handlers) isDemoOwnedRelease(ctx context.Context, createdBy pgtype.UUID) (bool, error) {
	owner, err := h.deps.Store.GetUserByID(ctx, createdBy)
	if err != nil {
		return false, err
	}
	return auth.IsDemoEmail(owner.Email.String, h.deps.DemoEmailDomain), nil
}

func (h *Handlers) ListReleases(c *gin.Context) {
	if !onlyQuery(c, "limit", "offset", "cluster", "namespace", "template") {
		return
	}
	ctx := c.Request.Context()
	limit, offset := parsePagination(c)
	// Filters apply in the query, before limit and offset, so a page counts
	// only matching releases (#74).
	cluster, namespace, tpl := optionalText(c.Query("cluster")), optionalText(c.Query("namespace")), optionalText(c.Query("template"))

	// A demo admin gets an admin-shaped list, but scoped to releases created
	// by demo accounts - never a real user's workloads.
	if isAdmin(c) && h.isDemoCaller(c) {
		rows, err := h.deps.Store.ListReleasesForDemoDomain(ctx, store.ListReleasesForDemoDomainParams{
			Domain: h.deps.DemoEmailDomain, Lim: limit, Off: offset,
			Cluster: cluster, Namespace: namespace, Template: tpl,
		})
		if err != nil {
			internalError(c, "ListReleases (demo scope)", err)
			return
		}
		if rows == nil {
			rows = []store.ListReleasesForDemoDomainRow{}
		}
		c.JSON(http.StatusOK, gin.H{"releases": rows})
		return
	}

	if isAdmin(c) {
		rows, err := h.deps.Store.ListAllReleases(ctx, store.ListAllReleasesParams{
			Lim: limit, Off: offset,
			Cluster: cluster, Namespace: namespace, Template: tpl,
		})
		if err != nil {
			internalError(c, "ListReleases (admin)", err)
			return
		}
		if rows == nil {
			rows = []store.ListAllReleasesRow{}
		}
		c.JSON(http.StatusOK, gin.H{"releases": rows})
		return
	}

	user, ok := h.resolveUser(c)
	if !ok {
		return
	}
	rows, err := h.deps.Store.ListReleasesForUser(ctx, store.ListReleasesForUserParams{
		CreatedByUserID: user.ID, Lim: limit, Off: offset,
		Cluster: cluster, Namespace: namespace, Template: tpl,
	})
	if err != nil {
		internalError(c, "ListReleases", err)
		return
	}
	if rows == nil {
		rows = []store.ListReleasesForUserRow{}
	}
	c.JSON(http.StatusOK, gin.H{"releases": rows})
}

func (h *Handlers) GetRelease(c *gin.Context) {
	if !onlyQuery(c, "include") {
		return
	}
	id, err := parseUUID(c.Param("id"))
	if err != nil {
		writeError(c, http.StatusBadRequest, "validation-error", "invalid release id")
		return
	}
	ctx := c.Request.Context()
	rel, err := h.deps.Store.GetReleaseByID(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(c, http.StatusNotFound, "not-found", "release")
		return
	}
	if err != nil {
		internalError(c, "GetRelease", err)
		return
	}

	if !h.authorizeReleaseAccess(c, rel) {
		return
	}

	// The delete confirmation asks for storage_on_delete as it opens (#340).
	// The detail's periodic refresh does not ask, so it spends no cluster calls
	// on it. Asked for and not answerable, it is "unknown", which the
	// confirmation reads as "may be deleted".
	storage := ""
	if c.Query("include") == "storage_on_delete" {
		storage = string(k8s.StorageUnknown)
	}

	u, ok := auth.UserFrom(ctx)
	if !ok {
		respondReleaseOverview(c, rel, nil, "unknown", storage)
		return
	}
	cli, err := h.deps.K8sFactory.NewWithToken(rel.ClusterApiUrl, rel.ClusterCaBundle.String, u.IDToken)
	if err != nil {
		respondReleaseOverview(c, rel, nil, "cluster-unreachable", storage)
		return
	}

	ref := releaseRef(rel)
	if storage != "" {
		if s, err := cli.StorageOnDelete(ctx, ref); err == nil {
			storage = string(s)
		} else {
			log.Printf("GetRelease storage_on_delete id=%s release=%s: %v", requestIDFrom(c), rel.ID, err)
		}
	}
	instances, err := cli.ListInstances(ctx, ref)
	if err != nil {
		respondReleaseOverview(c, rel, nil, "cluster-unreachable", storage)
		return
	}
	if len(instances) == 0 {
		// No pods is not the same as no objects: a CronJob between runs, a
		// Deployment scaled to zero (#33). Only a cluster that shows the
		// objects gone earns resources-missing, whose banner says they were
		// deleted outside kubeport; a cluster that cannot tell leaves it unknown.
		presence, err := cli.ReleasePresence(ctx, ref, []byte(rel.RenderedYaml))
		if err == nil && presence == k8s.PresenceMissing {
			respondReleaseOverview(c, rel, instances, "resources-missing", storage)
			return
		}
		respondReleaseOverview(c, rel, instances, "unknown", storage)
		return
	}

	respondReleaseOverview(c, rel, instances, "", storage)
}

// stuckReasons do not clear by waiting. The kubelet retries them on a back-off
// while the pod stays Pending, or Running and not ready, and a pod that cannot
// pull its image is never restarted — so Phase and Restarts alone left such a
// release on "warning" for good, the colour of one that is still starting.
var stuckReasons = map[string]bool{
	"ImagePullBackOff":           true,
	"ErrImagePull":               true,
	"InvalidImageName":           true,
	"CrashLoopBackOff":           true,
	"OOMKilled":                  true,
	"CreateContainerConfigError": true,
	"CreateContainerError":       true,
}

// respondReleaseOverview writes the release detail response. statusOverride
// pins a specific status string (Plan 8: "cluster-unreachable" /
// "resources-missing" / "unknown" for the no-auth fallback) — pass "" to
// fall back to instance-derived `abstractStatus`. The instances field is
// normalized to [] (never null) so JSON consumers can call .map / .reduce
// without defensive coercion. storage is storage_on_delete, included only when
// it was asked for (non-empty).
func respondReleaseOverview(c *gin.Context, rel store.GetReleaseByIDRow, instances []k8s.Instance, statusOverride, storage string) {
	if instances == nil {
		instances = []k8s.Instance{}
	}
	ready := 0
	for _, i := range instances {
		if i.Ready {
			ready++
		}
	}
	status := statusOverride
	if status == "" {
		status = abstractStatus(instances)
	}
	body := gin.H{
		"id": rel.ID, "name": rel.Name,
		"template":        gin.H{"name": rel.TemplateName, "version": rel.TemplateVersion},
		"cluster":         rel.ClusterName,
		"namespace":       rel.Namespace,
		"values_json":     redactSecretValues(rel.ValuesJson),
		"rendered_yaml":   redactRenderedSecrets(rel.RenderedYaml),
		"instances_total": len(instances),
		"instances_ready": ready,
		"instances":       instances,
		"status":          status,
		"created_at":      rel.CreatedAt,
	}
	if storage != "" {
		body["storage_on_delete"] = storage
	}
	c.JSON(http.StatusOK, body)
}

// abstractStatus derives a summary status from pod instances.
func abstractStatus(instances []k8s.Instance) string {
	const maxRestartsBeforeError = 5
	if len(instances) == 0 {
		return "unknown"
	}
	allReady := true
	hasError := false
	for _, i := range instances {
		if !i.Ready && i.Phase != "Succeeded" {
			allReady = false
		}
		if i.Phase == "Failed" || i.Restarts > maxRestartsBeforeError || stuckReasons[i.Reason] {
			hasError = true
		}
	}
	if hasError {
		return "error"
	}
	if allReady {
		return "healthy"
	}
	return "warning"
}

func (h *Handlers) DeleteRelease(c *gin.Context) {
	if !onlyQuery(c, "force") {
		return
	}
	id, err := parseUUID(c.Param("id"))
	if err != nil {
		writeError(c, http.StatusBadRequest, "validation-error", "invalid release id")
		return
	}
	ctx := c.Request.Context()
	u, _ := auth.UserFrom(ctx)

	// Plan 8 escape hatch: when the cluster is unreachable or its workloads
	// have been externally removed, an admin needs to clean up the orphan
	// DB row without going through k8s. Restricted to admins because it
	// bypasses the safety check that "release exists in cluster" — letting
	// non-admin owners do this would let them lose track of running
	// workloads on a transient network blip.
	force := c.Query("force") == "true"
	if force && !isAdmin(c) {
		writeError(c, http.StatusForbidden, "rbac-denied", "force delete requires admin")
		return
	}
	if force {
		if auth.IsDemoEmail(u.Email, h.deps.DemoEmailDomain) {
			writeError(c, http.StatusForbidden, "demo-restricted", "demo accounts cannot force-delete")
			return
		}
	}

	rel, err := h.deps.Store.GetReleaseByID(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(c, http.StatusNotFound, "not-found", "release")
		return
	}
	if err != nil {
		internalError(c, "DeleteRelease", err)
		return
	}

	if !h.authorizeReleaseAccess(c, rel) {
		return
	}
	// Spent once the caller may delete this release — see Handlers.releaseWrite.
	if overBudget(c, h.releaseWrite) {
		return
	}

	if !force {
		cli, err := h.deps.K8sFactory.NewWithToken(rel.ClusterApiUrl, rel.ClusterCaBundle.String, u.IDToken)
		if err != nil {
			internalError(c, "DeleteRelease: k8s client", err)
			return
		}
		// A release not updated since #195 also has its unstamped objects
		// deleted (see releaseRef); any other keeps its hands off them.
		if err := cli.DeleteByRelease(ctx, releaseRef(rel), []byte(rel.RenderedYaml)); err != nil {
			// The cluster refusing the release's own resources is an RBAC
			// verdict, not a gateway failure (#380): a retry will not clear
			// it. The row stays either way, so the objects still left keep a
			// release pointing at them and an admin can still force-delete.
			if refused, ok := err.(*k8s.DeleteForbiddenError); ok {
				logWithheld(c, "DeleteRelease: delete resources", err)
				writeError(c, http.StatusForbidden, "rbac-denied",
					"the cluster refused deleting this release's "+strings.Join(refused.Resources, ", "))
				return
			}
			upstreamError(c, "DeleteRelease: delete resources", err)
			return
		}
	} else {
		// Audit trail until a real audit log exists. The operator email +
		// release id + name + cluster is the minimum to reconstruct who
		// removed what. We log the raw URL param rather than the parsed
		// `id` because `pgtype.UUID` doesn't implement `fmt.Stringer`, so
		// `%s` would dump the struct fields instead of the canonical UUID
		// text.
		log.Printf("force-delete: user=%s release_id=%s name=%s cluster=%s",
			u.Email, c.Param("id"), rel.Name, rel.ClusterName)
	}

	if err := h.deps.Store.DeleteRelease(ctx, id); err != nil {
		internalError(c, "DeleteRelease", err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"deleted": true, "force": force})
}

// releaseUID is a release's id as the canonical UUID text its objects carry in
// the kubeport.io/release-uid label (#195). pgtype.UUID has no String method.
func releaseUID(id pgtype.UUID) string {
	b := id.Bytes
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// releaseRef identifies a stored release's objects. It is NameOnly while the
// YAML last applied for it carries no id: a release from before #195 that has
// not been updated since, whose objects carry only its name. Once an update
// stamps them, that stops — and with it the name-only fallback that would let
// a same-named release elsewhere be mistaken for this one (security review).
func releaseRef(rel store.GetReleaseByIDRow) k8s.ReleaseRef {
	return k8s.ReleaseRef{
		Namespace: rel.Namespace,
		Name:      rel.Name,
		UID:       releaseUID(rel.ID),
		NameOnly:  lastAppliedWithoutID(rel.RenderedYaml),
	}
}

// lastAppliedWithoutID reports whether stored rendered YAML has objects and
// none of them carries the release id label. The documents are parsed and
// metadata.labels read: text matching found the label inside a ConfigMap value
// just as readily, and took a release from before #195 for a migrated one —
// hiding its pods and leaving its objects behind on delete (codex review).
//
// A render with no objects is not NameOnly: there is nothing from before the id
// to own, and counting it as NameOnly kept a release created since #195 on the
// name-only fallback for good (security review). YAML that does not parse,
// which kubeport never stores, counts as not stamped: the release keeps the
// behaviour it had.
func lastAppliedWithoutID(rendered string) bool {
	dec := yaml.NewDecoder(strings.NewReader(rendered))
	objects := 0
	for {
		var doc struct {
			Metadata struct {
				Labels map[string]any `yaml:"labels"`
			} `yaml:"metadata"`
		}
		if err := dec.Decode(&doc); err != nil {
			if errors.Is(err, io.EOF) {
				return objects > 0
			}
			return true
		}
		objects++
		if v, ok := doc.Metadata.Labels[k8s.ReleaseUIDLabel].(string); ok && v != "" {
			return false
		}
	}
}

func parseUUID(s string) (pgtype.UUID, error) {
	var u pgtype.UUID
	if err := u.Scan(s); err != nil {
		return u, fmt.Errorf("invalid uuid: %w", err)
	}
	return u, nil
}
