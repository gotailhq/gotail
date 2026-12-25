---
title: Your content in Go
description: Read it, search it, and create pages from your own code.
meta:
  title: Query and import content with Go and GORM
  description: Pages, snippets and settings are GORM models. Query them in your own code, give visitors a search page, and import old stories as new pages.
weight: 5
also: import migration script job cron settings setting opening hours search page full text find query gorm models
thing: braces
things: [book, switch, magnifier, paper, bell]
---

Your page types, snippets and settings are GORM models. Whatever you know about GORM works with them, in your own routes, jobs and services.

## Read it

`app.DB()` is the database. In a method that has a request, it is `request.DB()`.

```go
var stories []models.Story
err := app.DB().Where("live").Order("date DESC").Limit(20).Find(&stories).Error
```

Each story has all of its fields, its address in `story.URL()`, and the pictures and blocks that a template would have.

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

Once a page is online, `SavePage` keeps what you change as its draft. `Publish` puts that on the site, and `DiscardDraft` goes back to what visitors see.

`DeletePage` puts a page into the trash bin, as the admin does, and with `true` everything below it as well:

```go
err := app.Pages().DeletePage(ctx, story.GetBasePage(), true)
```

`app.Media().Delete` and `app.Media().DeleteDocument` do the same for a picture and a document. What you delete with GORM is gone at once.

Snippets and settings have no such rules, so there you use GORM for everything. Afterwards, `app.ReloadSite()` shows the change to visitors at once, otherwise it takes up to a minute. And `app.Search().IndexSnippet(ctx, "authors", author.ID)` lets the search find an author that is new.

## Notice a change

A [signal](../reference/signals.md) runs a function of yours when a page goes online or somebody saves an author. Pages from your own code count as well. Only snippets and settings that you save with GORM don't: call your function yourself there.
