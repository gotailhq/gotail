---
title: Your content in Go
description: Read it, search it, and create pages from your own code.
meta:
  title: Query and import content with Go and GORM
  description: Pages, snippets and settings are GORM models. Query them in your own code, give visitors a search page, and create pages from code.
weight: 5
also: test testing unit integration import migration script job cron settings setting opening hours search page full text find query gorm models
thing: braces
things: [book, switch, magnifier, paper, bell, clipboard]
---

Your page types, snippets and settings are GORM models. Whatever you know about GORM works with them, in your own routes, jobs and services.

## Read it

`app.DB()` is the database. In a method that has a request, it is `request.DB()`.

```go
var stories []models.Story
err := app.DB().Where("live").Order("date DESC").Limit(20).Find(&stories).Error
```

Each story has all of its fields, its address in `story.URL()`, and the pictures and blocks that a template would have.

A site with many thousands of stories finds the newest ones faster when the field that you sort by has an index: `gorm:"index"`.

A route of your own has no page, but it can have a [request](request.md#what-the-request-knows) as well: `gotail.RequestOf(r)` says who is signed in, and on which site. JSON for an app or a front end has a guide of its own: [An API of your own](api.md).

A table that has nothing to do with the admin, such as a list of visits, needs no registration. It is a plain GORM model, and `db.AutoMigrate(&models.Visit{})` in `main.go` makes its table.

## Keep one of a kind

Opening hours, a phone number, the line at the bottom of every page: there is only one of each, so it is neither a page nor a snippet. It is a setting, a model with a single row and a form of its own under **Settings**:

```go {file="models/hours.go"}
package models

type OpeningHours struct {
	ID       uint
	Weekdays string `json:"weekdays"`
	Sundays  string `json:"sundays"`
}

func (OpeningHours) TableName() string   { return "opening_hours" }
func (OpeningHours) DisplayName() string { return "Opening hours" }
```

```go {file="main.go" at="below app.RegisterSnippet(&models.Author"}
	app.RegisterSetting(&models.OpeningHours{})
```

Every page may want to show them, so this is a case for a function that all templates have:

```go {file="hours.go"}
package main

import (
	"gotail.org"

	"harbour/models"
)

func hours() (models.OpeningHours, error) {
	var hours models.OpeningHours
	err := gotail.GetApp().DB().Limit(1).Find(&hours).Error
	return hours, err
}
```

```go {file="main.go" at="below BaseURL:"}
		TemplateFuncs: template.FuncMap{"hours": hours},
```

```go {file="main.go" at="above \"log\""}
	"html/template"
```

```go-html-template
{{with hours}}{{if .Weekdays}}
<p>Weekdays {{.Weekdays}}, Sundays {{.Sundays}}</p>
{{end}}{{end}}
```

Until somebody has saved the form, the fields are empty, and the `if` hides the line.

## Let visitors search

The search of the admin can also serve your visitors. It knows every text on a page, blocks included. Because it belongs to the admin, it also finds drafts, unless you ask for what is `Live`:

```go {file="models/search.go"}
package models

import (
	"gotail.org"
	"gotail.org/core/page"
	"gotail.org/core/search"
)

type SearchPage struct {
	page.BasePage `gorm:"embedded"`
}

func (SearchPage) ContentType() string          { return "models.SearchPage" }
func (SearchPage) TemplatePath() string         { return "templates/search.html" }
func (SearchPage) AllowedParentTypes() []string { return nil }
func (SearchPage) AllowedChildTypes() []string  { return page.NoTypes }

type searchContext struct {
	SearchPage
	Words string
	Found []search.SearchResult
}

func (s SearchPage) GetContext(request *gotail.Request) (any, error) {
	visit := request.HTTP()
	context := searchContext{SearchPage: s, Words: visit.FormValue("q")}
	if context.Words == "" {
		return context, nil
	}
	stories := search.SearchOptions{ContentTypes: []string{"models.Story"}, Live: true, Limit: 20}
	found, err := gotail.GetApp().Search().Search(visit.Context(), context.Words, stories)
	context.Found = found
	return context, err
}
```

```go-html-template {file="templates/search.html"}
{{define "body"}}
<main class="front">
<h1>{{.Title}}</h1>
<form><input name="q" value="{{.Words}}" aria-label="Words"> <button>Search</button></form>
{{range .Found}}
<h2><a href="{{.URL}}">{{.Title}}</a></h2>
<p>{{.Snippet}}</p>
{{else}}
{{with .Words}}<p>There is nothing about {{.}}.</p>{{end}}
{{end}}
</main>
{{end}}

{{template "base.html" .}}
```

```go {file="main.go" at="below app.RegisterPageType(&models.Story"}
	app.RegisterPageType(&models.SearchPage{})
```

## Create a page

With GORM you can only read pages. `app.Pages()` creates them.

Every page is below another one. This story goes below the front page, so get that first:

```go
ctx := context.Background()
_, home, err := app.SiteRoot(ctx)
```

Then fill in your story. Its text is made of blocks, so you append them:

```go
story := &models.Story{
	BasePage: page.BasePage{Title: "The first ferry", Slug: "the-first-ferry"},
	Summary:  "It left at dawn.",
	Date:     time.Now(),
}
err = story.Body.Append(blocks.RichTextBlock{HTML: "<p>Fog lay on the water.</p>"})
```

Now create it:

```go
err = app.Pages().CreatePage(ctx, home, story)
```

The story is a draft now, so only the admin shows it. This puts it online:

```go
err = app.Pages().Publish(ctx, story)
```

> [!TIP]
> `app.Pages()` can also change, move and delete pages, or publish them later. Here is [everything it can do](https://pkg.go.dev/gotail.org/core/page#Store).

## Notice a change

A [signal](../reference/signals.md) runs a function of yours when a page goes online or somebody saves an author. Pages from your own code count as well. Only snippets and settings that you save with GORM don't: call your function yourself there.

## Test it

In a test your app starts as it does in `main.go`. That is quick, so every test can have an app of its own, with an empty database in memory:

```go {file="app_test.go"}
package main

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"gotail.org"
	"gotail.org/core/page"
	"gotail.org/core/snippet"

	"harbour/models"
)

func newApp(t *testing.T) *gotail.App {
	page.ResetPageTypes()
	snippet.ResetSnippets()
	memory := sqlite.Open("file:" + t.Name() + "?mode=memory&cache=shared")
	db, err := gorm.Open(memory, &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	app, err := gotail.New(gotail.Config{
		DB:        db,
		SecretKey: strings.Repeat("test", 10),
		MediaDir:  t.TempDir(),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		app.Close()
		pool, _ := db.DB()
		pool.Close()
	})
	app.RegisterPageType(&models.HomePage{})
	app.RegisterPageType(&models.Story{})
	app.RegisterSnippet(&models.Author{})
	app.Setup()
	return app
}

func TestAStoryIsOnline(t *testing.T) {
	app, ctx := newApp(t), t.Context()
	_, home, err := app.SiteRoot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	story := &models.Story{}
	story.Title, story.Slug = "The first ferry", "the-first-ferry"
	if err := app.Pages().CreatePage(ctx, home, story); err != nil {
		t.Fatal(err)
	}
	if err := app.Pages().Publish(ctx, story); err != nil {
		t.Fatal(err)
	}

	answer := httptest.NewRecorder()
	visit := httptest.NewRequest("GET", "/the-first-ferry", nil)
	app.Handler().ServeHTTP(answer, visit)
	if !strings.Contains(answer.Body.String(), "The first ferry") {
		t.Errorf("%d: %s", answer.Code, answer.Body)
	}
}
```

What your templates need from `main.go` has to be in the test as well. For the function `hours`, that is `TemplateFuncs` in this `Config`, and below it `app.RegisterSetting(&models.OpeningHours{})`, because the function reads that table.

A program can have only one app at a time, so leave out `t.Parallel()`. The first two lines of `newApp` forget the types of the test before. `setting.ResetSettings()` and `hooks.Reset()` do the same for settings and signals.
