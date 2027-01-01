---
title: Blocks
description: Every block that comes with GoTail, and what its template gets.
meta:
  title: All StreamField blocks and their templates
  description: "Look up every block that comes with GoTail: texts, numbers, dates, choices, pictures, videos, pages and snippets, and what each template gets."
layout: reference
weight: 4
thing: block
things: [paper, switch, frame, signpost, block, puzzle]
find:
  label: Find a block
  like: quote, number, video
---

Every block that comes with GoTail, and what its template gets. A template is a file with the name of the block, such as `templates/blocks/block_quote.html`, and it is never required: each block has plain HTML of its own.

Editors see a block that you register under the name that you give it: `fact_box` is “Fact box”.

A function such as `blocks.RegisterChoiceBlock` makes a block that has no type of its own in Go. Your code finds it by its name, `block.Type()`, and `streamfield.Encode(block)` gives you its value.

## Text

### rich_text

`blocks.RichTextBlock{}`

Text with headings, lists, links and pictures. `{{.}}` is its HTML. For fewer features: `blocks.RegisterRichTextBlock("rich_text.short", richtext.Only("bold", "link"))`.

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

A number. With limits: `blocks.RegisterNumberBlock("stars", blocks.NumberInt, blocks.NumberParams{Min: blocks.F64(1), Max: blocks.F64(5)})`. `decimal` keeps every digit as it was typed. `{{.}}` is the number. A `float` from a million on is `1.5e+06` there, and `{{printf "%.2f" .}}` writes it out. An empty one shows nothing, and in a template of yours it is 0, or an empty text for `decimal`.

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

### regex

`blocks.RegisterRegexBlock("ship_number", "[A-Z]{2}-[0-9]{4}", "two letters and four digits, such as HP-1961")`

A text that has to match a pattern as a whole. The last argument tells the editor how. `{{.}}` is the text.

![A block for the number of a ship.](pictures/blocks/regex.webp)

### choices

`blocks.RegisterChoiceBlock("align", blocks.ChoiceOption{Value: "left", Label: "On the left"}, ...)`

One of several: `{{.Value}}` and `{{.Label}}`. Ask with `{{if .Value}}` whether anything was chosen. With `RegisterMultipleChoiceBlock` it may be more than one, and `{{range .}}` goes through them.

![The open list with three choices.](pictures/blocks/choices.webp)

## Pictures and media

### image_chooser

`blocks.ImageChooserBlock{}`

A picture from the library. `{{.}}` is a `media.ImageRef`: `{{.HTML "width-1200"}}`, `{{.URL "width-600"}}`, `{{.Get.AltText}}`. Without a template of yours it is 1600 pixels wide at most. It takes PNG, JPEG, GIF and WebP. For an SVG, or for fewer formats: `blocks.RegisterImageChooser("logo", "svg", "png")`.

![The chosen picture, small, with its name and a button to change it.](pictures/blocks/image_chooser.webp)

### document_chooser

`blocks.DocumentChooserBlock{}`

A document from the library: `{{.HTML}}` is a link to it, `{{.Get.Title}}` its title. Only some formats: `blocks.RegisterDocumentChooser("price_list", "pdf")`.

![The chosen document with its size and a button to change it.](pictures/blocks/document_chooser.webp)

### embed

`blocks.EmbedBlock{}`

A video by its address. `{{.Player}}` is the address for a player, for YouTube and Vimeo, and `{{.URL}}` what the editor entered.

![The address of a video.](pictures/blocks/embed.webp)

## References

### page_chooser

`blocks.PageChooserBlock{}`

A published page of your site. `{{.}}` is that page: `{{.URL}}` and `{{.Title}}` are always there. When it goes offline, nothing is shown. For a field that only some types have, such as `{{.Summary}}`, let the editor choose from those types: `blocks.RegisterPageChooser("related_story", &models.Story{})`.

![The chosen page with its address and a button to change it.](pictures/blocks/page_chooser.webp)

### snippets

`blocks.RegisterSnippetChooser("byline", &models.Author{})`

One entry of a snippet type of yours. `{{.}}` is that entry: `{{.Name}}`.

The entry can show others in its own blocks, up to five inside each other. No entry is shown inside itself.

![The chosen author and a button to change it.](pictures/blocks/snippets.webp)

## Blocks out of blocks

### struct

`FactBox{}`

Several fields in one block. You write it as a struct, like the [fact box of the tutorial](../tutorial/blocks/index.md#say-which-blocks-there-are), and `{{.}}` is that struct: `{{.Title}}`.

![A title, a text and a switch in one block.](pictures/blocks/struct.webp)

A field can be of any type [that a page can have](fields-and-tags.md), with the same tags. For anything else, such as a video, it can be a block itself: `Video *blocks.EmbedBlock`, and in the template `{{with .Video}}{{.Player}}{{end}}`.

A value in the list of blocks is what a new block starts with. With `FactBox{Important: true}` its switch is on.

### stream

`blocks.RegisterStreamBlock("column", blocks.RichTextBlock{}, blocks.ImageChooserBlock{})`

A list of blocks inside a block. `{{.}}` is the HTML of all of them. In a struct it is a field such as `Side streamfield.Schema[SideBlocks]`, and `{{.Side.HTML}}` shows it.

![Two blocks inside a block, and a button to add another.](pictures/blocks/stream.webp)

## One of your own

### Block

`streamfield.Block`

Any Go type with a method `Type() string` can be a block. The guide [Blocks of your own](../guides/blocks.md) shows what else it can have.
