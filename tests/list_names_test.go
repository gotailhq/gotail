package tests

import (
	"net/http"
	"strings"
	"testing"

	"gotail.org"
	"gotail.org/core/snippet"
)

// berthState is a number with names, written as every introduction to Go shows it.
type berthState int

func (s berthState) String() string { return [...]string{"open", "closed"}[s] }

type berth struct {
	ID    uint
	Name  string     `json:"name"`
	State berthState `json:"state"`
}

func (berth) TableName() string    { return "berths" }
func (berth) DisplayName() string  { return "Berths" }
func (berth) ListFields() []string { return []string{"Name", "State"} }

// In the form it is a number, so an editor can type one that has no name. The list has to stay.
func TestAListWithANumberThatHasNoName(t *testing.T) {
	defer snippet.ResetSnippets()
	snippet.RegisterSnippet(&berth{})
	_, env := trashEnv(t, gotail.Config{}, &section{})
	env.must(t, "POST", "snippets/berths", `{"name":"North","state":"1"}`)
	env.must(t, "POST", "snippets/berths", `{"name":"West","state":"2"}`)
	w, _ := env.do(t, "GET", "/admin/api/snippets/berths", "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "closed") || !strings.Contains(w.Body.String(), "West") {
		t.Errorf("the list: %d %s", w.Code, w.Body)
	}
}
