---
title: Forms
description: A contact page that takes what readers send.
meta:
  title: Contact forms and file uploads in Go
  description: "Add a contact form to a page, check what readers send, and let them upload pictures. Also here: pages for members only, and an RSS feed."
weight: 3
also: csrf submit contact upload redirect rss feed json file download
thing: mailbox
things: [mailbox, browser, lock, frame, badge, paper]
---

A page can have a form. [GetContext](request.md) prepares the page when somebody opens it, and a second method, `Post`, gets what somebody has sent.

## A page with a form

An editor writes the title and the thanks, and the page takes care of the rest:

```go {file="models/contact.go"}
package models

import (
	"strings"

	"gotail.org"
	"gotail.org/core/page"
)

type ContactPage struct {
	page.BasePage `gorm:"embedded"`

	Thanks string `json:"thanks" help:"What people read after they have written to us."`
}

func (ContactPage) ContentType() string          { return "models.ContactPage" }
func (ContactPage) TemplatePath() string         { return "templates/contact.html" }
func (ContactPage) AllowedParentTypes() []string { return nil }
func (ContactPage) AllowedChildTypes() []string  { return nil }

type contactContext struct {
	ContactPage
	Message string
	Error   string
	Sent    bool
}

func (c ContactPage) GetContext(request *gotail.Request) (any, error) {
	return contactContext{ContactPage: c, Sent: request.HTTP().FormValue("sent") != ""}, nil
}

func (c ContactPage) Post(request *gotail.Request) (any, error) {
	context := contactContext{ContactPage: c, Message: request.HTTP().FormValue("message")}
	if strings.TrimSpace(context.Message) == "" {
		context.Error = "There is nothing in your message yet."
		return context, nil
	}
	err := customOf(request).Mail.Send("desk@harbour.example", "A reader writes", context.Message)
	return gotail.Redirect(c.URL() + "?sent=yes"), err
}
```

When something is missing, `Post` returns a context, and the page is shown again with what the reader has already written. When all is well, it returns a `gotail.Redirect`. So nobody sends a message twice by reloading the page.

`customOf(request).Mail` is the mail client from [Something of your own](request.md#something-of-your-own). Without one, save the message as a snippet, like the letters in [An API of your own](api.md#take-something-in). Then it is in the admin.

## Its template

```go-html-template {file="templates/contact.html"}
{{define "body"}}
<main class="front">
<h1>{{.Title}}</h1>
{{if .Sent}}
<p>{{.Thanks}}</p>
{{else}}
{{with .Error}}<p role="alert">{{.}}</p>{{end}}
<form method="post">
<label for="message">Your message</label>
<textarea id="message" name="message" rows="6" required>{{.Message}}</textarea>
<button>Send</button>
</form>
{{end}}
</main>
{{end}}

{{template "base.html" .}}
```

And the line in `main.go`, as for every page type:

```go {file="main.go" at="below app.RegisterPageType(&models.Story"}
	app.RegisterPageType(&models.ContactPage{})
```

## What GoTail does for you

- A form that was sent from somebody else's site is refused before it reaches your code. You don't need a token for that.
- A page without `Post` takes no forms at all, and `PUT` or `DELETE` are never for a page. An [API](api.md) can have them.
- What somebody sends may be as large as the setting [MaxUploadSize](../reference/configuration.md#maxuploadsize) allows, pictures included. Whatever is larger is refused.
- The answer to a form is never kept for others.

## Take a picture

A form can bring a file along, and `request.Media()` puts it into the library. This returns what a field like `Cover` needs:

```go {file="models/upload.go"}
package models

import (
	"gotail.org"
	"gotail.org/core/media"
)

func uploaded(request *gotail.Request, field string) (media.ImageRef, error) {
	visit := request.HTTP()
	file, about, err := visit.FormFile(field)
	if err != nil {
		return 0, err
	}
	defer file.Close()
	info := media.Image{Title: about.Filename, OriginalFilename: about.Filename}
	picture, err := request.Media().UploadImage(visit.Context(), info, file)
	if err != nil {
		return 0, err
	}
	return media.ImageRef(picture.ID), nil
}
```

```go-html-template
<form method="post" enctype="multipart/form-data">
<input type="file" name="picture" accept="image/*">
```

What is no picture is refused with an error. If your page shows what readers have sent, call `gotail.GetApp().ReloadSite()` after saving it. Otherwise it may take a minute until they see it.

## Only for members

`GetContext` also decides who sees a page at all. With these lines at its beginning, everybody has to sign in first, and is then led back to the page:

```go
if request.User() == nil {
	return gotail.Redirect("/admin/login?next=" + c.URL()), nil
}
```

If the page has a `Post`, it needs the same lines, or everybody gets in with a form. Members are accounts like yours, only in a [group](permissions.md#change-a-group) of their own. Take away its tick at **Sign in to the admin**. Then they can sign in to your site, but not use the admin.

With `page.ErrNotFound` as the error, the page is not there for them.

## Something other than HTML

Both methods can return an `http.Handler` in place of a context, and it answers as it likes. A page type for a news feed needs no template then:

```go {file="models/feed.go"}
package models

import (
	"encoding/xml"
	"net/http"

	"gotail.org"
	"gotail.org/core/page"
)

type FeedPage struct {
	page.BasePage `gorm:"embedded"`
}

func (FeedPage) ContentType() string          { return "models.FeedPage" }
func (FeedPage) TemplatePath() string         { return "" }
func (FeedPage) AllowedParentTypes() []string { return nil }
func (FeedPage) AllowedChildTypes() []string  { return page.NoTypes }

type rss struct {
	XMLName xml.Name `xml:"rss"`
	Version string   `xml:"version,attr"`
	Title   string   `xml:"channel>title"`
	Link    string   `xml:"channel>link"`
	About   string   `xml:"channel>description"`
	Items   []item   `xml:"channel>item"`
}

type item struct {
	Title string `xml:"title"`
	Link  string `xml:"link"`
}

func (f FeedPage) GetContext(request *gotail.Request) (any, error) {
	var stories []Story
	err := request.DB().Where("live").Order("date DESC").Limit(20).Find(&stories).Error
	feed := rss{Version: "2.0", Title: f.Title, About: f.MetaDescription}
	feed.Link = request.Site().Origin + "/"
	for _, s := range stories {
		feed.Items = append(feed.Items, item{Title: s.Title, Link: s.AbsoluteURL()})
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/rss+xml")
		xml.NewEncoder(w).Encode(feed)
	}), err
}
```

```go {file="main.go" at="below app.RegisterPageType(&models.Story"}
	app.RegisterPageType(&models.FeedPage{})
```

The addresses in the feed are complete as soon as your program knows its [BaseURL](../reference/configuration.md#baseurl).
