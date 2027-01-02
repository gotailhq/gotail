---
title: Blocks
description: Every block that comes with GoTail, and what its template gets.
meta:
  title: All StreamField blocks and their templates
  description: "Look up every block that comes with GoTail: texts, numbers, dates, pictures, videos and pages, and what each template gets. Or write your own."
layout: reference
weight: 4
thing: block
things: [paper, switch, frame, signpost, block, puzzle]
find:
  label: Find a block
  like: quote, number, video
---

Every block that comes with GoTail, and what its template gets. A template is a file with the name of the block, such as `templates/blocks/block_quote.html`, and it is never required: each block has plain HTML of its own.

For anything else, such as a menu, a number from 1 to 5 or an author, you write [a struct](#struct).

## Text

### rich_text

`blocks.RichTextBlock{}`

Text with headings, lists, links and pictures. `{{.}}` is its HTML.

![A headline and a text, with the toolbar above them.](pictures/blocks/rich_text.webp)

### char

`blocks.CharBlock{MaxLength: 80}`

A line of text, by default of 200 characters at most. `{{.}}` is the text.

![A box of one line.](pictures/blocks/char.webp)

### text

`blocks.TextBlock{}`

A text of several lines, without any formatting. `{{.}}` is the text.

![A box of several lines.](pictures/blocks/text.webp)

### block_quote

`blocks.BlockQuoteBlock{}`

A quote and who said it: `{{.Content}}` and `{{.Citation}}`.

![A box for the quote, and a line for who said it.](pictures/blocks/block_quote.webp)

### raw_html

`blocks.RawHTMLBlock{}`

HTML that an editor writes. Only plain HTML is kept: texts, lists, tables, links, pictures, and boxes with a class. Scripts, frames, styles and forms are taken out before anybody sees them. For a video there is `embed`. `{{.}}` is what remains.

![A small table, written in HTML.](pictures/blocks/raw_html.webp)

## Values

### integer, float, decimal

`blocks.IntegerBlock{}`

A number. `decimal` keeps every digit as it was typed. `{{.}}` is the number. A `float` from a million on is `1.5e+06` there, and `{{printf "%.2f" .}}` writes it out. An empty one shows nothing, and in a template of yours it is 0, or an empty text for `decimal`.

![Three blocks for numbers: 14, 2.5 and 4.50.](pictures/blocks/numbers.webp)

### boolean

`blocks.BooleanBlock{}`

A switch: `{{if .}}`.

![A switch that says yes.](pictures/blocks/boolean.webp)

### date, time, datetime

`blocks.DateBlock{}`

A day, a time of day, or both. `{{.}}` is what the editor chose, such as `2026-10-30`, and `{{.Format "2 January 2006"}}` prints it your way. An empty one prints nothing and is false in an `{{if}}`. `{{.Time}}` is the `time.Time`.

![Three blocks: for a day, for a time of day, and for both.](pictures/blocks/dates.webp)

### email, url

`blocks.EmailBlock{}`

An address that is checked. `{{.}}` is the text.

![A block with an email address and one with a web address.](pictures/blocks/addresses.webp)

## Pictures and media

### image_chooser

`blocks.ImageChooserBlock{}`

A picture from the library. `{{.}}` is a `media.ImageRef`: `{{.HTML "width-1200"}}`, `{{.URL "width-600"}}`, `{{.Get.AltText}}`. Without a template of yours it is 1600 pixels wide at most. It takes PNG, JPEG, GIF and WebP. For an SVG, write a struct and [ask for it](fields-and-tags.md#formats).

![The chosen picture, small, with its name and a button to change it.](pictures/blocks/image_chooser.webp)

### document_chooser

`blocks.DocumentChooserBlock{}`

A document from the library: `{{.HTML}}` is a link to it, `{{.Get.Title}}` its title.

![The chosen document with its size and a button to change it.](pictures/blocks/document_chooser.webp)

### embed

`blocks.EmbedBlock{}`

A video by its address. `{{.Player}}` is the address for a player, for YouTube and Vimeo, and `{{.URL}}` what the editor entered.

![The address of a video.](pictures/blocks/embed.webp)

## References

### page_chooser

`blocks.PageChooserBlock{}`

A published page of your site. `{{.}}` is that page: `{{.URL}}` and `{{.Title}}` are always there. When it goes offline, nothing is shown. For a field that only your stories have, such as `{{.Summary}}`, write a struct with a `page.Ref[Story]`.

![The chosen page with its address and a button to change it.](pictures/blocks/page_chooser.webp)

## Blocks out of blocks

### struct

`FactBox{}`

Several fields in one block. You write it as a struct, like the [fact box of the tutorial](../tutorial/blocks/index.md#say-which-blocks-there-are), and `{{.}}` is that struct: `{{.Title}}`. Editors see it under its name: `fact_box` is “Fact box”.

![A title, a text and a switch in one block.](pictures/blocks/struct.webp)

A field can be of any type [that a page can have](fields-and-tags.md), with the same tags. This block has an author, a menu, a number with limits, a logo that may be an SVG, and a text with only two buttons:

```go
type Review struct {
	Author snippet.Ref[Author]
	Kind   Kind              // a text with a method Choices
	Stars  int               `gotail:"min=1,max=5"`
	Logo   *media.ImageRef   `gotail:"formats=svg|png"`
	Text   richtext.RichText `gotail:"features=bold|link"`
}

func (Review) Type() string         { return "review" }
func (Review) TemplatePath() string { return "templates/blocks/review.html" }
```

For anything else, such as a video, a field can be a block itself: `Video *blocks.EmbedBlock`, and in the template `{{with .Video}}{{.Player}}{{end}}`.

A value in the list of blocks is what a new block starts with. With `FactBox{Important: true}` its switch is on.

If a text has to look a certain way, such as the number of a ship, [check it in Go](../guides/blocks.md#say-what-is-wrong).

### stream

`Side streamfield.Schema[SideBlocks]`

A list of blocks inside a block. It is a field of your struct, and `{{.Side.HTML}}` shows it. `SideBlocks` says which blocks there can be, as `StoryBody` does for a page.

![Two blocks inside a block, and a button to add another.](pictures/blocks/stream.webp)

## One of your own

### Block

`streamfield.Block`

Any Go type with a method `Type() string` can be a block. The guide [Blocks of your own](../guides/blocks.md) shows what else it can have.
