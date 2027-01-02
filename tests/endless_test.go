package tests

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"html/template"
	"runtime/debug"
	"strings"
	"testing"

	"gotail.org"
	"gotail.org/core/page"
	"gotail.org/core/snippet"
	"gotail.org/core/streamfield"
	"gotail.org/core/streamfield/blocks"
)

// bestStory finds its story in Go, and so the place where it stands is lost.
type bestStory struct{ Story page.Ref[longread] }

func (bestStory) Type() string                              { return "best_story" }
func (bestStory) TemplatePath() string                      { return "templates/blocks/best_story.html" }
func (b bestStory) GetContext(*gotail.Request) (any, error) { return b.Story.Get() }

type byWhom struct{ Who snippet.Ref[teaser] }

func (byWhom) Type() string         { return "by_whom" }
func (byWhom) TemplatePath() string { return "templates/blocks/by_whom.html" }

// framed makes its HTML in Go as well.
type framed struct{ Story *page.Ref[longread] }

func (framed) Type() string { return "framed" }
func (f framed) RenderPublic(context.Context) (template.HTML, error) {
	p, err := f.Story.Get()
	if p == nil || err != nil {
		return "", err
	}
	return "<" + p.(*longread).Body.HTML() + ">", nil
}

func fill(t *testing.T, body *streamfield.Schema[longreadBody], items ...string) {
	t.Helper()
	if err := json.Unmarshal([]byte(`{"items":[`+strings.Join(items, ",")+`]}`), body); err != nil {
		t.Fatal(err)
	}
}

// Three stories say who has written them, and that entry shows its three best stories.
func TestStoriesAndTheirAuthorShowEachOther(t *testing.T) {
	snippet.ResetSnippets()
	defer snippet.ResetSnippets()
	snippet.RegisterSnippet(&teaser{})
	streamfield.ResetBlocks()
	defer streamfield.ResetBlocks()
	longreadBlocks = []streamfield.Block{bestStory{}, byWhom{}}
	runs := 0
	project := newProject(t, gotail.Config{TemplateFuncs: template.FuncMap{"ran": func() string { runs++; return "" }}}, map[string]string{
		"longread.html": `{{.Title}}: {{.Body.HTML}}`, "snippets/teasers.html": `{{ran}}({{.Body.HTML}})`,
		"blocks/best_story.html": `{{.Title}} {{.Body.HTML}}`, "blocks/by_whom.html": `{{.Who.HTML}}`,
	}, &longread{})
	ada, stories := &teaser{}, []*longread{{}, {}, {}}
	var best []string
	for i, s := range stories {
		project.publish(project.home, fmt.Sprint("s", i), s)
		best = append(best, fmt.Sprintf(`{"type":"best_story","value":{"story":%d}}`, s.ID))
	}
	fill(t, &ada.Body, best...)
	ok(t, project.DB().Create(ada).Error)
	for _, s := range stories {
		fill(t, &s.Body, fmt.Sprintf(`{"type":"by_whom","value":{"who":%d}}`, ada.ID))
		ok(t, pagesOf(project).Publish(context.Background(), s))
	}
	var log bytes.Buffer
	defer captureDefaultLog(&log)()
	code, body := project.visit("/s0")
	if code != 200 || body != "S0: (S0 S1 S2 )" || runs > 50 {
		t.Errorf("a visitor gets %d %.300s, and the template of the entry has run %d times", code, body, runs)
	}
	if !strings.Contains(log.String(), "without the others in it") {
		t.Errorf("the log says %.600s", &log)
	}
}

// Nobody can stop a program whose stack is full.
func TestTwoPagesThatShowEachOtherInGo(t *testing.T) {
	defer debug.SetMaxStack(debug.SetMaxStack(64 << 20))
	streamfield.ResetBlocks()
	defer streamfield.ResetBlocks()
	longreadBlocks = []streamfield.Block{blocks.CharBlock{}, framed{}}
	project := newProject(t, gotail.Config{}, map[string]string{"longread.html": `{{.Title}}: {{.Body.HTML}}`}, &longread{})
	pages := [2]*longread{{}, {}}
	for i, p := range pages {
		project.publish(project.home, fmt.Sprint("p", i), p)
	}
	for i, p := range pages {
		other := fmt.Sprintf(`{"type":"framed","value":{"story":%d}}`, pages[1-i].ID)
		fill(t, &p.Body, `{"type":"char","value":"text"}`, other, other)
		ok(t, pagesOf(project).Publish(context.Background(), p))
	}
	var log bytes.Buffer
	defer captureDefaultLog(&log)()
	if code, body := project.visit("/p0"); code != 200 || body != "P0: text" || strings.Count(log.String(), "\n") > 3 {
		t.Errorf("a visitor gets %d %.300s, and the log says %.900s", code, body, &log)
	}
}
