package gotail

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gotailhq/gotail/core/search"
)

// Drives a draft through the admin's API and watches what a visitor gets.
func TestDraftStaysOffThePublicSite(t *testing.T) {
	env := newSearchEnv(t)
	_, root, err := env.app.SiteRoot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	api := fmt.Sprintf("/admin/api/pages/%d", root.ID)
	call := func(method, path, body string) map[string]any {
		t.Helper()
		w, out := env.do(t, method, path, body)
		if w.Code != http.StatusOK {
			t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body.String())
		}
		return out
	}
	visitorSees := func(step, want string) {
		t.Helper()
		w := httptest.NewRecorder()
		env.app.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), want) {
			t.Errorf("%s: a visitor gets %d %q, want %q", step, w.Code, w.Body.String(), want)
		}
		hits, err := env.app.Search().Search(context.Background(), want, search.SearchOptions{Limit: 5})
		if err != nil || len(hits) != 1 {
			t.Errorf("%s: searching %q found %+v, error %v", step, want, hits, err)
		}
	}
	editorSees := func(step, want string) {
		t.Helper()
		out := call("GET", api, "")
		if fields := fmt.Sprint(out["fields"]); !strings.Contains(fields, want) {
			t.Errorf("%s: the editor does not show %q: %s", step, want, fields)
		}
	}

	call("PUT", api, `{"title":"First","slug":"home","body":"firstbody"}`)
	call("POST", api+"/publish", "")
	visitorSees("published", "firstbody")

	call("PUT", api, `{"title":"Second","slug":"start","body":"secondbody"}`)
	visitorSees("draft saved", "firstbody")
	editorSees("draft saved", "secondbody")
	if hits, _ := env.app.Search().Search(context.Background(), "secondbody", search.SearchOptions{Limit: 5}); len(hits) != 0 {
		t.Errorf("the draft can be found by searching: %+v", hits)
	}

	call("POST", api+"/publish", "")
	visitorSees("draft published", "secondbody")

	revisions := call("GET", api+"/revisions", "")["rows"].([]any)
	first := ""
	for _, r := range revisions {
		id := fmt.Sprint(r.(map[string]any)["id"])
		if d := call("GET", api+"/revisions/diff?from=current&to="+id, ""); strings.Contains(fmt.Sprint(d["changes"]), "firstbody") {
			first = id
		}
	}
	call("POST", api+"/revisions/"+first+"/restore", "")
	visitorSees("old revision restored", "secondbody")
	editorSees("old revision restored", "firstbody")
	call("POST", api+"/publish", "")
	visitorSees("restored revision published", "firstbody")
}
