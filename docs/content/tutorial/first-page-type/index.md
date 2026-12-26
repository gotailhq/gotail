---
title: Your first page type
description: Describe what a story is, and GoTail gives you a form for it.
meta:
  title: From a Go struct to an admin form
  description: Describe a story as a Go struct, get a form for it in the admin, show it with an HTML template, and publish the first story on your site.
weight: 2
also: model schema struct content type
thing: braces
things: [braces, bubble, browser, pencil]
---

In this chapter you describe what a story is, and GoTail gives you a form for it. At the end, your first story is on the site.

## Describe a story

Make a file `models/story.go`. The struct says which fields a story has.

```go {file="models/story.go"}
package models

import (
	"time"

	"gotail.org/core/media"
	"gotail.org/core/page"
	"gotail.org/core/richtext"
)

type Story struct {
	page.BasePage `gorm:"embedded"`

	Summary  string            `json:"summary"`
	Cover    media.ImageRef    `json:"cover"`
	Date     time.Time         `json:"date" gotail:"date"`
	Featured bool              `json:"featured"`
	Body     richtext.RichText `json:"body"`
}
```

`page.BasePage` makes it a page: it has a title, an address, a draft and a history. Every other line is a field of your own, and all of them have to be filled in before a story goes online. What else a field can be, and how one becomes optional, is in [Fields and struct tags](../../reference/fields-and-tags.md).

## Tell GoTail about it

Four small methods in the same file:

```go {file="models/story.go" at="at the end"}
func (Story) ContentType() string          { return "models.Story" }
func (Story) TemplatePath() string         { return "templates/story.html" }
func (Story) AllowedParentTypes() []string { return nil }
func (Story) AllowedChildTypes() []string  { return nil }
```

The first is the name under which stories are stored, the second is their HTML. The other two say what a story may stand below in the page tree, and what may stand below a story: `nil` means anything, and `[]string{"models.HomePage"}` would mean only the front page.

Then one line in `main.go`, beside the one that is there already:

```go {file="main.go" at="below app.RegisterPageType(&models.HomePage{})"}
	app.RegisterPageType(&models.Story{})
```

## Give it a face

`templates/story.html` is plain HTML. What stands in double braces comes from the struct.

```go-html-template {file="templates/story.html"}
{{define "body"}}
<article class="story">
{{.Cover.HTML}}
<h1>{{.Title}}</h1>
<p class="lead">{{.Summary}}</p>
<p class="by">{{.Date.Format "2 January 2006"}}</p>
<div class="text">{{.Body.HTML}}</div>
</article>
{{end}}

{{template "base.html" .}}
```

## Write the first one

Stop the program with Ctrl+C, run `go run .` again, and open the admin. In **Pages**, press **New page**, choose **Story** as its type and give it a title. The next screen has exactly the fields of your struct.

![The form for a story in the admin: title, summary, cover, date, featured and body.](admin-story.webp)

> [!NOTE]
> **Don't have an image to use?** Take ours, and your story will look just like the one below.
>
> [harbour-at-dawn.jpg](harbour-at-dawn.jpg)

Fill it in, and press **Preview** to see the page beside it while you write. Then choose **Publish** in the menu beside **Save draft**, and open it on the site.

![The finished story on the site of The Harbour Post.](site-story.webp)

> [!TIP]
> **Changed the struct? Just start again.** GoTail adds the new column to the table by itself. Once there is content, see [Change things later](../../guides/changes.md).

## What you have now

A kind of page that is yours, a form for it, and a story that everybody can read.
