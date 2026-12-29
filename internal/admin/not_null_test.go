package admin_test

import (
	"fmt"
	"net/http"
	"slices"
	"testing"
	"time"

	"gotail.org/core/media"
	"gotail.org/core/page"
	"gotail.org/core/snippet"
)

// strictPage has fields that may be nil in Go but not in the database.
type strictPage struct {
	page.BasePage
	Teaser *string              `json:"teaser" gorm:"not null"`
	Cover  *media.ImageRef      `json:"cover" gorm:"not null"`
	Maker  *snippet.Ref[author] `json:"maker" gorm:"not null"`
	Ends   *time.Time           `json:"ends" gorm:"not null"`
	Place  *string              `json:"place" gorm:"not null;default:'Quay'"`
	StrictPart
}

type StrictPart struct {
	Source *string `json:"source" gorm:"not null"`
}

func (strictPage) ContentType() string          { return "test.StrictPage" }
func (strictPage) TemplatePath() string         { return "" }
func (strictPage) AllowedParentTypes() []string { return nil }
func (strictPage) AllowedChildTypes() []string  { return nil }

func TestADraftMayBeUnfinishedWhereAColumnAllowsNoNull(t *testing.T) {
	env := newEnv(t)
	path := fmt.Sprint("/admin/api/pages/", ask(t, env, "POST", "/admin/api/pages", map[string]string{
		"parent": fmt.Sprint(homePageID(t, env)), "content_type": "test.StrictPage", "title": "Strict", "slug": "strict"})["id"])
	opened := formValues(ask(t, env, "GET", path, nil))
	if opened["place"] != "Quay" || opened["teaser"] != "" || opened["ends"] != "" {
		t.Errorf("a new page has %v", opened)
	}
	empty := map[string]string{"title": "Strict", "slug": "strict", "teaser": "", "cover": "", "maker": "", "ends": "", "place": "", "source": ""}
	full := map[string]string{"title": "Strict", "slug": "strict", "teaser": "Short", "cover": "1", "maker": "1", "ends": "2026-03-14T19:30:00", "place": "Pier", "source": "Ada"}
	for _, round := range []string{"a new page", "a page that is online"} {
		ask(t, env, "PUT", path, empty)
		w, out := doJSON(t, env, "POST", path+"/publish", env.admin, nil)
		missing, _ := out["fields"].([]any)
		if want := []any{"teaser", "cover", "maker", "ends", "place", "source"}; w.Code != http.StatusBadRequest || !slices.Equal(missing, want) {
			t.Errorf("publishing %s without anything in its fields: %d %v", round, w.Code, out)
		}
		ask(t, env, "PUT", path, full)
		if now := formValues(ask(t, env, "GET", path, nil)); now["teaser"] != "Short" || now["ends"] != full["ends"] || now["source"] != "Ada" {
			t.Errorf("%s has %v", round, now)
		}
		if round == "a new page" {
			ask(t, env, "POST", path+"/publish", nil)
		}
	}
}
