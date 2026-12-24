---
title: Your content in Go
description: Read it, serve it to an app, and create pages from your own code.
weight: 5
also: api json rest headless import migration script react vue mobile
thing: block
things: [braces, frame, pencil, stamp]
---

Your page types, snippets and settings are GORM models. Whatever you know about GORM works with them, in your own routes, jobs and services.

## Read it

`app.DB()` is the database. In a method that has a request, it is `request.DB()`.

```go
var stories []models.Story
err := app.DB().Where("live").Order("date DESC").Limit(20).Find(&stories).Error
```

Each story has all of its fields, its address in `story.URL()`, and the pictures and blocks that a template would have.

## Serve it to an app

Routes of your own go to `app.Mux()`. This one is for the app of The Harbour Post:

```go {file="api.go"}
package main

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/gotailhq/gotail"

	"harbour/models"
)

type storyInApp struct {
	Title   string    `json:"title"`
	Summary string    `json:"summary"`
	Date    time.Time `json:"date"`
	Address string    `json:"address"`
}

func registerAPI(app *gotail.App) {
	app.Mux().HandleFunc("GET /api/stories", func(w http.ResponseWriter, r *http.Request) {
		var stories []models.Story
		if err := app.DB().Where("live").Order("date DESC").Limit(20).Find(&stories).Error; err != nil {
			http.Error(w, "Please try again later.", http.StatusInternalServerError)
			return
		}
		answer := []storyInApp{}
		for _, s := range stories {
			answer = append(answer, storyInApp{s.Title, s.Summary, s.Date, s.AbsoluteURL()})
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(answer)
	})
}
```

```go {file="main.go" at="above // Setup creates"}
	registerAPI(app)

```

A route has no page, but it can have a [request](request.md#what-the-request-knows) as well: `gotail.RequestOf(r)` says who is signed in, and on which site.

## Create a page

A page has a place in the tree, a history and drafts, so GORM only reads it. `app.Pages()` does the rest. This is how old stories could come from somewhere else:

```go {file="import.go"}
package main

import (
	"context"
	"time"

	"github.com/gotailhq/gotail"

	"harbour/models"
)

func importStory(app *gotail.App, title, slug, summary string, date time.Time) error {
	ctx := context.Background()
	_, home, err := app.SiteRoot(ctx)
	if err != nil {
		return err
	}
	story := &models.Story{Summary: summary, Date: date}
	story.Title, story.Slug = title, slug
	if err := app.Pages().CreatePage(ctx, home, story); err != nil {
		return err
	}
	return app.Pages().Publish(ctx, story)
}
```

Call it after `app.Setup()`. Without `Publish` the story is a draft, and somebody can look at it first.

Snippets and settings have no such rules, so there you use GORM for everything. After a change from your own code, `app.ReloadSite()` shows it to visitors at once. Otherwise it takes up to a minute.

## Notice a change

When a page is published or a snippet is saved, a [signal](../reference/signals.md) runs a function of yours, no matter where the change came from.
