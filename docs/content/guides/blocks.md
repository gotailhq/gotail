---
title: Blocks of your own
description: A block that counts the days, and one that looks up the newest stories.
meta:
  title: Write your own StreamField block in Go
  description: Write a block for the page editor as a Go struct. This guide builds a countdown and a list of the newest stories that fills itself.
weight: 2
also: rename remove delete change type old content
thing: block
things: [braces, paint, clipboard, label, bubble, magnifier, label]
---

A block is a struct: its fields are its form, as in the [tutorial](../tutorial/blocks/index.md#say-which-blocks-there-are). It can do more than hold what somebody has typed. In this guide one block counts the days until the harbour festival, and another one looks up the newest stories.

## Write the type

A block has fields and two methods, its name and its template. Any other method is yours:

```go {file="models/countdown.go"}
package models

import "time"

type Countdown struct {
	Event string    `label:"What happens"`
	Day   time.Time `label:"On which day" gotail:"date"`
}

func (Countdown) Type() string { return "countdown" }

func (Countdown) TemplatePath() string {
	return "templates/blocks/countdown.html"
}

func (c Countdown) DaysLeft() int {
	year, month, date := time.Now().Date()
	today := time.Date(year, month, date, 0, 0, 0, 0, time.UTC)
	return max(0, int(c.Day.Sub(today).Hours()/24))
}
```

A field can be [whatever a page can have](../reference/fields-and-tags.md), with the same struct tags, and [a little more](../reference/blocks.md#struct). It has to be filled in before the page goes online. A pointer, such as `*string`, may stay empty.

## Give it a template

In the template `{{.}}` is your type, with its fields and its methods:

```go-html-template {file="templates/blocks/countdown.html"}
<aside class="facts">
<h2>{{.Event}}</h2>
<p>Days to go: {{.DaysLeft}}</p>
</aside>
```

> [!TIP]
> Some blocks need more logic than a template can handle. Give such a block a method `RenderPublic` instead of `TemplatePath`, and build its HTML in Go. Remember to escape what editors have typed:
>
> ```go
> // in place of TemplatePath
> func (c Countdown) RenderPublic(ctx context.Context) (template.HTML, error) {
> 	event := template.HTMLEscapeString(c.Event)
> 	return template.HTML("<h2>" + event + "</h2>"), nil
> }
> ```

## Offer it

Add it to the list in `StoryBody`:

```go {file="models/blocks.go" at="below FactBox{},"}
		Countdown{},
```

What a block has in this list is what a new one starts with, such as `Countdown{Event: "The harbour festival"}`.

## Say what it is for

Editors choose a block by its name, its icon and a few words. GoTail makes them from your type. With a method `Meta` you write them yourself:

```go {file="models/countdown.go" at="in place of import \"time\""}
import (
	"time"

	"gotail.org/core/streamfield"
)
```

```go {file="models/countdown.go" at="at the end"}
func (Countdown) Meta() streamfield.BlockMeta {
	return streamfield.BlockMeta{Icon: "clock", Description: "The days until something happens"}
}
```

`Icon` is one of GoTail's own, such as `clock`, `calendar`, `image`, `link`, `list`, `quote` or `video`, or a file in your `static` folder, such as `icons/clock.svg`. `Label` is another name, and `MaxCount: 1` allows only one of them on a page.

For a form that looks completely different, with a map for example, [write a script](../reference/admin-scripts.md#registerblockeditor).

## Say what is wrong

Some texts have to look a certain way, and some fields have to fit together. Check that in a method `Validate`. Whoever publishes the page reads its error. This block takes the number of a ship, such as HP-1961:

```go
type Ship struct {
	Number string `label:"Number of the ship"`
}

func (Ship) Type() string         { return "ship" }
func (Ship) TemplatePath() string { return "templates/blocks/ship.html" }

var shipNumber = regexp.MustCompile(`^[A-Z]{2}-[0-9]{4}$`)

func (s Ship) Validate() error {
	if !shipNumber.MatchString(s.Number) {
		return errors.New("write the number like HP-1961")
	}
	return nil
}
```

## Let it look around

A block can have a [GetContext](request.md) just like a page. This one lists the newest stories, on whatever page an editor puts it:

```go {file="models/newest.go"}
package models

import "gotail.org"

type NewestStories struct {
	Count int `label:"How many" gotail:"min=1,max=20"`
}

func (NewestStories) Type() string { return "newest_stories" }

func (NewestStories) TemplatePath() string {
	return "templates/blocks/newest_stories.html"
}

func (n NewestStories) GetContext(request *gotail.Request) (any, error) {
	var stories []Story
	newest := request.DB().Scopes(request.Site().Pages).Where("live").Order("date DESC")
	err := newest.Limit(n.Count).Find(&stories).Error
	return stories, err
}
```

```go {file="models/blocks.go" at="below FactBox{},"}
		NewestStories{Count: 5},
```

```go-html-template {file="templates/blocks/newest_stories.html"}
<ul>
{{range .}}<li><a href="{{.URL}}">{{.Title}}</a></li>{{end}}
</ul>
```

`Scopes(request.Site().Pages)` keeps to the pages of the site it is on, which matters as soon as there are [several](sites.md).

> [!NOTE]
> GoTail keeps a finished page for up to a minute before it renders it again. For a countdown in days that is fine. A block that counts seconds needs a script.

## Rename or remove a block

Every page stores the names of its blocks. When you rename a block, or delete it from your code, the old blocks are no longer shown, neither on your site nor in the admin. The data is still there until somebody saves the page. The log tells you which pages these are.

A field may get another name if its tag says the old one. After `Event` has become `Occasion`:

```go
Occasion string `label:"What happens" gotail:"was=event"`
```

Leave the old name in the tag. In a block, a field gets its new name only when somebody saves the page.
