---
title: Fields and struct tags
description: Which Go type becomes which field in the admin, and the struct tags that change it.
meta:
  title: Go types and struct tags for form fields
  description: Which Go type becomes which field in the admin, from string to StreamField, and the struct tags that set labels, help texts, limits and sizes.
layout: reference
weight: 3
also: types required optional validation gallery tags relation many
thing: label
things: [pencil, switch, frame, label, cog, clipboard]
find:
  label: Find a type or a struct tag
  like: date, optional, picture
---

Which Go type becomes which field in the admin, and the struct tags that change it. This is the same for page types, [blocks](blocks.md#struct), snippets, settings, and your own account, image and document models.

**A field has to be filled in, and a pointer makes it optional:** a `media.ImageRef` has to be chosen, a `*media.ImageRef` may stay empty. The form marks what has to be there with a star. The draft of a page may be unfinished; publishing asks for what is missing.

In a template, an optional field that is empty prints nothing, whatever you ask of it. You compare it like any other field: `{{if eq .Tone "calm"}}`. A function or a method of yours gets an empty text for an empty one, and is not called at all for an empty number or date. In Go such a field is `nil`, so look before you use it.

## Text

### string

A line of text.

![A headline in a box of one line.](pictures/fields/string.webp)

### *string

A line of text that may stay empty. The same goes for a pointer to any other type here, unless its `gorm` tag says `not null`.

### A type with Choices

A menu from which an editor picks one value. List the values in a method `Choices`:

```go
type Section string

const (
	News  Section = "News"
	Sport Section = "Sport"
)

func (Section) Choices() []Section {
	return []Section{News, Sport}
}

type Story struct {
	page.BasePage
	Section Section  // has to be chosen
	Second  *Section // may stay empty
}
```

In a template: `{{.Section}}`, or `{{if eq .Section "Sport"}}` to compare it. To show other words than the value itself, give the type a `String()` method. Numbers work the same way: `type Stars int`. If you take a value out of the list, pages that have it keep it until an editor picks another.

![The open menu, with News and Sport in it.](pictures/fields/choices.webp)

For several values, make it a list: `Topics []Section`. An editor ticks as many as fit, or none. With `gotail:"min=1"` there has to be one, and `gotail:"min=1,max=3"` takes three at most.

![Three boxes, two of them ticked.](pictures/fields/several.webp)

In a template: `{{range .Topics}}{{.}} {{end}}`. In Go, `db.Where("topics", "News")` finds all stories with that topic.

This works in page types and blocks as it is. In a snippet, a setting or an account of yours, GORM needs a tag to store a list: `gorm:"json"`. Change it there with `Save`, or with `Updates` and a struct. With a map, or with `Update`, GORM forgets that tag.

### richtext.RichText

A text editor with headings, lists, links, pictures and tables. Editors can also drop a picture into the text, or paste a screenshot, and it is stored with the other images. In a template: `{{.Body.HTML}}`. Large pictures become smaller there, 1600 pixels wide at most.

![A text with the toolbar of the editor above it.](pictures/fields/richtext.webp)

## Numbers, switches, dates

### int, uint, float64

A number, of any size that Go has. What does not fit the type is refused. In a template, Go writes a `float64` from a million on as `1.5e+06`, so say how you want it: `{{printf "%.2f" .Price}}`.

![A number with a button for less and one for more.](pictures/fields/number.webp)

### bool

A switch. It is on or off, so it is never missing.

![A switch that is on.](pictures/fields/bool.webp)

### time.Time

A date and a time, in the time zone of the server. It may also stay empty when the column has a `default:`. What GORM sets by itself, with `autoCreateTime` or `autoUpdateTime`, is not in the form. With `gotail:"date"` it is only a day, with `gotail:"time"` only a time of day.

![A date and a time, with the calendar open.](pictures/fields/time.webp)

## Pictures and other content

### media.ImageRef

A picture from the library: a PNG, a JPEG, a GIF or a WebP, or [what you ask for](#formats). In a template: `{{.Cover.HTML}}`, in another size `{{.Cover.HTML "fill-800x450"}}`, only the address `{{.Cover.URL "width-1200"}}`, and the record itself `{{.Cover.Get.AltText}}`. In Go, `story.Cover.Rendition("width-1200")` has [the address, the size and the alt text](../guides/api.md#send-pictures-in-the-right-size). A crop keeps the [focal point](../tutorial/pictures/index.md#keep-what-matters-in-view) in view, which an editor sets on the page of the image. `{{.Cover.FocalPoint "width-1200"}}` says where it is in that size, such as `63% 40%`. That is for an `<img>` of your own with `object-position`. `.HTML` writes it into a `style` attribute, which a content security policy of yours has to allow: `style-src-attr 'unsafe-inline'`.

![The chosen picture, small, with its name and a button to change it.](pictures/fields/image.webp)

### media.DocumentRef

A document from the library. `{{.Menu.HTML}}` is a link to it, and `{{.Menu.Get.URL}}` only the address.

![The chosen document with its size and a button to change it.](pictures/fields/document.webp)

### snippet.Ref[Author]

One entry of a snippet type of yours. `{{.Author.Get.Name}}` prints one of its fields. `{{.Author.HTML}}` prints the whole entry, with the template that a method `TemplatePath() string` of `Author` names. There `{{.}}` is the entry. In Go, `db.Where("author", ada)` finds all stories by an author.

An entry can have blocks that show other entries, up to five inside each other. None is shown inside itself.

![The chosen author and a button to change it.](pictures/fields/snippet.webp)

### page.Ref[Story]

A link to another page of your site. An editor picks a published page of the type in brackets. `{{.Related.HTML}}` is a link with the title of that page. For a link of your own: `{{with .Related.Get}}<a href="{{.URL}}">{{.Title}}</a>{{end}}`. When the page goes offline or is deleted, nothing is shown.

![The chosen page with its address and a button to change it.](pictures/fields/page.webp)

For pages of any type, write `page.Ref[page.Any]`. For a few types, list them:

```go
type Linked struct{}

func (Linked) Pages() []page.PageInterface {
	return []page.PageInterface{
		&Story{}, &Contact{},
	}
}

type Home struct {
	page.BasePage
	Teaser *page.Ref[Linked]
}
```

### Lists of pictures, snippets or pages

Each of these can be a list. That gives you a gallery, a story with several authors, or links to related pages:

```go
type Story struct {
	page.BasePage
	Gallery []media.ImageRef `gotail:"max=12"`
	Authors []snippet.Ref[Author]
	Related []page.Ref[Story] `gotail:"max=3"`
}
```

An editor adds several at once and drags them into order. The list may stay empty, unless its tag says `min=1`.

![Three pictures side by side, and a button to add more.](pictures/fields/gallery.webp)

![Two authors, one below the other, with handles to drag them.](pictures/fields/rows.webp)

In a template, go through the list:

```go-html-template
{{range .Gallery}}
	{{.HTML "fill-400x300"}}
{{end}}
<p>By {{range .Authors}}{{.Get.Name}} {{end}}</p>
```

In Go, this finds all stories by one author:

```go
db.Where("authors", ada).Find(&stories)
```

`ada` is an `Author` from your database, or only its ID. With `[]Author{ada, bo}` you get the stories by any of them, and with `db.Not("authors", ada)` all others. `db.Where("authors", nil)` finds the stories without an author. Together with the rest of GORM, it can be as long as you like: `db.Where("authors", ada).Where("live").Order("date DESC").Limit(10)`.

To find stories by something that their authors have, give it a query. This finds all stories with an author from Odesa:

```go
db.Where("authors", db.Model(&Author{}).Where("town", "Odesa")).Find(&stories)
```

Lists work in snippets, settings, accounts, pictures and documents as well. There, they need the tag `gorm:"json"`, just like [a list of choices](#a-type-with-choices).

### gorm.DeletedAt

`DeletedAt gorm.DeletedAt`

This one is not in the form. It gives a type of snippets a trash bin: what somebody deletes goes there for [30 days](configuration.md#trashretentiondays), and [can come back](../guides/code.md#get-something-back). Without it, an entry is gone right away. Pages, pictures and documents have this field already.

### streamfield.Schema[StoryBody]

A list of blocks that editors put together. It may have none. In a template: `{{.Body.HTML}}`. Which blocks it offers is up to `StoryBody`; all of them are in [Blocks](blocks.md).

![Three blocks, two of them folded, and a button to add another.](pictures/fields/streamfield.webp)

### Any other type

A list or a struct of your own is not in the form, and saving leaves it as it is. GORM stores it with `gorm:"serializer:json"`.

The same goes for `RoomID *uint` when there is a `Room *Room` beside it, because an editor would only see a number. If editors should choose the room, make it a snippet, and write `RoomID *snippet.Ref[Room]`. If you do want the number in the form, name it in [EditFields](#editfields).

## Struct tags

A struct tag is the text in backticks behind a field. Several of them stand side by side, with a space in between:

```go
type Contact struct {
	Phone string `label:"Phone number" help:"With the country code."`
}
```

### label

`label:"Phone number"`

The name of the field in the admin.

Default: the Go name in words, so `PhoneNumber` is "Phone Number"

### help

`help:"With the country code."`

A line of help below the field.

![A phone number with a line of help below it.](pictures/fields/help.webp)

### json

`json:"phone_number"`

The name of the field in the admin's API. It is also a name you can use in `EditFields` and `Defaults`. No two fields may have the same.

### date, time

`gotail:"date"`

For a `time.Time`: only a day, or with `gotail:"time"` only a time of day.

![A field for a day, and one for a time of day.](pictures/fields/date-and-time.webp)

### min, max, step

`gotail:"min=1,max=5,step=0.5"`

The limits of a number. If they leave out 0, a new field is empty and has to be filled in. `step` is only for the arrows beside it.

For a list, `min` and `max` say how many values it can have: [choices](#a-type-with-choices), or [pictures, snippets or pages](#lists-of-pictures-snippets-or-pages).

### tagby

`gotail:"tagby=Title"`

For tags. An editor types into a field instead of choosing from a dialog, and gets suggestions along the way. Enter takes the marked one, or adds a new tag.

![A field with two tags in it, and suggestions for what is being typed.](pictures/fields/tags.webp)

A tag is a snippet, so you decide what it is made of. `tagby` names the field that an editor types:

```go
type Tag struct {
	ID    uint
	Title string `gorm:"uniqueIndex"`
}

func (Tag) TableName() string    { return "tags" }
func (Tag) DisplayName() string  { return "Tags" }
func (Tag) ListFields() []string { return []string{"Title"} }

type Story struct {
	page.BasePage
	Tags []snippet.Ref[Tag] `gotail:"tagby=Title"`
}
```

With `uniqueIndex`, two editors cannot add the same tag at the same time. Tags have no [`DeletedAt`](#gormdeletedat) here on purpose: one in the trash bin would keep its title, and nobody could add it again. If a tag of yours has more fields that have to be filled in, their form opens when somebody adds a new one.

In a template: `{{range .Tags}}{{with .Get.Title}}#{{.}} {{end}}{{end}}`. The `with` leaves out a tag that somebody has deleted. In Go, `db.Where("tags", harbour)` finds all stories with a tag, [as with authors](#lists-of-pictures-snippets-or-pages).

### features, without

`gotail:"features=bold|link"`

What the editor of a rich text offers: only these, or with `gotail:"without=table|image"` everything but these. The names are `h2`, `h3`, `h4`, `bold`, `italic`, `underline`, `strikethrough`, `code`, `superscript`, `subscript`, `link`, `ul`, `ol`, `blockquote`, `code-block`, `image`, `table`, `hr` and `html`, and the `key` of every button you [add yourself](admin-scripts.md).

![A text editor with only two buttons, bold and link.](pictures/fields/features.webp)

### formats

`gotail:"formats=svg|png"`

Which files an editor can choose for an image or a document. Without it, an image can be a PNG, a JPEG, a GIF or a WebP. An SVG is [neither cropped nor converted](../tutorial/pictures/index.md#ask-for-a-size), so you have to ask for it.

### nosearch

`gotail:"nosearch"`

Keeps a field out of the search, both in the admin and on a [search page](../guides/code.md#let-visitors-search) of yours. Without it, people find a page by every word in it, also by notes that only editors see. It works in [blocks](../guides/blocks.md), snippets and settings as well.

### was

`gotail:"was=summary"`

The name that a field had before. If its column had another name, as with `gorm:"column:short_text"`, it is that one. The content comes along at the next start: [Rename a field](../guides/changes.md#rename-a-field). In a [block](../guides/blocks.md#rename-or-remove-a-block) the tag has to stay. It can stand beside others: `gotail:"date,was=day"`. Two fields cannot swap their names this way. Give one of them a third name first.

## GORM's struct tags

Some of what GORM reads for the database changes the field in the admin as well.

### type:text

`gorm:"type:text"`

A box with several lines in place of a single one.

![A summary in a box of several lines.](pictures/fields/textarea.webp)

### size

`gorm:"size:200"`

The most characters that a text may have. The admin counts along.

### uniqueIndex

`gorm:"uniqueIndex"`

No two may have the same value, and what is in the trash bin still counts. In a page type use it for a `*string`, because a new page starts without a value, and so does a copy that an editor makes of a page.

### -

`gorm:"-"`

Not stored, and not in the form.

## The form

### EditFields

`EditFields() []page.FieldGroup`

A method of your type that arranges the fields in panels:

```go {file="models/story.go" at="at the end"}
func (Story) EditFields() []page.FieldGroup {
	return []page.FieldGroup{
		{Title: "Story", Fields: []string{"title", "summary", "body"}},
		{Title: "Around it", Fields: []string{"cover", "date", "author"}},
	}
}
```

What it does not list is hidden. The title and every field that has to be filled in must be there, or the program stops at the start and says which one is missing. Snippets have the same with `snippet.FieldGroup`. Settings and your own account, image and document models have no panels.

### PromoteFields

`PromoteFields() []page.FieldGroup`

The same for the tab **Promote** of a page, where the slug and the fields for search engines are.

### Defaults

`Defaults() map[string]any`

What a new snippet, or a setting that nobody has saved yet, starts with.

### DisplayName

`DisplayName() string`

What the type is called in the admin.

Default: for a page type its name in words, so `HomePage` is "Home page"
