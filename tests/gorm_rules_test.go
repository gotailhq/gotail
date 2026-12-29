package tests

import (
	"errors"
	"fmt"
	"net/http"
	"testing"

	"gorm.io/gorm"

	"gotail.org"
	"gotail.org/core/snippet"
)

// ticket has its rules where every GORM project has them.
type ticket struct {
	ID     uint
	Name   string `json:"name"`
	Places int    `json:"places"`
}

func (ticket) TableName() string   { return "tickets" }
func (ticket) DisplayName() string { return "Tickets" }

func (t *ticket) BeforeSave(*gorm.DB) error {
	if t.Places > 10 {
		return errors.New("There are only ten places.")
	}
	return nil
}

func (t *ticket) BeforeDelete(*gorm.DB) error {
	if t.Name == "Sold" {
		return errors.New("This ticket has been sold.")
	}
	return nil
}

func TestAnEditorReadsWhyAMethodOfTheModelHasRefused(t *testing.T) {
	defer snippet.ResetSnippets()
	snippet.RegisterSnippet(&ticket{})
	project, env := trashEnv(t, gotail.Config{}, &section{})
	refuses := func(method, path, body, want string) {
		t.Helper()
		if w, out := env.do(t, method, "/admin/api/"+path, body); w.Code != http.StatusUnprocessableEntity || out["error"] != want {
			t.Errorf("%s %s: %d %v, want %s", method, path, w.Code, out["error"], want)
		}
	}
	refuses("POST", "snippets/tickets", `{"name":"Tour","places":"11"}`, "There are only ten places.")
	path := fmt.Sprint("snippets/tickets/", env.must(t, "POST", "snippets/tickets", `{"name":"Sold","places":"2"}`)["id"])
	refuses("PUT", path, `{"name":"Sold","places":"12"}`, "There are only ten places.")
	refuses("DELETE", path, "", "This ticket has been sold.")
	var stored ticket
	if err := project.DB().First(&stored).Error; err != nil || stored.Places != 2 {
		t.Errorf("stored is %+v, %v", stored, err)
	}
	// The project's own code gets the error as it is.
	if err := project.DB().Create(&ticket{Places: 20}).Error; err == nil || fmt.Sprintf("%T", err) != "*errors.errorString" {
		t.Errorf("Create gives a %T: %v", err, err)
	}
}
