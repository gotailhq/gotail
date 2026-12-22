package admin_test

import (
	"fmt"
	"net/http"
	"testing"
)

// The form posts only what it shows, so a save must not clear the rest.
func TestSnippetSaveKeepsFieldsTheFormHides(t *testing.T) {
	env := newEnv(t)

	if err := env.db.Exec(`INSERT INTO test_authors (name, bio, active) VALUES (?, ?, ?)`, "Held", "before", true).Error; err != nil {
		t.Fatalf("seed: %v", err)
	}
	var seeded author
	if err := env.db.Where("name = ?", "Held").First(&seeded).Error; err != nil {
		t.Fatal(err)
	}

	w, out := doJSON(t, env, "PUT", fmt.Sprintf("/admin/api/snippets/test_authors/%d", seeded.ID), env.admin, map[string]string{
		"name": "Held", "bio": "after",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("save: %d %v", w.Code, out)
	}

	var after author
	if err := env.db.First(&after, seeded.ID).Error; err != nil {
		t.Fatal(err)
	}
	if !after.Active {
		t.Error("a save cleared a field the form does not show")
	}
	if after.Bio == nil || *after.Bio != "after" {
		t.Errorf("bio = %v, want the saved value", after.Bio)
	}
}
