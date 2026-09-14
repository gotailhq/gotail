package admin_test

import (
	"encoding/json"
	"net/http"
	"testing"
)

func TestProjectSettingsAPI(t *testing.T) {
	env := newEnv(t)
	const table = "test_site_settings"

	// Unauthenticated: the types endpoint sits behind the session gate.
	w, _ := doJSON(t, env, "GET", "/admin/api/settings-types", "", nil)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("unauth settings-types: %d", w.Code)
	}

	// Types directory lists the registered setting types, with a three-state
	// icon: null when none was registered (UI shows the default glyph), ""
	// when explicitly disabled, and a /static/ URL for a custom icon.
	w, _ = doJSON(t, env, "GET", "/admin/api/settings-types", env.admin, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("settings-types: %d %s", w.Code, w.Body.String())
	}
	var typesResp struct {
		Types []struct {
			Table       string  `json:"table"`
			DisplayName string  `json:"display_name"`
			Description string  `json:"description"`
			Icon        *string `json:"icon"`
			Direct      bool    `json:"direct"`
		} `json:"types"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &typesResp); err != nil {
		t.Fatal(err)
	}
	icons := map[string]*string{}
	directs := map[string]bool{}
	for i := range typesResp.Types {
		icons[typesResp.Types[i].Table] = typesResp.Types[i].Icon
		directs[typesResp.Types[i].Table] = typesResp.Types[i].Direct
	}
	if len(icons) != 4 {
		t.Fatalf("settings-types = %+v", typesResp)
	}
	if v, ok := icons[table]; !ok || v != nil {
		t.Errorf("no-icon registration must be null (default glyph), got %v", v)
	}
	if v, ok := icons["test_icon_settings"]; !ok || v == nil || *v != "/static/test/icon.png" {
		t.Errorf("custom icon must be a /static/ URL, got %v", v)
	}
	if v, ok := icons["test_no_icon_settings"]; !ok || v == nil || *v != "" {
		t.Errorf("DisableIcon registration must be \"\" (disabled), got %v", v)
	}
	// Direct types get their own sidebar entry instead of a row on the page.
	if directs[table] || directs["test_icon_settings"] || directs["test_no_icon_settings"] {
		t.Errorf("non-direct registrations must have direct=false: %+v", directs)
	}
	if v, ok := icons["test_direct_settings"]; !ok || v != nil || !directs["test_direct_settings"] {
		t.Errorf("direct registration must be flagged with a null icon, got %v / %v", v, directs["test_direct_settings"])
	}

	// Unknown table: 404.
	w, _ = doJSON(t, env, "GET", "/admin/api/settings/nope", env.admin, nil)
	if w.Code != http.StatusNotFound {
		t.Fatalf("unknown setting table: %d", w.Code)
	}

	// First GET: no row yet, so declared defaults are pre-filled and the rest
	// carry zero values.
	w, _ = doJSON(t, env, "GET", "/admin/api/settings/"+table, env.admin, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("settings get (empty): %d %s", w.Code, w.Body.String())
	}
	var form struct {
		TypeName string `json:"type_name"`
		Fields   []struct {
			Name    string `json:"name"`
			Value   string `json:"value"`
			Checked bool   `json:"checked"`
		} `json:"fields"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &form); err != nil {
		t.Fatal(err)
	}
	if form.TypeName != "Test site settings" {
		t.Fatalf("type_name = %q", form.TypeName)
	}
	preSave := map[string]struct {
		Value   string
		Checked bool
	}{}
	for _, f := range form.Fields {
		preSave[f.Name] = struct {
			Value   string
			Checked bool
		}{f.Value, f.Checked}
	}
	if preSave["contact_email"].Value != "" || preSave["contact_email"].Checked {
		t.Fatalf("contact_email should be zero before first save: %+v", preSave)
	}
	if preSave["footer_text"].Value != "Default footer" {
		t.Fatalf("footer_text default = %q, want %q", preSave["footer_text"].Value, "Default footer")
	}
	if !preSave["enabled"].Checked {
		t.Fatalf("enabled default should be checked: %+v", preSave)
	}

	// First PUT creates the singleton row.
	w, _ = doJSON(t, env, "PUT", "/admin/api/settings/"+table, env.admin, map[string]string{
		"contact_email": "hello@example.com",
		"footer_text":   "Footer one",
		"enabled":       "1",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("settings save (create): %d %s", w.Code, w.Body.String())
	}

	// Second GET returns the stored values.
	w, _ = doJSON(t, env, "GET", "/admin/api/settings/"+table, env.admin, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("settings get (stored): %d %s", w.Code, w.Body.String())
	}
	if err := json.Unmarshal(w.Body.Bytes(), &form); err != nil {
		t.Fatal(err)
	}
	byName := map[string]struct {
		Value   string
		Checked bool
	}{}
	for _, f := range form.Fields {
		byName[f.Name] = struct {
			Value   string
			Checked bool
		}{f.Value, f.Checked}
	}
	if byName["contact_email"].Value != "hello@example.com" ||
		byName["footer_text"].Value != "Footer one" ||
		!byName["enabled"].Checked {
		t.Fatalf("stored values = %+v", byName)
	}

	// Second PUT updates the same row (still a singleton).
	w, _ = doJSON(t, env, "PUT", "/admin/api/settings/"+table, env.admin, map[string]string{
		"contact_email": "changed@example.com",
		"footer_text":   "",
		"enabled":       "",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("settings save (update): %d %s", w.Code, w.Body.String())
	}
	var count int64
	if err := env.db.Model(&testSiteSettings{}).Count(&count).Error; err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("singleton row count = %d, want 1", count)
	}
	w, _ = doJSON(t, env, "GET", "/admin/api/settings/"+table, env.admin, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("settings get (updated): %d %s", w.Code, w.Body.String())
	}
	// Fresh struct: json.Unmarshal keeps old field values for keys absent
	// from the response (value is omitted when empty).
	var updated struct {
		Fields []struct {
			Name    string `json:"name"`
			Value   string `json:"value"`
			Checked bool   `json:"checked"`
		} `json:"fields"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &updated); err != nil {
		t.Fatal(err)
	}
	for _, f := range updated.Fields {
		switch f.Name {
		case "contact_email":
			if f.Value != "changed@example.com" {
				t.Fatalf("contact_email = %q", f.Value)
			}
		case "footer_text", "enabled":
			if (f.Value != "" && f.Value != "false") || f.Checked {
				t.Fatalf("cleared field %s not zero: %+v", f.Name, f)
			}
		}
	}

	// Editor role lacks settings permissions: view and save are both 403.
	w, _ = doJSON(t, env, "GET", "/admin/api/settings/"+table, env.editor, nil)
	if w.Code != http.StatusForbidden {
		t.Fatalf("editor settings get: %d", w.Code)
	}
	w, _ = doJSON(t, env, "PUT", "/admin/api/settings/"+table, env.editor, map[string]string{"contact_email": "x"})
	if w.Code != http.StatusForbidden {
		t.Fatalf("editor settings save: %d", w.Code)
	}
}
