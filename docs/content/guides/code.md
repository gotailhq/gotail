---
title: Your content in Go
description: Read it, search it, and create pages from your own code.
meta:
  title: Query and import content with Go and GORM
  description: Pages, snippets and settings are GORM models. Query them in your own code, give visitors a search page, and import old stories as new pages.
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

A page has a place in the tree and may have a draft, so GORM only reads it. `app.Pages()` does the rest. This is how old stories could come from somewhere else:

```go {file="import.go"}
package main

import (
	"context"
	"errors"
	"time"

	"gotail.org"
	"gotail.org/core/page"
	"gotail.org/core/streamfield/blocks"

	"harbour/models"
)

type oldStory struct {
	Title, Slug, Summary, HTML string
	Date                       time.Time
}

func importStory(app *gotail.App, old oldStory) error {
	ctx := context.Background()
	_, home, err := app.SiteRoot(ctx)
	if err != nil {
		return err
	}
	story := &models.Story{Summary: old.Summary, Date: old.Date}
	story.Title, story.Slug = old.Title, old.Slug
	if err := story.Body.Append(blocks.RichTextBlock{HTML: old.HTML}); err != nil {
		return err
	}
	err = app.Pages().CreatePage(ctx, home, story)
	if errors.Is(err, page.ErrSlugTaken) {
		return nil // it is here already
	}
	if err != nil {
		return err
	}
	return app.Pages().Publish(ctx, story)
}
```

Call it after `app.Setup()`. A story that is here already stays as it is, so it does no harm when your program starts again. Without `Publish` the story is a draft, and somebody can look at it first. Its history begins with the first save in the admin.

To let it go online later, use `SchedulePublish` in place of `Publish`:

```go
monday := time.Date(2027, time.January, 4, 9, 0, 0, 0, time.Local)
err := app.Pages().SchedulePublish(ctx, story, monday, 0)
```

The last number is the ID of an account that may publish, for the history. It is `0` if there is none. `CancelSchedule` cancels the schedule, and so does a later `SavePage`, as an edit in the admin does.

A new page comes last in its section. `app.Pages().ReorderPage(ctx, story.GetBasePage(), 0)` puts it first.

A transaction saves several things together, or none of them. Inside of it, `page.NewStore(tx)` takes the place of `app.Pages()`:

```go
err := app.DB().Transaction(func(tx *gorm.DB) error {
	if err := tx.Create(author).Error; err != nil {
		return err
	}
	return page.NewStore(tx).CreatePage(ctx, home, story)
})
```

On SQLite, nobody else can save until it is over. For a transaction that only reads, `&sql.TxOptions{ReadOnly: true}` as the second argument avoids that.

If a transaction publishes a page, call `app.ReloadSite()` after it. Otherwise it may take a minute until visitors see the page in all lists.

Once a page is online, `SavePage` keeps what you change as its draft. `Publish` puts that on the site, and `DiscardDraft` goes back to what visitors see.

What GORM reads is the page as visitors see it. If somebody is writing a new version of it, `Publish` replaces that draft with your copy. So a job that corrects pages reads the draft first, and saves it again with the same correction:

```go {file="correct.go"}
package main

import (
	"context"
	"time"

	"gotail.org"

	"harbour/models"
)

func correctDate(app *gotail.App, story *models.Story, to time.Time) error {
	ctx := context.Background()
	draft, err := app.Pages().GetDraft(ctx, story.ID)
	if err != nil {
		return err
	}
	if story.Live {
		hasDraft := story.HasUnpublishedChanges
		story.Date = to
		if err := app.Pages().Publish(ctx, story); err != nil || !hasDraft {
			return err
		}
	}
	theirs := draft.(*models.Story)
	theirs.Date = to
	return app.Pages().SavePage(ctx, theirs)
}
```

A draft may be unfinished, and `Publish` does not ask for the rest. `theirs.Body.Validate()` tells you whether a block still needs something.

`DeletePage` puts a page into the trash bin, as the admin does, and with `true` everything below it as well:

```go
err := app.Pages().DeletePage(ctx, story.GetBasePage(), true)
```

`app.Media().Delete` and `app.Media().DeleteDocument` do the same for a picture and a document. What you delete with GORM is gone at once.

Snippets and settings have no such rules, so there you use GORM for everything. Afterwards, `app.ReloadSite()` shows the change to visitors at once, otherwise it takes up to a minute. And `app.Search().IndexSnippet(ctx, "authors", author.ID)` lets the search find an author that is new.

## Notice a change

A [signal](../reference/signals.md) runs a function of yours when a page goes online or somebody saves an author. Pages from your own code count as well. Only snippets and settings that you save with GORM don't: call your function yourself there.

## Test it

In a test your app starts as it does in `main.go`. That is quick, so every test can have an app of its own, with an empty database in memory:

```go {file="import_test.go"}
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

func TestAnOldStoryIsOnline(t *testing.T) {
	app := newApp(t)
	old := oldStory{Title: "The first ferry", Slug: "the-first-ferry"}
	if err := importStory(app, old); err != nil {
		t.Fatal(err)
	}
	answer := httptest.NewRecorder()
	visit := httptest.NewRequest("GET", "/the-first-ferry", nil)
	app.Handler().ServeHTTP(answer, visit)
	if !strings.Contains(answer.Body.String(), old.Title) {
		t.Errorf("%d: %s", answer.Code, answer.Body)
	}
}
```

What your templates need from `main.go` has to be in the test as well. For the function `hours`, that is `TemplateFuncs` in this `Config`, and below it `app.RegisterSetting(&models.OpeningHours{})`, because the function reads that table.

A program can have only one app at a time, so leave out `t.Parallel()`. The first two lines of `newApp` forget the types of the test before. `setting.ResetSettings()` and `hooks.Reset()` do the same for settings and signals.
