---
title: Authors, written once
description: Ada writes twenty stories, but her portrait is uploaded only once.
meta:
  title: "Snippets: reusable content, written only once"
  description: A snippet is written once and used on many pages. Make one for authors, with a name and a portrait, and editors choose it for every story.
weight: 4
also: snippets reusable category tags relation reference
thing: badge
things: [braces, clipboard, browser, badge]
---

Every story needs an author, with a portrait and a line about them. Nobody wants to type that twenty times. In this chapter you make it a snippet: something small that is written once and used in many places.

## Describe an author

```go {file="models/author.go"}
package models

import (
	"gorm.io/gorm"

	"gotail.org/core/media"
)

type Author struct {
	ID       uint            `gorm:"primarykey"`
	Name     string          `json:"name"`
	Bio      *string         `json:"bio"`
	Portrait *media.ImageRef `json:"portrait"`

	DeletedAt gorm.DeletedAt `json:"-"`
}

func (Author) TableName() string   { return "authors" }
func (Author) DisplayName() string { return "Authors" }
```

`Bio` and `Portrait` are pointers, and that makes them optional. A name has to be there: a `string` has to be filled in, a `*string` may stay empty.

`DeletedAt` is not in the form. It gives your authors a trash bin: when somebody deletes one by mistake, you can [get them back](../review/index.md#get-something-back). Without this line they would be gone right away.

One line in `main.go` tells GoTail about it:

```go {file="main.go" at="below app.RegisterPageType(&models.Story{})"}
	app.RegisterSnippet(&models.Author{})
```

## Choose one in a story

A story refers to its author with one more field, `Author`. It is no pointer, so from now on every story needs one:

```go {file="models/story.go" at="in place of type Story struct"}
type Story struct {
	page.BasePage

	Summary  string                        `json:"summary"`
	Author   snippet.Ref[Author]           `json:"author"`
	Cover    media.ImageRef                `json:"cover"`
	Date     time.Time                     `json:"date" gotail:"date" gorm:"index"`
	Featured bool                          `json:"featured"`
	Body     streamfield.Schema[StoryBody] `json:"body"`
}
```

It needs one more import:

```go {file="models/story.go" at="above core/streamfield"}
	"gotail.org/core/snippet"
```

## Show the author

`.Author.Get` is the author of the story, with all of the fields:

```go-html-template {file="templates/story.html" at="below class=\"lead\""}
{{if .Author}}{{with .Author.Get}}
<div class="author">
{{.Portrait.HTML "fill-128x128"}}
<p><strong>{{.Name}}</strong>{{with .Bio}}<br>{{.}}{{end}}</p>
</div>
{{end}}{{end}}
```

What `"fill-128x128"` does is the subject of the next chapter.

## Write an author

Start the program again. In the admin there is a new entry in **Snippets**: Authors. Add Ada Marsh, who knows every ship in the harbour by its horn. Then open your story, choose her, and publish.

> [!NOTE]
> **Need a portrait?** This is Ada.
>
> [portrait-of-ada.jpg](portrait-of-ada.jpg)

![The form for an author: a name, a line about her, and a portrait.](author.webp)

When Ada gets a new portrait, you change it in one place, and all her stories have it. Below the form, **Used on** lists them.

![The author with her portrait below the title of the story.](site-author.webp)

## What you have now

People who write stories, and stories that know who wrote them. Categories, events and opening hours are made the same way. What else a snippet can have, such as filters above its list, is in the guide [Snippets](../../guides/snippets/index.md).
