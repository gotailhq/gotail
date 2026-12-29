package admin_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

// receipt is a model from a program that was there before GoTail.
type receipt struct {
	ID    uint
	What  string  `json:"what"`
	Total float64 `json:"total" gorm:"<-:create"`
	Twice float64 `json:"twice" gorm:"->;type:numeric GENERATED ALWAYS AS (total * 2) STORED"`
}

func (receipt) TableName() string   { return "test_receipts" }
func (receipt) DisplayName() string { return "Receipts" }

// GORM would keep the old value without a word, and the admin would say "saved".
func TestAFormHasOnlyWhatGORMStores(t *testing.T) {
	env := newEnv(t)
	names := func(path string) string {
		t.Helper()
		var names []string
		for _, f := range ask(t, env, "GET", "/admin/api/snippets/test_receipts/"+path, nil)["fields"].([]any) {
			names = append(names, fmt.Sprint(f.(map[string]any)["name"]))
		}
		return strings.Join(names, " ")
	}
	if got := names("new"); got != "what total" {
		t.Errorf("a new one has %q", got)
	}
	w, out := doJSON(t, env, "POST", "/admin/api/snippets/test_receipts", env.admin, map[string]string{"what": "Rope", "total": "12.5"})
	if w.Code != http.StatusCreated {
		t.Fatal(w.Code, out)
	}
	if got := names("1"); got != "what" {
		t.Errorf("later it has %q", got)
	}
	if w, out := doJSON(t, env, "PUT", "/admin/api/snippets/test_receipts/1", env.admin, map[string]string{"what": "Long rope"}); w.Code != http.StatusOK {
		t.Error(w.Code, out)
	}
	var stored receipt
	if err := env.db.First(&stored).Error; err != nil || stored.What != "Long rope" || stored.Total != 12.5 || stored.Twice != 25 {
		t.Errorf("stored is %+v, %v", stored, err)
	}
}
