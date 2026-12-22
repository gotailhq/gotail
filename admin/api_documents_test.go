package admin_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gotailhq/gotail/core/auth"
	"github.com/gotailhq/gotail/core/media"
)

func TestDocumentsCRUD(t *testing.T) {
	env := newEnv(t)

	w, _ := doJSON(t, env, "GET", "/admin/api/documents", "", nil)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("unauth documents: %d", w.Code)
	}

	body, contentType := makeMultipart("annual-report.pdf", []byte("%PDF-1.4 fake document bytes"))
	req := httptest.NewRequest("POST", "/admin/api/documents/upload", body)
	req.Header.Set("Content-Type", contentType)
	req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: env.admin})
	w = httptest.NewRecorder()
	env.server.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("upload: %d %s", w.Code, w.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	docOut, _ := out["document"].(map[string]any)
	if fmt.Sprint(docOut["title"]) != "annual-report.pdf" || fmt.Sprint(docOut["mime"]) != "application/pdf" {
		t.Errorf("upload out = %v", docOut)
	}

	var doc media.Document
	if err := env.db.First(&doc).Error; err != nil {
		t.Fatal(err)
	}

	// Image bytes are rejected from the document library.
	body, contentType = makeMultipart("sneaky.pdf", makeJPEG(t, 8, 8))
	req = httptest.NewRequest("POST", "/admin/api/documents/upload", body)
	req.Header.Set("Content-Type", contentType)
	req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: env.admin})
	w = httptest.NewRecorder()
	env.server.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("image upload should be 400, got %d %s", w.Code, w.Body.String())
	}

	w, out = doJSON(t, env, "GET", "/admin/api/documents", env.admin, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("documents list: %d %s", w.Code, w.Body.String())
	}
	docs := out["documents"].([]any)
	if len(docs) != 1 || fmt.Sprint(docs[0].(map[string]any)["title"]) != "annual-report.pdf" {
		t.Fatalf("documents list: %v", docs)
	}

	w, out = doJSON(t, env, "PUT", fmt.Sprintf("/admin/api/documents/%d", doc.ID), env.admin, map[string]string{"title": "Annual Report 2025"})
	if w.Code != http.StatusOK {
		t.Fatalf("rename: %d %s", w.Code, w.Body.String())
	}
	docOut, _ = out["document"].(map[string]any)
	if fmt.Sprint(docOut["title"]) != "Annual Report 2025" {
		t.Errorf("rename out = %v", docOut)
	}

	w, _ = doJSON(t, env, "DELETE", fmt.Sprintf("/admin/api/documents/%d", doc.ID), env.admin, nil)
	if w.Code != http.StatusNoContent {
		t.Fatalf("delete: %d %s", w.Code, w.Body.String())
	}
	var count int64
	_ = env.db.Model(&media.Document{}).Count(&count).Error
	if count != 0 {
		t.Error("document still present after delete")
	}
}

func TestFilesImportedWithoutAName(t *testing.T) {
	env := newEnv(t)
	img, doc := media.Image{Title: "Photo", File: "a.png"}, media.Document{Title: "Report", File: "a.pdf"}
	env.db.Create(&img)
	env.db.Create(&doc)
	for _, path := range []string{fmt.Sprintf("/admin/api/media/%d", img.ID), fmt.Sprintf("/admin/api/documents/%d", doc.ID)} {
		_, out := doJSON(t, env, "GET", path, env.admin, nil)
		values := map[string]string{}
		for _, f := range out["fields"].([]any) {
			f := f.(map[string]any)
			value, _ := f["value"].(string)
			values[f["name"].(string)] = value
		}
		if _, offered := values["original_filename"]; offered {
			t.Errorf("%s offers the name of the uploaded file: %v", path, values)
		}
		values["title"] = "New title"
		if w, out := doJSON(t, env, "PUT", path, env.admin, values); w.Code != http.StatusOK {
			t.Errorf("saving the form of %s: %d %v", path, w.Code, out)
		}
	}
	doJSON(t, env, "PUT", fmt.Sprintf("/admin/api/documents/%d", doc.ID), env.admin, map[string]string{"download_filename": " Prices.pdf "})
	if name := env.media.DownloadNameForFile(t.Context(), "a.pdf"); name != "Prices.pdf" {
		t.Errorf("the download is called %q", name)
	}
}
