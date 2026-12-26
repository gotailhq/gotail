---
title: Blocks of your own
description: When a form with fields is not enough, write a block in Go.
meta:
  title: Write your own StreamField block in Go
  description: Write a block for the page editor as a Go type, when a few fields are not enough. This guide builds a countdown and a list of the newest stories.
weight: 2
also: rename migrate migration change type old content
thing: block
things: [braces, clipboard, block, paint, magnifier, label]
---

Most blocks are a few fields and a template, and for those a [struct block](../reference/blocks.md#struct) is all you need. When a block has to think, for example count the days until the harbour festival, you write it in Go.

## Write the type

A block is a Go type with four methods. Its fields are what an editor fills in.

```go {file="models/countdown.go"}
package models

import (
	"context"
	"errors"
	"fmt"
	"html/template"
	"time"

	"gotail.org/core/streamfield"
)

type Countdown struct {
	Event string `json:"event"`
	Day   string `json:"day"`
}

func (Countdown) Type() string { return "countdown" }

func (Countdown) Meta() streamfield.BlockMeta {
	return streamfield.BlockMeta{Label: "Countdown", Description: "The days until something happens"}
}

func (c Countdown) Validate() error {
	if _, err := time.Parse(time.DateOnly, c.Day); err != nil {
		return errors.New("the day is missing")
	}
	return nil
}

func (c Countdown) RenderPublic(ctx context.Context) (template.HTML, error) {
	text := fmt.Sprintf("Days until %s: %d", c.Event, c.DaysLeft())
	return template.HTML("<p>" + template.HTMLEscapeString(text) + "</p>"), nil
}

func (c Countdown) DaysLeft() int {
	day, _ := time.Parse(time.DateOnly, c.Day)
	year, month, date := time.Now().Date()
	today := time.Date(year, month, date, 0, 0, 0, 0, time.UTC)
	return max(0, int(day.Sub(today).Hours()/24))
}
```

`Type` is the name that is stored with your content. `Validate` refuses what makes no sense, and the editor reads the error. `RenderPublic` returns HTML, so everything that somebody typed has to be escaped.

## Give it a form

One more method tells the admin which fields to show:

```go {file="models/countdown.go" at="at the end"}
func (Countdown) Describe() streamfield.BlockView {
	return streamfield.BlockView{Kind: "struct", Fields: []streamfield.BlockField{
		{Name: "event", Label: "What happens", Kind: "text"},
		{Name: "day", Label: "On which day", Kind: "date"},
	}}
}
```

A field can be `text`, `textarea`, `number`, `checkbox`, `date`, `time`, `datetime`, `email` or `url`. Without `Describe` the editor gets a box for JSON, which is fine for yourself and for nobody else. For something completely different, a map for example, [a script](../reference/admin-scripts.md#registerblockeditor) can draw the editor.

## Offer it

Register the block once, and add it to the list in `StoryBody`:

```go {file="models/countdown.go" at="at the end"}
func init() { streamfield.RegisterBlock(Countdown{}) }
```

```go {file="models/blocks.go" at="below factBox,"}
		Countdown{},
```

## Change its look

Like every block it can have a template. There `{{.}}` is your type, with its fields and its methods:

```go-html-template {file="templates/blocks/countdown.html"}
<aside class="facts">
<h2>{{.Event}}</h2>
<p>Days to go: {{.DaysLeft}}</p>
</aside>
```

## Let it look around

A block can have a [GetContext](request.md) just like a page. This one lists the newest stories, on whatever page an editor puts it:

```go {file="models/newest.go"}
package models

import (
	"context"
	"errors"
	"html/template"

	"gotail.org"
	"gotail.org/core/streamfield"
)

type NewestStories struct {
	Count int `json:"count"`
}

func (NewestStories) Type() string { return "newest_stories" }

func (n NewestStories) Validate() error {
	if n.Count < 1 || n.Count > 20 {
		return errors.New("choose a number from 1 to 20")
	}
	return nil
}

func (NewestStories) Meta() streamfield.BlockMeta {
	return streamfield.BlockMeta{Label: "Newest stories", Description: "A list that fills itself"}
}

func (NewestStories) Describe() streamfield.BlockView {
	return streamfield.BlockView{Kind: "struct", Fields: []streamfield.BlockField{
		{Name: "count", Label: "How many", Kind: "number"},
	}}
}

func (n NewestStories) GetContext(request *gotail.Request) (any, error) {
	var stories []Story
	newest := request.DB().Scopes(request.Site().Pages).Where("live").Order("date DESC")
	err := newest.Limit(n.Count).Find(&stories).Error
	return stories, err
}

func (NewestStories) RenderPublic(context.Context) (template.HTML, error) {
	return "", nil
}

func init() { streamfield.RegisterBlock(NewestStories{}) }
```

```go {file="models/blocks.go" at="below factBox,"}
		NewestStories{},
```

```go-html-template {file="templates/blocks/newest_stories.html"}
<ul>
{{range .}}<li><a href="{{.URL}}">{{.Title}}</a></li>{{end}}
</ul>
```

`RenderPublic` is empty, because this block always has its template. `Scopes(request.Site().Pages)` keeps to the pages of the site it is on, which matters as soon as there are [several](sites.md).

> [!NOTE]
> GoTail keeps a finished page for up to a minute before it renders it again. For a countdown in days that is fine. A block that counts seconds needs a script.

## Change a block that is in use

The name of a block is stored with every page that has one. Under another name, your site leaves the old ones out, and the log says on which page. The admin shows them as unknown and refuses to save the page. Nothing is lost: with the old name back, they are there again.

To rename a block for good, give the field a type of its own, which reads the old name as the new one:

```go {file="models/renamed.go"}
package models

import "gotail.org/core/streamfield"

// RenamedBody is the body of a story whose fact_box was called facts before.
type RenamedBody struct {
	streamfield.Schema[StoryBody]
}

func (b *RenamedBody) Scan(stored any) error {
	err := b.Schema.Scan(stored)
	b.rename()
	return err
}

func (b *RenamedBody) UnmarshalJSON(data []byte) error {
	err := b.Schema.UnmarshalJSON(data)
	b.rename()
	return err
}

func (b *RenamedBody) rename() {
	for i, block := range b.Items {
		if block.Type == "facts" {
			b.Items[i].Type = "fact_box"
		}
	}
}
```

In `Story`, the line is now ``Body RenamedBody `json:"body"` ``, and everything else stays as it is. Drafts, old versions, pages that go online later and those in the trash bin are read in the same way. What somebody saves is stored under the new name.

`block.Value` is the JSON of the block, so this is also the place for a block that has other fields now, or that becomes two. It runs whenever a page is read, also for blocks that are new already, so leave those alone. Blocks inside of others are in the value of the outer one.
