package admin_test

import (
	"context"
	"encoding/csv"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gotailhq/gotail/core/audit"
	"github.com/gotailhq/gotail/core/auth"
	"github.com/gotailhq/gotail/core/rbac"
)

// doRaw is doJSON for a response that is not JSON.
func doRaw(t *testing.T, env *testEnv, method, path, cookie string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(""))
	if cookie != "" {
		req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: cookie})
	}
	w := httptest.NewRecorder()
	env.server.Handler().ServeHTTP(w, req)
	return w
}

// auditRows reads the audit list and returns its rows and total.
func auditRows(t *testing.T, env *testEnv, cookie, query string) ([]map[string]any, int64) {
	t.Helper()
	path := "/admin/api/audit"
	if query != "" {
		path += "?" + query
	}
	w, out := doJSON(t, env, "GET", path, cookie, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("audit list (%s): %d %s", query, w.Code, w.Body.String())
	}
	raw, _ := out["rows"].([]any)
	rows := make([]map[string]any, 0, len(raw))
	for _, r := range raw {
		m, _ := r.(map[string]any)
		rows = append(rows, m)
	}
	total := int64(0)
	if f, ok := out["total"].(float64); ok {
		total = int64(f)
	}
	return rows, total
}

func findAction(rows []map[string]any, action string) (map[string]any, bool) {
	for _, r := range rows {
		if fmt.Sprint(r["action"]) == action {
			return r, true
		}
	}
	return nil, false
}

// The middleware records these actions, not their handlers.
func TestAuditRecordsAdminActions(t *testing.T) {
	env := newEnv(t)

	var root struct{ ID uint }
	if err := env.db.Table("pages").Where("path = ?", "root").Scan(&root).Error; err != nil || root.ID == 0 {
		t.Fatalf("root page lookup: %d %v", root.ID, err)
	}

	w, out := doJSON(t, env, "POST", "/admin/api/pages", env.admin, map[string]string{
		"parent": fmt.Sprint(root.ID), "content_type": "test.TestPage", "title": "Audited", "slug": "audited",
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("create page: %d %s", w.Code, w.Body.String())
	}
	pageID := fmt.Sprint(uint(out["id"].(float64)))
	if w, _ := doJSON(t, env, "PUT", "/admin/api/pages/"+pageID, env.admin, map[string]string{
		"title": "Audited again", "slug": "audited",
	}); w.Code != http.StatusOK {
		t.Fatalf("update page: %d", w.Code)
	}
	if w, _ := doJSON(t, env, "POST", "/admin/api/pages/"+pageID+"/publish", env.admin, nil); w.Code != http.StatusOK {
		t.Fatalf("publish page: %d", w.Code)
	}

	if w, _ := doJSON(t, env, "POST", "/admin/api/snippets/test_authors", env.admin, map[string]string{"name": "Ada"}); w.Code != http.StatusCreated {
		t.Fatalf("create snippet: %d", w.Code)
	}
	if w, _ := doJSON(t, env, "POST", "/admin/api/roles", env.admin, map[string]any{"name": "auditors", "permissions": []string{rbac.PermAuditView.Key()}}); w.Code != http.StatusCreated {
		t.Fatalf("create group: %d", w.Code)
	}
	if w, _ := doJSON(t, env, "POST", "/admin/api/users", env.admin, map[string]string{
		"email": "audited@test.dev", "password": "pw-audited-1", "role": rbac.RoleViewer, "is_active": "1",
	}); w.Code != http.StatusCreated {
		t.Fatalf("create user: %d", w.Code)
	}

	rows, total := auditRows(t, env, env.admin, "per_page=100")
	if total < 5 {
		t.Fatalf("logged %d entries, want at least 5: %v", total, rows)
	}
	for _, want := range []string{
		"page.create", "page.update", "page.publish",
		"snippet.create", "group.create", "user.create",
	} {
		if _, ok := findAction(rows, want); !ok {
			t.Errorf("action %q was not logged; logged: %s", want, actionsOf(rows))
		}
	}

	row, _ := findAction(rows, "page.publish")
	if fmt.Sprint(row["user"]) != "admin@test.dev" {
		t.Errorf("actor = %v, want admin@test.dev", row["user"])
	}
	if fmt.Sprint(row["object_type"]) != "page" || fmt.Sprint(row["object_id"]) != pageID {
		t.Errorf("object = %v #%v, want page #%s", row["object_type"], row["object_id"], pageID)
	}
	if fmt.Sprint(row["created_at"]) == "" || fmt.Sprint(row["status"]) != "200" {
		t.Errorf("row lacks a timestamp or status: %v", row)
	}
	if row["failed"] == true {
		t.Errorf("a successful publish was marked failed: %v", row)
	}

	before, _ := auditRows(t, env, env.admin, "per_page=100")
	if w, _ := doJSON(t, env, "GET", "/admin/api/pages", env.admin, nil); w.Code != http.StatusOK {
		t.Fatalf("pages list: %d", w.Code)
	}
	after, _ := auditRows(t, env, env.admin, "per_page=100")
	if len(after) != len(before) {
		t.Errorf("a GET was audited: %d rows before, %d after", len(before), len(after))
	}
}

func TestAuditRecordsSignInAndRefusals(t *testing.T) {
	env := newEnv(t)

	if w, _ := doJSON(t, env, "POST", "/admin/api/login", "", map[string]string{
		"email": "admin@test.dev", "password": "pw-admin",
	}); w.Code != http.StatusOK {
		t.Fatalf("login: %d", w.Code)
	}
	if w, _ := doJSON(t, env, "POST", "/admin/api/login", "", map[string]string{
		"email": "admin@test.dev", "password": "wrong-password",
	}); w.Code != http.StatusUnauthorized {
		t.Fatalf("bad login: %d", w.Code)
	}

	var editor auth.User
	if err := env.db.Where("email = ?", "editor@test.dev").First(&editor).Error; err != nil {
		t.Fatal(err)
	}
	if err := env.db.Model(&editor).Updates(map[string]any{"is_superuser": false, "role": rbac.RoleViewer}).Error; err != nil {
		t.Fatal(err)
	}
	env.enforcer.SetRole(fmt.Sprintf("user:%d", editor.ID), rbac.RoleViewer)
	var root struct{ ID uint }
	if err := env.db.Table("pages").Where("path = ?", "root").Scan(&root).Error; err != nil {
		t.Fatal(err)
	}
	w, _ := doJSON(t, env, "POST", "/admin/api/pages", env.editor, map[string]string{
		"parent": fmt.Sprint(root.ID), "content_type": "test.TestPage", "title": "Nope", "slug": "nope",
	})
	if w.Code != http.StatusForbidden {
		t.Fatalf("viewer created a page: %d", w.Code)
	}

	rows, _ := auditRows(t, env, env.admin, "per_page=100")

	login, ok := findAction(rows, audit.ActionLogin)
	if !ok {
		t.Fatalf("sign-in was not logged: %s", actionsOf(rows))
	}
	if fmt.Sprint(login["user"]) != "admin@test.dev" {
		t.Errorf("sign-in actor = %v", login["user"])
	}

	// A failed sign-in has no account, so the attempted email is kept, never the
	// password.
	failed, ok := findAction(rows, audit.ActionLoginFailed)
	if !ok {
		t.Fatalf("failed sign-in was not logged: %s", actionsOf(rows))
	}
	if failed["user"] != nil && fmt.Sprint(failed["user"]) != "" {
		t.Errorf("a failed sign-in was attributed to %v", failed["user"])
	}
	details := fmt.Sprint(failed["details"]) + fmt.Sprint(failed["summary"])
	if !strings.Contains(details, "admin@test.dev") {
		t.Errorf("failed sign-in does not name the attempted account: %v", failed)
	}
	if strings.Contains(details, "wrong-password") {
		t.Errorf("the attempted password was stored: %v", failed)
	}
	if fmt.Sprint(failed["status"]) != "401" || failed["failed"] != true {
		t.Errorf("failed sign-in row = %v", failed)
	}

	denied, ok := findAction(rows, audit.ActionViewForbidden)
	if !ok {
		t.Fatalf("refused action was not logged: %s", actionsOf(rows))
	}
	if fmt.Sprint(denied["user"]) != "editor@test.dev" {
		t.Errorf("refusal actor = %v, want editor@test.dev", denied["user"])
	}
	if fmt.Sprint(denied["status"]) != "403" {
		t.Errorf("refusal status = %v", denied["status"])
	}

	if w, _ := doJSON(t, env, "POST", "/admin/api/logout", env.admin, nil); w.Code != http.StatusNoContent {
		t.Fatalf("logout: %d", w.Code)
	}
	// The sign-out ended the session the other calls used.
	adminTok, err := env.sessions.Create(superuserID(t, env), "admin@test.dev", true)
	if err != nil {
		t.Fatal(err)
	}
	rows, _ = auditRows(t, env, adminTok, "per_page=100")
	if _, ok := findAction(rows, audit.ActionLogout); !ok {
		t.Errorf("sign-out was not logged: %s", actionsOf(rows))
	}
}

func superuserID(t *testing.T, env *testEnv) uint {
	t.Helper()
	var u auth.User
	if err := env.db.Where("email = ?", "admin@test.dev").First(&u).Error; err != nil {
		t.Fatal(err)
	}
	return u.ID
}

func TestAuditAPIFiltersAndPermission(t *testing.T) {
	env := newEnv(t)

	var root struct{ ID uint }
	_ = env.db.Table("pages").Where("path = ?", "root").Scan(&root).Error
	if w, _ := doJSON(t, env, "POST", "/admin/api/pages", env.admin, map[string]string{
		"parent": fmt.Sprint(root.ID), "content_type": "test.TestPage", "title": "One", "slug": "one",
	}); w.Code != http.StatusCreated {
		t.Fatalf("seed page: %d", w.Code)
	}
	if w, _ := doJSON(t, env, "GET", "/admin/api/audit", env.editor, nil); w.Code != http.StatusForbidden {
		t.Errorf("audit list without audit:view: %d", w.Code)
	}
	if w, _ := doJSON(t, env, "GET", "/admin/api/audit/actions", env.editor, nil); w.Code != http.StatusForbidden {
		t.Errorf("audit actions without audit:view: %d", w.Code)
	}

	if _, total := auditRows(t, env, env.admin, "action=page.create"); total != 1 {
		t.Errorf("action filter matched %d rows, want 1", total)
	}
	if _, total := auditRows(t, env, env.admin, "object_type=page"); total != 1 {
		t.Errorf("object filter matched %d rows, want 1", total)
	}
	if _, total := auditRows(t, env, env.admin, "q=One"); total != 0 {
		t.Errorf("search matched %d rows: the title is not part of the entry", total)
	}
	if _, total := auditRows(t, env, env.admin, "q=page.create"); total != 1 {
		t.Errorf("search by action matched %d rows, want 1", total)
	}
	failedRows, failedTotal := auditRows(t, env, env.admin, "failed=1&per_page=100")
	for _, r := range failedRows {
		if r["failed"] != true {
			t.Errorf("failed=1 returned a successful row: %v", r)
		}
	}
	if _, ok := findAction(failedRows, "page.create"); ok {
		t.Errorf("failed=1 included a successful page.create: %s", actionsOf(failedRows))
	}
	okRows, _ := auditRows(t, env, env.admin, "action=page.create")
	if len(okRows) != 1 || okRows[0]["failed"] == true {
		t.Errorf("the successful create is missing or marked failed: %v", okRows)
	}
	if failedTotal < 0 {
		t.Error("total must not be negative")
	}

	rows, total := auditRows(t, env, env.admin, "page=1&per_page=1")
	if total < 1 || len(rows) != 1 {
		t.Errorf("paging: %d rows of total %d, want 1 row", len(rows), total)
	}

	w, out := doJSON(t, env, "GET", "/admin/api/audit/actions", env.admin, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("audit actions: %d", w.Code)
	}
	actions, _ := out["actions"].([]any)
	found := false
	for _, a := range actions {
		if fmt.Sprint(a) == "page.create" {
			found = true
		}
	}
	if !found {
		t.Errorf("recorded action missing from the filter list: %v", actions)
	}
}

func TestAuditExportCSV(t *testing.T) {
	env := newEnv(t)

	var root struct{ ID uint }
	_ = env.db.Table("pages").Where("path = ?", "root").Scan(&root).Error
	if w, _ := doJSON(t, env, "POST", "/admin/api/pages", env.admin, map[string]string{
		"parent": fmt.Sprint(root.ID), "content_type": "test.TestPage", "title": "Exported", "slug": "exported",
	}); w.Code != http.StatusCreated {
		t.Fatalf("seed page: %d", w.Code)
	}

	if w := doRaw(t, env, "GET", "/admin/api/audit/export.csv", env.editor); w.Code != http.StatusForbidden {
		t.Errorf("export without audit:view: %d", w.Code)
	}

	w := doRaw(t, env, "GET", "/admin/api/audit/export.csv", env.admin)
	if w.Code != http.StatusOK {
		t.Fatalf("export: %d %s", w.Code, w.Body.String())
	}
	ct := w.Header().Get("Content-Type")
	if !strings.HasPrefix(ct, "text/csv") {
		t.Errorf("content type = %q, want text/csv", ct)
	}
	disposition := w.Header().Get("Content-Disposition")
	if !strings.Contains(disposition, "attachment") || !strings.Contains(disposition, ".csv") {
		t.Errorf("content disposition = %q, want an attachment named .csv", disposition)
	}

	body := w.Body.String()
	lines := strings.Split(strings.TrimSpace(body), "\n")
	if len(lines) < 2 {
		t.Fatalf("export has %d lines, want a header and at least one row:\n%s", len(lines), body)
	}
	if !strings.HasPrefix(lines[0], "created_at,user,action") {
		t.Errorf("header = %q", lines[0])
	}
	if !strings.Contains(body, "page.create") || !strings.Contains(body, "admin@test.dev") {
		t.Errorf("export does not describe the action:\n%s", body)
	}
	// The refusal above is a row too.
	if !strings.Contains(body, "failed") {
		t.Errorf("export does not mark refused attempts:\n%s", body)
	}

	w = doRaw(t, env, "GET", "/admin/api/audit/export.csv?action=nothing.matches", env.admin)
	narrowed := w.Body.String()
	if strings.Count(narrowed, "\n") != 1 {
		t.Errorf("a filter that matches nothing still exported rows:\n%s", narrowed)
	}

	rows, _ := auditRows(t, env, env.admin, "action=audit.export&per_page=10")
	if len(rows) == 0 {
		t.Errorf("the export was not recorded: %s", actionsOf(rows))
	} else if !strings.Contains(fmt.Sprint(rows[0]["summary"]), "Exported") {
		t.Errorf("export entry has no summary: %v", rows[0])
	}
}

func TestAuditExportEscapesCSV(t *testing.T) {
	env := newEnv(t)
	if w, _ := doJSON(t, env, "POST", "/admin/api/pages", env.admin, map[string]string{
		"parent": "1", "content_type": "test.TestPage", "title": `Odd, "quoted" title`, "slug": "odd",
	}); w.Code != http.StatusCreated {
		t.Skipf("page create unavailable: %d", w.Code)
	}
	w := doRaw(t, env, "GET", "/admin/api/audit/export.csv?action=page.create", env.admin)
	if w.Code != http.StatusOK {
		t.Fatalf("export: %d", w.Code)
	}
	records, err := csv.NewReader(strings.NewReader(w.Body.String())).ReadAll()
	if err != nil {
		t.Fatalf("the exported file is not valid CSV: %v", err)
	}
	if len(records) != 2 {
		t.Fatalf("export has %d records, want a header and one row", len(records))
	}
	if len(records[1]) != 10 {
		t.Errorf("row has %d fields, want 10: %v", len(records[1]), records[1])
	}
}

// A date is a whole UTC day, and "to" includes the day it names.
func TestAuditDateFilters(t *testing.T) {
	env := newEnv(t)

	now := time.Now().UTC()
	today := now.Format("2006-01-02")
	old := now.AddDate(0, 0, -20)
	entries := []audit.Entry{
		{Action: "page.publish", CreatedAt: old, Status: 200},
		{Action: "page.update", CreatedAt: time.Date(now.Year(), now.Month(), now.Day(), 0, 30, 0, 0, time.UTC), Status: 200},
		{Action: "page.create", CreatedAt: now, Status: 201},
	}
	for _, e := range entries {
		if err := env.db.Create(&e).Error; err != nil {
			t.Fatal(err)
		}
	}

	rows, total := auditRows(t, env, env.admin, "from="+today+"&to="+today+"&per_page=50")
	if total != 2 {
		t.Errorf("today's range matched %d rows, want 2: %s", total, actionsOf(rows))
	}
	if _, ok := findAction(rows, "page.publish"); ok {
		t.Errorf("a 20-day-old entry matched a range for today: %s", actionsOf(rows))
	}
	if _, ok := findAction(rows, "page.create"); !ok {
		t.Errorf("an entry recorded today was excluded by to=%s: %s", today, actionsOf(rows))
	}

	if _, total := auditRows(t, env, env.admin, "to="+today+"&per_page=50"); total != 3 {
		t.Errorf("to-only range matched %d rows, want 3", total)
	}
	if _, total := auditRows(t, env, env.admin, "from="+today+"&per_page=50"); total != 2 {
		t.Errorf("from-only range matched %d rows, want 2", total)
	}

	stamp := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC).Format(time.RFC3339)
	if _, total := auditRows(t, env, env.admin, "from="+url.QueryEscape(stamp)+"&per_page=50"); total != 2 {
		t.Errorf("timestamp bound matched %d rows, want 2", total)
	}

	empty := "from=" + old.AddDate(0, 0, -5).Format("2006-01-02") + "&to=" + old.AddDate(0, 0, -1).Format("2006-01-02")
	if _, total := auditRows(t, env, env.admin, empty); total != 0 {
		t.Errorf("an empty range matched %d rows", total)
	}

	// Nonsense and inverted ranges are refused instead of silently ignored.
	for _, q := range []string{"from=yesterday", "to=18/09/2026", "from=2026-09-18&to=2026-09-01"} {
		w, out := doJSON(t, env, "GET", "/admin/api/audit?"+q, env.admin, nil)
		if w.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400 (%v)", q, w.Code, out)
		}
	}

	w := doRaw(t, env, "GET", "/admin/api/audit/export.csv?from="+today+"&to="+today, env.admin)
	if w.Code != http.StatusOK {
		t.Fatalf("dated export: %d", w.Code)
	}
	body := w.Body.String()
	if strings.Contains(body, "page.publish") {
		t.Errorf("the export ignored the date range:\n%s", body)
	}
	if !strings.Contains(body, "page.create") {
		t.Errorf("the export dropped today's entry:\n%s", body)
	}
}

func TestAuditSearchByActor(t *testing.T) {
	env := newEnv(t)

	var admin auth.User
	if err := env.db.Where("email = ?", "admin@test.dev").First(&admin).Error; err != nil {
		t.Fatal(err)
	}
	anna := &auth.User{Email: "anna.svensson@test.dev", PasswordHash: "x", IsActive: true, Role: rbac.RoleViewer}
	if err := env.db.Create(anna).Error; err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	for _, e := range []audit.Entry{
		{UserID: &admin.ID, Action: "page.create", ObjectType: "page", Status: 201, CreatedAt: now},
		{UserID: &anna.ID, Action: "page.publish", ObjectType: "page", Status: 200, CreatedAt: now},
		{UserID: &anna.ID, Action: "login", ObjectType: "user", Status: 200, CreatedAt: now},
		{Action: audit.ActionLoginFailed, ObjectType: "user", Status: 401, CreatedAt: now,
			Details: `{"summary":"Failed sign-in for anna.svensson@test.dev","email":"anna.svensson@test.dev"}`},
	} {
		if err := env.db.Create(&e).Error; err != nil {
			t.Fatal(err)
		}
	}

	// Her two actions, and the failed sign-in that only names her address.
	rows, total := auditRows(t, env, env.admin, "q=anna.svensson@test.dev&per_page=50")
	if total != 3 {
		t.Errorf("searching the actor's email matched %d entries, want 3: %s", total, actionsOf(rows))
	}
	if _, ok := findAction(rows, "page.publish"); !ok {
		t.Errorf("her publish was not found by her email: %s", actionsOf(rows))
	}
	if _, ok := findAction(rows, "page.create"); ok {
		t.Errorf("another account's entry was pulled in: %s", actionsOf(rows))
	}

	if _, total := auditRows(t, env, env.admin, "q=svensson&per_page=50"); total != 3 {
		t.Errorf("searching part of the email matched %d entries, want 3", total)
	}
	if _, total := auditRows(t, env, env.admin, "q=admin@test.dev&per_page=50"); total != 1 {
		t.Errorf("searching another account matched %d entries, want 1", total)
	}
	rows, total = auditRows(t, env, env.admin, "q=page.publish&per_page=50")
	if total != 1 || fmt.Sprint(rows[0]["user"]) != "anna.svensson@test.dev" {
		t.Errorf("action search = %d rows, %v", total, actionsOf(rows))
	}

	// Every word has to match, in any order.
	if _, total := auditRows(t, env, env.admin, "q=page+publish&per_page=50"); total != 1 {
		t.Errorf("word by word search matched %d entries, want 1", total)
	}
	if _, total := auditRows(t, env, env.admin, "q=publish+page&per_page=50"); total != 1 {
		t.Errorf("word order changed the result: %d entries, want 1", total)
	}
	if _, total := auditRows(t, env, env.admin, "q=page+whatever&per_page=50"); total != 0 {
		t.Errorf("a word matching nothing still matched %d entries", total)
	}
	// One word may match the account and another the action.
	rows, total = auditRows(t, env, env.admin, "q=anna+publish&per_page=50")
	if total != 1 || fmt.Sprint(rows[0]["action"]) != "page.publish" {
		t.Errorf("actor + action search = %d rows, %v", total, actionsOf(rows))
	}
	if _, total := auditRows(t, env, env.admin, "q=admin+publish&per_page=50"); total != 0 {
		t.Errorf("another account's action was matched: %d entries, want 0", total)
	}

	// The search is an OR, which must not swallow the other filters.
	today := now.Format("2006-01-02")
	if _, total := auditRows(t, env, env.admin, "q=svensson&from="+today+"&to="+today+"&per_page=50"); total != 3 {
		t.Errorf("actor search with a date range matched %d entries, want 3", total)
	}
	if _, total := auditRows(t, env, env.admin, "q=svensson&failed=1&per_page=50"); total != 1 {
		t.Errorf("actor search combined with failed-only matched %d entries, want 1", total)
	}
	if _, total := auditRows(t, env, env.admin, "q=svensson&action=login&per_page=50"); total != 1 {
		t.Errorf("actor search combined with an action matched %d entries, want 1", total)
	}
	rows, total = auditRows(t, env, env.admin, "q=svensson&page=1&per_page=2")
	if total != 3 || len(rows) != 2 {
		t.Errorf("paged actor search = %d rows of %d, want 2 of 3", len(rows), total)
	}
	w := doRaw(t, env, "GET", "/admin/api/audit/export.csv?q=svensson", env.admin)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "anna.svensson@test.dev") {
		t.Errorf("export by actor: %d, body=%s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "page.create") {
		t.Errorf("export by actor included another account:\n%s", w.Body.String())
	}
}

func actionsOf(rows []map[string]any) string {
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, fmt.Sprint(r["action"]))
	}
	return strings.Join(out, ", ")
}

// actionsOfRows is actionsOf for the store's own rows.
func actionsOfRows(rows []audit.Entry) string {
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.Action)
	}
	return strings.Join(out, ", ")
}

func TestAuditCanBeTurnedOff(t *testing.T) {
	env := newEnv(t)
	env.server.SetAuditEnabled(false)

	var root struct{ ID uint }
	if err := env.db.Table("pages").Where("path = ?", "root").Scan(&root).Error; err != nil || root.ID == 0 {
		t.Fatalf("root page lookup: %d %v", root.ID, err)
	}
	ctx := context.Background()

	w, out := doJSON(t, env, "POST", "/admin/api/pages", env.admin, map[string]string{
		"parent": fmt.Sprint(root.ID), "content_type": "test.TestPage", "title": "Quiet", "slug": "quiet",
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("creating a page with auditing off: %d %s", w.Code, w.Body.String())
	}
	pageID := fmt.Sprint(uint(out["id"].(float64)))
	login, _ := doJSON(t, env, "POST", "/admin/api/login", "", map[string]string{"email": "admin@test.dev", "password": "pw-admin"})
	if login.Code != http.StatusOK {
		t.Fatalf("sign-in with auditing off: %d %s", login.Code, login.Body.String())
	}

	if n, err := env.server.AuditStore().Count(ctx); err != nil || n != 0 {
		rows, _, listErr := env.server.AuditStore().List(ctx, audit.Filter{PerPage: 50})
		t.Errorf("auditing is off but %d entries were recorded: %v (err %v/%v)", n, actionsOfRows(rows), err, listErr)
	}

	for _, path := range []string{"/admin/api/audit", "/admin/api/audit/actions", "/admin/api/audit/export.csv"} {
		w, _ := doJSON(t, env, "GET", path, env.admin, nil)
		if w.Code != http.StatusNotFound {
			t.Errorf("GET %s = %d with auditing off, want 404", path, w.Code)
		}
	}

	// Settings stops offering the log: an empty one could be mistaken for lost data.
	_, settings := doJSON(t, env, "GET", "/admin/api/settings", env.admin, nil)
	if settings["show_audit"] != false {
		t.Errorf("settings still offer the audit log: %v", settings["show_audit"])
	}
	if settings["show_sites"] != true {
		t.Errorf("turning auditing off hid the rest of Settings: %v", settings)
	}

	env.server.SetAuditEnabled(true)
	if w, _ := doJSON(t, env, "PUT", "/admin/api/pages/"+pageID, env.admin, map[string]string{
		"title": "Quiet again", "slug": "quiet",
	}); w.Code != http.StatusOK {
		t.Fatalf("updating the page once auditing was back on: %d", w.Code)
	}
	if n, err := env.server.AuditStore().Count(ctx); err != nil || n != 1 {
		t.Errorf("count after turning auditing back on = %d (err %v), want 1", n, err)
	}
	if _, total := auditRows(t, env, env.admin, ""); total != 1 {
		t.Errorf("the log is not readable again after turning auditing back on: %d entries", total)
	}
}
