---
title: Blocks for longer stories
description: Text, pictures, quotes and boxes, in any order the editor likes.
meta:
  title: "StreamField in Go: stories made of blocks"
  description: Let editors put a story together from text, pictures, quotes and a fact box of your own, in any order. A template decides how each block looks.
weight: 3
also: streamfield page builder layout
thing: block
things: [block, puzzle, paint, paper]
---

A long story is more than text: there is a picture in the middle, a quote, a box with facts. In this chapter the body of a story becomes a list of blocks that an editor adds, drags and removes.

## Say which blocks there are

A new file lists what a story may be made of. Three of the blocks come with GoTail, the fourth is your own.

```go {file="models/blocks.go"}
package models

import (
	"gotail.org/core/streamfield"
	"gotail.org/core/streamfield/blocks"
)

type StoryBody struct{}

func (StoryBody) Blocks() []streamfield.Block {
	return []streamfield.Block{
		blocks.RichTextBlock{},
		blocks.ImageChooserBlock{},
		blocks.BlockQuoteBlock{},
		FactBox{},
	}
}

type FactBox struct {
	Title     string
	Text      string `gorm:"type:text"`
	Important bool
}

func (FactBox) Type() string { return "fact_box" }

func (FactBox) TemplatePath() string {
	return "templates/blocks/fact_box.html"
}
```

You write a block like a page: its fields are its form, and `TemplatePath` says how it looks. What `Type` returns is stored with every story, so choose a name that you want to keep.

## Use them in the story

In `models/story.go` the body gets another type:

```go {file="models/story.go" at="in place of type Story struct"}
type Story struct {
	page.BasePage

	Summary  string                        `json:"summary"`
	Cover    media.ImageRef                `json:"cover"`
	Date     time.Time                     `json:"date" gotail:"date" gorm:"index"`
	Featured bool                          `json:"featured"`
	Body     streamfield.Schema[StoryBody] `json:"body"`
}
```

And the import changes with it:

```go {file="models/story.go" at="in place of core/richtext"}
	"gotail.org/core/streamfield"
```

Start the program again and open your first story: in **Pages**, the small link beside your front page leads to what is below it. Nothing is lost: the text you wrote is the first block now.

## Give a block a face

Your template needs no change. `{{.Body.HTML}}` prints every block, one after the other.

Only the fact box still needs the template that you have named:

```go-html-template {file="templates/blocks/fact_box.html"}
<aside class="facts{{if .Important}} facts--loud{{end}}">
<h2>{{.Title}}</h2>
<p>{{.Text}}</p>
</aside>
```

The blocks of GoTail have plain HTML of their own. To change it, make a file in `templates/blocks` with the name of the block. This is the quote, `block_quote`:

```go-html-template {file="templates/blocks/block_quote.html"}
<blockquote>
{{.Content}}
{{with .Citation}}<cite>{{.}}</cite>{{end}}
</blockquote>
```

## Write a longer story

Press **Add block** below the body and choose **Quote**. The **Fact box** goes between the two: move the mouse there, and press the plus.

![The kinds of blocks, open between the text and the quote.](blocks.webp)

On a phone the menu of a block has **Add above** and **Add below**. To move a block, drag it by the dots in front of its name.

Then publish, and look at the story:

![The story on the site, with a quote and a box of facts.](site-blocks.webp)

Which blocks there are, and what their templates get, is in the [list of all blocks](../../reference/blocks.md). A block can also count, or look something up: that is in [Blocks of your own](../../guides/blocks.md).

## What you have now

Stories that can be as simple or as rich as they need to be, while every quote on the site looks the same.
