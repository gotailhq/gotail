---
title: What a template gets
description: Its page, and whatever else you give it.
meta:
  title: Pass data to Go templates with GetContext
  description: "Give a template more than the fields of its page: other stories from a GORM query, the name of the signed-in user, or page numbers for an archive."
weight: 1
also: getcontext get_context pagination paging view query custom email mail logged in user cookies session cache
thing: browser
things: [braces, clipboard, bubble, book, puzzle]
---

A template gets its page, with all the fields. What a page has by itself, such as its address and the pages below it, is in [Page types](../reference/page-types.md#in-its-template). When a template needs more, such as other pages or the name of the reader, the page type gets one more method: `GetContext`.

## Give it more

Below a story there could be two others by the same author:

```go {file="models/story.go" at="at the end"}
type storyContext struct {
	Story
	More []Story
}

func (s Story) GetContext(request *gotail.Request) (any, error) {
	context := storyContext{Story: s}
	if s.Author == 0 {
		return context, nil
	}
	others := request.DB().Where("live AND author = ? AND id <> ?", s.Author, s.ID)
	err := others.Order("date DESC").Limit(2).Find(&context.More).Error
	return context, err
}
```

```go {file="models/story.go" at="above gotail.org/core/media"}
	"gotail.org"
```

What the method returns is `{{.}}` in the template. The struct has the story in it, so `{{.Title}}` and everything else is still there, and `{{.More}}` is new:

```go-html-template {file="templates/story.html" at="above </article>"}
{{range .More}}<p><a href="{{.URL}}">{{.Title}}</a></p>{{end}}
```

Each of them can also show its picture with `{{.Cover.HTML "fill-400x250"}}`, its author with `{{.Author.Get.Name}}` and the page above it with `{{.Parent.Title}}`. Do not worry about the database when a list gets longer: GoTail reads the pictures, the authors and the parents of the whole list at once, as soon as the template asks for the first one.

When the method returns an error or panics, the visitor gets the [page for errors](../reference/page-types.md#404html-500html) and the reason is in the log. `page.ErrNotFound` makes it a 404.

## What the request knows

| In your method | What it is |
|---|---|
| `request.DB()` | The database, as a GORM handle |
| `request.Site()` | The [site](sites.md) the visitor is on |
| `request.User()` | Who is signed in to the admin, or `nil` |
| `request.HTTP()` | Go's own `*http.Request`: the address, the form, the cookies |
| `request.IsPreview()` | Whether an editor only [looks at the page](previews/index.md) before it is saved |
| `request.Pages()` | For [new pages](code.md#create-a-page) from your own code |
| `request.Media()` | The library of pictures and documents |
| `request.Config()` | Your settings from `main.go`, without the secret key |

## Say hello

The front page could greet whoever is signed in. It already has a context from the tutorial, and that gets a name:

```go {file="models/page.go" at="below Latest []Story"}
	Reader string
```

```go {file="models/page.go" at="below context := homeContext"}
	if user := request.User(); user != nil {
		context.Reader = user.Base().FirstName
	}
```

```go-html-template {file="templates/home_page.html" at="below <h1>"}
{{with .Reader}}<p>Good morning, {{.}}!</p>{{end}}
```

> [!NOTE]
> GoTail keeps a finished page for up to a minute, because most visitors get the same one. A page that asks for `User()` is only kept for those who are not signed in, and one that asks for `HTTP()` is never kept. So nobody sees what was meant for somebody else.

## One page of many

An archive shows ten stories at a time, and the address says which ones: `/archive?page=2`.

```go {file="models/archive.go"}
package models

import (
	"strconv"

	"gotail.org"
	"gotail.org/core/page"
)

type ArchivePage struct {
	page.BasePage `gorm:"embedded"`
}

func (ArchivePage) ContentType() string          { return "models.ArchivePage" }
func (ArchivePage) TemplatePath() string         { return "templates/archive.html" }
func (ArchivePage) AllowedParentTypes() []string { return nil }
func (ArchivePage) AllowedChildTypes() []string  { return nil }

type archiveContext struct {
	ArchivePage
	Stories []Story
	Older   int // the number of the next page, or 0 on the last one
}

func (a ArchivePage) GetContext(request *gotail.Request) (any, error) {
	number, _ := strconv.Atoi(request.HTTP().FormValue("page"))
	number = max(number, 1)

	context := archiveContext{ArchivePage: a}
	stories := request.DB().Where("live").Order("date DESC, id DESC")
	err := stories.Offset((number - 1) * 10).Limit(11).Find(&context.Stories).Error
	if len(context.Stories) > 10 {
		context.Stories, context.Older = context.Stories[:10], number+1
	}
	return context, err
}
```

```go-html-template {file="templates/archive.html"}
{{define "body"}}
<main class="front">
<h1>{{.Title}}</h1>
{{range .Stories}}
<h2><a href="{{.URL}}">{{.Title}}</a></h2>
<p>{{.Summary}}</p>
{{end}}
{{with .Older}}<p><a href="?page={{.}}">Older stories</a></p>{{end}}
</main>
{{end}}

{{template "base.html" .}}
```

```go {file="main.go" at="below app.RegisterPageType(&models.Story"}
	app.RegisterPageType(&models.ArchivePage{})
```

It asks for eleven stories and shows ten. The eleventh only says that there are older ones. The `id` puts stories of the same day in an order as well. Without it, one of them could be on two pages and another one on none.

## Something of your own

Your code may need things that GoTail knows nothing about, such as a mail client. Here is a small one:

```go {file="mail/mail.go"}
// Package mail sends letters.
package mail

import (
	"mime"
	"net/smtp"
	"strings"
	"time"
)

type Client struct {
	Server string // such as "smtp.harbour.example:25"
	From   string
}

func (c Client) Send(to, subject, text string) error {
	letter := strings.Join([]string{
		"From: " + c.From,
		"To: " + to,
		"Date: " + time.Now().Format(time.RFC1123Z),
		"Subject: " + mime.QEncoding.Encode("utf-8", subject),
		"MIME-Version: 1.0",
		"Content-Type: text/plain; charset=utf-8",
		"", text,
	}, "\r\n")
	return smtp.SendMail(c.Server, nil, c.From, []string{to}, []byte(letter))
}
```

Put it into the setting `Custom`, together with whatever else your code needs:

```go {file="main.go" at="below BaseURL:"}
		Custom: models.Custom{
			Mail: mail.Client{Server: "smtp.harbour.example:25", From: "site@harbour.example"},
		},
```

```go {file="main.go" at="above \"harbour/models\""}
	"harbour/mail"
```

GoTail hands it back as it is, but it cannot know its type. So name that once, in your own code:

```go {file="models/custom.go"}
package models

import (
	"gotail.org"

	"harbour/mail"
)

type Custom struct {
	Mail mail.Client
}

func customOf(request *gotail.Request) Custom {
	return request.Config().Custom.(Custom)
}
```

From then on it is `customOf(request).Mail.Send(...)` in every method that has a request.
