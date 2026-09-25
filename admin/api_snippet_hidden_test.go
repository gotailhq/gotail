package admin_test

import (
	"fmt"
	"net/http"
	"testing"
)

// TestSnippetSaveKeepsFieldsTheFormHides: a panel declaration is the whole form
// description, so a field the panels leave out (the fixture's Active) is not
// offered. A save must not clear it either — a field nobody can see is a field
// nobody can fix, and the form posts only what it renders.
func TestSnippetSaveKeepsFieldsTheFormHides(t *testing.T) {
	env := newEnv(t)

	if err := env.db.Exec(`INSERT INTO test_authors (name, bio, active) VALUES (?, ?, ?)`, "Held", "before", true).Error; err != nil {
		t.Fatalf("seed: %v", err)
	}
	var seeded author
	if err := env.db.Where("name = ?", "Held").First(&seeded).Error; err != nil {
		t.Fatal(err)
	}

	// Exactly what the form offers: name and bio, and no active.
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
