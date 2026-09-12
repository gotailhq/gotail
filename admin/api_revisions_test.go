package admin_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/gotailhq/gotails/core/page"
)

// streamBodyJSON builds the wire value of the test stream field.
func streamBodyJSON(items ...map[string]any) string {
	list := make([]any, 0, len(items))
	for _, it := range items {
		list = append(list, it)
	}
	b, _ := json.Marshal(map[string]any{"items": list})
	return string(b)
}

func TestRevisionsFlow(t *testing.T) {
	env := newEnv(t)

	var root page.BasePage
	if err := env.db.Where("path = ?", "root").First(&root).Error; err != nil {
		t.Fatal(err)
	}

	// Unauthenticated access is rejected.
	w, _ := doJSON(t, env, "GET", "/admin/api/pages/1/revisions", "", nil)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("unauth revisions: %d", w.Code)
	}

	// Create a stream page: the first revision is recorded automatically.
	w, out := doJSON(t, env, "POST", "/admin/api/pages", env.admin, map[string]string{
		"parent": fmt.Sprint(root.ID), "content_type": "test.StreamPage",
		"title": "History Page", "slug": "history-page",
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", w.Code, w.Body.String())
	}
	pageID := fmt.Sprint(out["id"])

	bodyA := streamBodyJSON(
		map[string]any{"type": "rich_text", "value": map[string]any{"html": "<p>First</p>"}},
		map[string]any{"type": "block_quote", "value": map[string]any{"content": "A quote", "citation": "Someone"}},
	)
	w, _ = doJSON(t, env, "PUT", "/admin/api/pages/"+pageID, env.admin, map[string]string{
		"title": "Version One", "slug": "history-page", "body": bodyA,
	})
	if w.Code != http.StatusOK {
		t.Fatalf("save v1: %d %s", w.Code, w.Body.String())
	}

	bodyB := streamBodyJSON(
		map[string]any{"type": "rich_text", "value": map[string]any{"html": "<p>Second</p>"}},
	)
	w, _ = doJSON(t, env, "PUT", "/admin/api/pages/"+pageID, env.admin, map[string]string{
		"title": "Version Two", "slug": "history-page", "body": bodyB,
	})
	if w.Code != http.StatusOK {
		t.Fatalf("save v2: %d %s", w.Code, w.Body.String())
	}

	// Three revisions exist; the newest is listed first.
	w, out = doJSON(t, env, "GET", "/admin/api/pages/"+pageID+"/revisions", env.admin, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("list: %d %s", w.Code, w.Body.String())
	}
	rows, _ := out["revisions"].([]any)
	if len(rows) != 3 {
		t.Fatalf("expected 3 revisions, got %d: %v", len(rows), rows)
	}
	latest, _ := out["latest_revision_id"]
	newestID := fmt.Sprint(rows[0].(map[string]any)["id"])
	if fmt.Sprint(latest) != newestID {
		t.Errorf("latest_revision_id = %v, newest row = %v", latest, newestID)
	}
	createdBy := rows[2].(map[string]any)["created_by"]
	if createdBy != "Admin User" {
		t.Errorf("author of first revision = %v", createdBy)
	}
	for _, row := range rows {
		if row.(map[string]any)["status"] != "draft" {
			t.Errorf("pre-publish revision should be draft: %v", row)
		}
	}

	// Publishing flags the newest revision as published.
	w, _ = doJSON(t, env, "POST", "/admin/api/pages/"+pageID+"/publish", env.admin, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("publish: %d %s", w.Code, w.Body.String())
	}
	w, out = doJSON(t, env, "GET", "/admin/api/pages/"+pageID+"/revisions", env.admin, nil)
	rows, _ = out["revisions"].([]any)
	if rows[0].(map[string]any)["status"] != "published" {
		t.Errorf("newest revision status = %v, want published: %v", rows[0], rows)
	}
	if rows[1].(map[string]any)["status"] != "draft" || rows[2].(map[string]any)["status"] != "draft" {
		t.Errorf("older revisions should be draft: %v", rows)
	}

	// Diff v1 -> v2: title changed, the quote block removed.
	revOld := fmt.Sprint(rows[1].(map[string]any)["id"]) // second newest = "Version One"
	revNew := newestID
	w, out = doJSON(t, env, "GET", "/admin/api/pages/"+pageID+"/revisions/diff?from="+revOld+"&to="+revNew, env.admin, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("diff: %d %s", w.Code, w.Body.String())
	}
	diffs, _ := out["fields"].([]any)
	var titleStatus, removedBlock string
	for _, d := range diffs {
		m := d.(map[string]any)
		if m["field"] == "title" {
			titleStatus = fmt.Sprint(m["status"])
		}
		if s := fmt.Sprint(m["field"]); strings.HasPrefix(s, "body[") && m["status"] == "removed" && strings.Contains(fmt.Sprint(m["old"]), "block_quote") {
			removedBlock = fmt.Sprint(m["old"])
		}
	}
	if titleStatus != "changed" {
		t.Errorf("title diff status = %q (fields: %v)", titleStatus, diffs)
	}
	if removedBlock == "" || !strings.Contains(removedBlock, "block_quote") {
		t.Errorf("expected a removed block_quote entry, got %q (fields: %v)", removedBlock, diffs)
	}

	// Compare v1 against the current content: changes expected.
	w, out = doJSON(t, env, "GET", "/admin/api/pages/"+pageID+"/revisions/"+revOld+"/compare", env.admin, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("compare: %d %s", w.Code, w.Body.String())
	}
	if out["has_changes"] != true {
		t.Errorf("compare expected changes: %v", out)
	}

	// A revision from another page is rejected.
	w, out = doJSON(t, env, "POST", "/admin/api/pages", env.admin, map[string]string{
		"parent": fmt.Sprint(root.ID), "content_type": "test.StreamPage",
		"title": "Other Page", "slug": "other-page",
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("create other: %d %s", w.Code, w.Body.String())
	}
	otherID := fmt.Sprint(out["id"])
	w, out = doJSON(t, env, "GET", "/admin/api/pages/"+otherID+"/revisions", env.admin, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("list other: %d %s", w.Code, w.Body.String())
	}
	otherRows, _ := out["revisions"].([]any)
	otherRev := fmt.Sprint(otherRows[0].(map[string]any)["id"])
	w, _ = doJSON(t, env, "GET", "/admin/api/pages/"+pageID+"/revisions/diff?from="+otherRev+"&to="+revNew, env.admin, nil)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("cross-page diff: %d %s", w.Code, w.Body.String())
	}

	// Restore v1: content reverts and the page is published.
	w, _ = doJSON(t, env, "POST", "/admin/api/pages/"+pageID+"/revisions/"+revOld+"/restore", env.admin, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("restore: %d %s", w.Code, w.Body.String())
	}
	w, out = doJSON(t, env, "GET", "/admin/api/pages/"+pageID, env.admin, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("get after restore: %d %s", w.Code, w.Body.String())
	}
	pg, _ := out["page"].(map[string]any)
	if pg["live"] != true {
		t.Errorf("restored page should be live: %v", pg)
	}
	bodyField := fieldByName(t, out, "body")
	if !strings.Contains(fmt.Sprint(bodyField["value"]), "A quote") {
		t.Errorf("restored body missing old content: %v", bodyField["value"])
	}
	w, out = doJSON(t, env, "GET", "/admin/api/pages/"+pageID+"/revisions", env.admin, nil)
	if fmt.Sprint(out["latest_revision_id"]) != revOld {
		t.Errorf("latest_revision_id after restore = %v, want %v", out["latest_revision_id"], revOld)
	}
	rows, _ = out["revisions"].([]any)
	if rows[0].(map[string]any)["status"] != "published" {
		t.Errorf("restored revision status = %v, want published: %v", rows[0], rows)
	}

	// A draft saved on top of a live page makes the older published revisions
	// read as "published + draft".
	bodyC := streamBodyJSON(
		map[string]any{"type": "rich_text", "value": map[string]any{"html": "<p>Third</p>"}},
	)
	w, _ = doJSON(t, env, "PUT", "/admin/api/pages/"+pageID, env.admin, map[string]string{
		"title": "Version Three", "slug": "history-page", "body": bodyC,
	})
	if w.Code != http.StatusOK {
		t.Fatalf("save v3: %d %s", w.Code, w.Body.String())
	}
	w, out = doJSON(t, env, "GET", "/admin/api/pages/"+pageID+"/revisions", env.admin, nil)
	rows, _ = out["revisions"].([]any)
	if rows[0].(map[string]any)["status"] != "published + draft" {
		t.Errorf("draft saved on a live page = %v, want published + draft: %v", rows[0], rows)
	}
	if rows[1].(map[string]any)["status"] != "published" {
		t.Errorf("earlier published revision = %v, want published: %v", rows[1], rows)
	}

	// Unpublishing records its own "unpublished" revision.
	w, _ = doJSON(t, env, "POST", "/admin/api/pages/"+pageID+"/unpublish", env.admin, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("unpublish: %d %s", w.Code, w.Body.String())
	}
	w, out = doJSON(t, env, "GET", "/admin/api/pages/"+pageID+"/revisions", env.admin, nil)
	rows, _ = out["revisions"].([]any)
	if rows[0].(map[string]any)["status"] != "unpublished" {
		t.Errorf("unpublish event revision = %v, want unpublished: %v", rows[0], rows)
	}
	unpubID := fmt.Sprint(rows[0].(map[string]any)["id"])
	if fmt.Sprint(out["latest_revision_id"]) != unpubID {
		t.Errorf("latest_revision_id after unpublish = %v, want %v", out["latest_revision_id"], unpubID)
	}
}

