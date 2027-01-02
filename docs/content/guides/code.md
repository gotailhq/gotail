---
title: Your content in Go
description: Read it, search it, and create pages from your own code.
meta:
  title: Query and import content with Go and GORM
  description: Pages, snippets and settings are GORM models. Query them in your own code, give visitors a search page, and create pages from code.
weight: 5
also: test testing unit integration import migration script job cron settings setting opening hours search page full text find query gorm models upload image picture photo document file replace delete restore trash bin undelete unscoped deleted_at account user password superuser
thing: braces
things: [book, switch, magnifier, paper, pencil, stamp, frame, badge, buoy, bell, clipboard]
---

Your page types, snippets and settings are GORM models. Whatever you know about GORM works with them, in your own routes, jobs and services.

## Read it

`db` is the database that you open in `main.go`. Where you only have the app, it is `app.DB()`, and in a method that has a request, `request.DB()`.

```go
var stories []models.Story
err := db.Where("live").Order("date DESC").Limit(20).Find(&stories).Error
```

Each story has all of its fields, its address in `story.URL()`, and the pictures and blocks that a template would have.

A field that you sort by should have an index, as `Date` has: `gorm:"index"`. With thousands of stories, the newest ones are there several times faster.

A route of your own has no page, but it can have a [request](request.md#what-the-request-knows) as well: `gotail.RequestOf(r)` says who is signed in, and on which site. JSON for an app or a front end has a guide of its own: [An API of your own](api.md).

A table that has nothing to do with the admin, such as a list of visits, needs no registration. It is a plain GORM model, and `db.AutoMigrate(&models.Visit{})` in `main.go` makes its table.

It can refer to a story, as a list of comments does:

```go
type Comment struct {
	ID      uint
	Text    string
	StoryID uint
	Story   Story `gorm:"constraint:OnDelete:CASCADE"`
}
```

With `OnDelete:CASCADE`, PostgreSQL deletes the comments together with their story, once that has left the trash bin for good.

A story can have the list of its comments, too: `Comments []Comment`. Editors don't see it in the form, and `db.Preload("Comments").First(&story, 12)` reads the comments along with the story. To show them on its page, let the story read them, and go through them in the template with `{{range .Comments}}`:

```go
func (s Story) GetContext(request *gotail.Request) (any, error) {
	err := request.DB().Where("story_id", s.ID).Find(&s.Comments).Error
	return s, err
}
```

If a page shows what is in such a table, call `app.ReloadSite()` after a change. Otherwise it may take a minute until visitors see it.

## Keep one of a kind

Opening hours, a phone number, the line at the bottom of every page: there is only one of each, so it is neither a page nor a snippet. It is a setting, a model with a single row and a form of its own under **Settings**:

```go {file="models/hours.go"}
package models

type OpeningHours struct {
	ID       uint
	Weekdays string `json:"weekdays"`
	Sundays  string `json:"sundays"`
}

func (OpeningHours) TableName() string   { return "opening_hours" }
func (OpeningHours) DisplayName() string { return "Opening hours" }
```

```go {file="main.go" at="below app.RegisterSnippet(&models.Author"}
	app.RegisterSetting(&models.OpeningHours{})
```

Every page may want to show them, so this is a case for a function that all templates have:

```go {file="hours.go"}
package main

import (
	"gotail.org"

	"harbour/models"
)

func hours() (models.OpeningHours, error) {
	var hours models.OpeningHours
	err := gotail.GetApp().DB().Limit(1).Find(&hours).Error
	return hours, err
}
```

```go {file="main.go" at="below BaseURL:"}
		TemplateFuncs: template.FuncMap{"hours": hours},
```

```go {file="main.go" at="above \"log\""}
	"html/template"
```

```go-html-template
{{with hours}}{{if .Weekdays}}
<p>Weekdays {{.Weekdays}}, Sundays {{.Sundays}}</p>
{{end}}{{end}}
```

Until somebody has saved the form, the fields are empty, and the `if` hides the line.

## Let visitors search

The search of the admin can also serve your visitors. It knows every text on a page, blocks included. `search.For` makes it a part of your query, and the best match comes first. Because it belongs to the admin, it also finds drafts, unless you ask for what is `live`:

```go {file="models/search.go"}
package models

import (
	"gotail.org"
	"gotail.org/core/page"
	"gotail.org/core/search"
)

type SearchPage struct {
	page.BasePage
}

func (SearchPage) ContentType() string         { return "models.SearchPage" }
func (SearchPage) TemplatePath() string        { return "templates/search.html" }
func (SearchPage) AllowedChildTypes() []string { return page.NoTypes }

type searchContext struct {
	SearchPage
	Words string
	Found []Story
}

func (s SearchPage) GetContext(request *gotail.Request) (any, error) {
	context := searchContext{SearchPage: s, Words: request.HTTP().FormValue("q")}
	stories := request.DB().Scopes(search.For(context.Words)).Where("live").Limit(20)
	err := stories.Find(&context.Found).Error
	return context, err
}
```

```go-html-template {file="templates/search.html"}
{{define "body"}}
<main class="front">
<h1>{{.Title}}</h1>
<form><input name="q" value="{{.Words}}" aria-label="Words"> <button>Search</button></form>
{{range .Found}}
<h2><a href="{{.URL}}">{{.Title}}</a></h2>
<p>{{.Summary}}</p>
{{else}}
{{with .Words}}<p>There is nothing about {{.}}.</p>{{end}}
{{end}}
</main>
{{end}}

{{template "base.html" .}}
```

```go {file="main.go" at="below app.RegisterPageType(&models.Story"}
	app.RegisterPageType(&models.SearchPage{})
```

Visitors find a story by every field that it has, also by one that your page doesn't show, such as notes for the editors. Give such a field the tag [`gotail:"nosearch"`](../reference/fields-and-tags.md#nosearch).

Everything else is GORM, such as another condition, an order of your own or the next twenty. Snippets, pictures and documents can be found in the same way, and with `[]page.BasePage` pages of every type:

```go
var authors []models.Author
err := db.Scopes(search.For("harbour master")).Find(&authors).Error
```

## Create a page

Pages are GORM models too, so you create one like anything else:

```go
story := &models.Story{
	BasePage: page.BasePage{Title: "The first ferry", PublishedAt: new(time.Now())},
	Summary:  "It left at dawn.",
	Date:     time.Now(),
}
err := db.Create(story).Error
```

The story is online now, at `/the-first-ferry`. Leave out `PublishedAt`, and it is a draft. With a time that is still to come, it goes online then.

A new page goes below the front page. For another place, say which page it goes below:

```go
story.ParentID = news.ID
```

If its text is made of blocks, append them before you create it:

```go
err := story.Body.Append(blocks.RichTextBlock{HTML: "<p>Fog lay on the water.</p>"})
```

## Change a page

Read it, change it, save it. Visitors see the change right away:

```go
var story models.Story
err := db.First(&story, 12).Error

story.Summary = "It left an hour late."
err = db.Save(&story).Error
```

In the same way you take it offline or move it, with everything below it:

```go
story.PublishedAt = nil
story.ParentID = archive.ID
```

The blocks of a story are pointers to your structs. Find the ones you need by their type, change them, and save the story:

```go
for _, block := range story.Body.Blocks() {
	if box, ok := block.(*models.FactBox); ok {
		box.Title = "The Marie"
	}
}
```

To sort them or to take one out, give the story another list: `story.Body.SetBlocks(list)`.

`Delete` puts it into the trash bin, and you can [get it back](#get-something-back). It refuses a page that has others below it, unless you take them along:

```go
err := db.Select("Children").Delete(&story).Error
```

`Below` finds all pages below another one, at any depth:

```go
var stories []models.Story
err := db.Scopes(news.Below).Find(&stories).Error
```

`Update` and `Delete` also take many pages at once:

```go
old := db.Where("date < ?", time.Now().AddDate(-1, 0, 0))
err := old.Model(&models.Story{}).Update("featured", false).Error
```

If an editor has changes that aren't online yet, they stay, and get yours as well.

## Let an editor look first

When a page is online, `Save` shows your change to everybody at once. If an editor should check it before that, save it as a revision:

```go
story.Summary = "It left an hour late."
err := db.Scopes(page.Revision()).Save(&story).Error
```

Visitors still see the old summary. In the admin, your change is already in the form of the story, and the editor publishes or discards it.

`page.Revision` can also read such a change, or an older state of a page: [here is how](https://pkg.go.dev/gotail.org/core/page#Revision).

To ask for a review, as an editor does in the admin, create one. It belongs to the page, and to the account that asks for it:

```go
review := page.Review{
	PageID:      story.ID,
	SubmittedBy: ada.ID,
	Note:        "Please check the numbers.",
}
err := db.Create(&review).Error
```

Its status decides it. When it is approved, the page goes online:

```go
review.Status = page.ReviewApproved
review.DecidedBy = ben.ID
err := db.Save(&review).Error
```

With `page.ReviewRejected` it goes back to its author, and `Comment` says what has to change.

## Store a picture

`Upload` takes the file of a new picture. That can be anything that Go reads from, such as an open file or a download. GoTail puts it into your media folder, and the database only remembers where it is:

```go
file, err := os.Open("ferry.jpg")
if err != nil {
	return err
}
defer file.Close()

ferry := media.Image{Title: "The ferry", AltText: "It leaves at dawn.", Upload: file}
err = db.Create(&ferry).Error

story.Cover = media.ImageRef(ferry.ID)
```

In the same way you give a picture another file. Every page shows the new one, and old links lead to it:

```go
ferry.Upload = newFile
err := db.Save(&ferry).Error
```

`Open` gives you the file again, to attach it to an e-mail or to read it. Close it when you are done:

```go
file, err := ferry.Open()
```

A document is a `media.Document`, and works just like that. A download has no name, so say what the document is called, or nobody can open it: `DownloadFilename: "menu.pdf"`. For what visitors send with a form, there is [a function in the guide about forms](forms.md#take-a-picture).

## Create an account

An account for the admin is a row as well. Give it a password, and GoTail stores only the hash:

```go
ada := auth.User{
	Email:     "ada@example.com",
	Password:  "a long password",
	FirstName: "Ada",
	Role:      "editor",
	IsActive:  true,
}
err := db.Create(&ada).Error
```

`Role` is the identifier of a [group](permissions.md#change-a-group). GoTail checks the account as the admin does, and says in the error what is wrong: a password that is too short, an address that is taken, or a group that doesn't exist.

To change it, change a field and save it. With a new password, Ada is signed out everywhere:

```go
ada.Password = "another long password"
err := db.Save(&ada).Error
```

The last superuser can't be deleted or switched off. If your accounts have [fields of their own](users-and-files/index.md), create your own type instead, such as `models.Account`.

## Get something back

What you delete goes to the trash bin, as in the admin, and GORM no longer finds it. With `Unscoped` it does:

```go
var deleted []models.Story
trash := db.Unscoped().Where("deleted_at IS NOT NULL")
err := trash.Find(&deleted).Error
```

Empty `deleted_at`, and a story is back where it was, with everything below it, and online if it was online:

```go
err := db.Unscoped().Model(&story).
	Update("deleted_at", nil).Error
```

If another page has its address by now, it gets a free one, such as `/the-first-ferry-2`. If the page above it is gone, say where it goes:

```go
err := db.Unscoped().Model(&story).
	Updates(map[string]any{
		"deleted_at": nil,
		"parent_id":  news.ID,
	}).Error
```

After [30 days](../reference/configuration.md#trashretentiondays) it is gone for good. If you don't want to wait:

```go
err := db.Unscoped().Delete(&story).Error
```

Pictures and documents work the same way, with their files. Snippets do when their type has a field [`DeletedAt gorm.DeletedAt`](../reference/fields-and-tags.md#gormdeletedat). Without that field they are gone right away, in the admin and with `Delete`.

> [!NOTE]
> What is in the trash bin keeps its values. If a field has a [`uniqueIndex`](../reference/fields-and-tags.md#uniqueindex), nothing else can have its value until it is gone for good.

## Notice a change

A [signal](../reference/signals.md) runs a function of yours when a page goes online or somebody saves an author. It doesn't matter who has done it, an editor in the admin or your own code with GORM.

## Test it

In a test your app starts as it does in `main.go`. That is quick, so every test can have an app of its own, with an empty database in memory:

```go {file="app_test.go"}
package main

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"gotail.org"
	"gotail.org/core/page"
	"gotail.org/core/snippet"

	"harbour/models"
)

func newApp(t *testing.T) *gotail.App {
	page.ResetPageTypes()
	snippet.ResetSnippets()
	memory := sqlite.Open("file:" + t.Name() + "?mode=memory&cache=shared")
	db, err := gorm.Open(memory, &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	app, err := gotail.New(gotail.Config{
		DB:        db,
		SecretKey: strings.Repeat("test", 10),
		MediaDir:  t.TempDir(),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		app.Close()
		pool, _ := db.DB()
		pool.Close()
	})
	app.RegisterPageType(&models.HomePage{})
	app.RegisterPageType(&models.Story{})
	app.RegisterSnippet(&models.Author{})
	app.Setup()
	return app
}

func TestAStoryIsOnline(t *testing.T) {
	app := newApp(t)
	story := &models.Story{}
	story.Title, story.PublishedAt = "The first ferry", new(time.Now())
	if err := app.DB().Create(story).Error; err != nil {
		t.Fatal(err)
	}

	answer := httptest.NewRecorder()
	visit := httptest.NewRequest("GET", "/the-first-ferry", nil)
	app.Handler().ServeHTTP(answer, visit)
	if !strings.Contains(answer.Body.String(), "The first ferry") {
		t.Errorf("%d: %s", answer.Code, answer.Body)
	}
}
```

What your templates need from `main.go` has to be in the test as well. For the function `hours`, that is `TemplateFuncs` in this `Config`, and below it `app.RegisterSetting(&models.OpeningHours{})`, because the function reads that table.

A program can have only one app at a time, so leave out `t.Parallel()`. The first two lines of `newApp` forget the types of the test before. `setting.ResetSettings()` and `hooks.Reset()` do the same for settings and signals.
