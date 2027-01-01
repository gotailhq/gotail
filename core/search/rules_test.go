package search

import (
	"testing"

	"gotail.org/core/page"
	"gotail.org/core/snippet"
)

type plainCrew struct {
	ID   uint
	Name string
}

func (plainCrew) TableName() string   { return "crews" }
func (plainCrew) DisplayName() string { return "Crews" }

// calledCrew is the same snippet once it has a String method.
type calledCrew struct {
	ID   uint
	Name string
}

func (calledCrew) TableName() string   { return "crews" }
func (calledCrew) DisplayName() string { return "Crews" }

func (c calledCrew) String() string { return c.Name }

type crewPage struct {
	page.BasePage
	Secret string `gotail:"nosearch"`
}

func (crewPage) ContentType() string  { return "search.CrewPage" }
func (crewPage) TemplatePath() string { return "" }

// A String method or a tag is about one type, and a site with thousands of pages does not read those again for a snippet.
func TestARuleIsAboutItsOwnType(t *testing.T) {
	page.ResetPageTypes()
	snippet.ResetSnippets()
	t.Cleanup(func() { page.ResetPageTypes(); snippet.ResetSnippets() })
	page.RegisterPageType(&crewPage{})
	snippet.RegisterSnippet(&plainCrew{})
	before := rulesOfProject()
	snippet.ResetSnippets()
	snippet.RegisterSnippet(&calledCrew{})
	after := rulesOfProject()
	crews := SnippetKey("crews")
	if before[crews] != 0 || after[crews] == 0 || before[""] == after[""] {
		t.Errorf("nobody notices the String method: %v, %v", before, after)
	}
	if before["search.CrewPage"] == 0 || before["search.CrewPage"] != after["search.CrewPage"] {
		t.Errorf("the pages have another number: %v, %v", before, after)
	}
}
