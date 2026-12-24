---
title: An API of your own
description: JSON next to your pages, for an app, a front end or somebody else's program.
weight: 6
also: rest json public endpoint headless decoupled cors preflight openapi swagger huma react vue next mobile token bearer key router gin chi echo runwith
thing: braces
things: [paper, stamp, frame, block, pencil, key, braces, radish]
---

An API is a few routes of your own next to your pages, on `app.Mux()`. That is Go's own `http.ServeMux`, so there is nothing new to learn. The addresses below `/admin/api/` belong to the admin and change with it: build yours beside them.

## Decide what others see

Don't send your models as they are. A story has fields that are nobody's business, its picture is only a number in it, and an app breaks when you rename a field. A struct of its own is the promise you give:

```go {file="api.go"}
package main

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gotailhq/gotail"

	"harbour/models"
)

type storyJSON struct {
	ID      uint      `json:"id"`
	Title   string    `json:"title"`
	Summary string    `json:"summary"`
	Date    time.Time `json:"date"`
	Author  string    `json:"author"`
	Cover   string    `json:"cover"`
	Address string    `json:"address"`
	Body    string    `json:"body,omitempty"`
}

func registerAPI(app *gotail.App) {
	app.Mux().HandleFunc("GET /api/stories", listStories)
}

func listStories(w http.ResponseWriter, r *http.Request) {
	request := gotail.RequestOf(r)
	page, _ := strconv.Atoi(r.FormValue("page"))
	newest := request.DB().Where("live").Order("date DESC, id DESC")
	var stories []models.Story
	err := newest.Limit(20).Offset(20 * max(page-1, 0)).Find(&stories).Error
	if err != nil {
		refuse(w, http.StatusInternalServerError, "Please try again later.")
		return
	}
	answer := []storyJSON{}
	for _, s := range stories {
		answer = append(answer, public(request, s))
	}
	send(w, http.StatusOK, answer)
}

func public(request *gotail.Request, s models.Story) storyJSON {
	author, _ := s.Author.Get()
	cover, _ := s.Cover.URL("fill-1200x800")
	return storyJSON{
		ID:      s.ID,
		Title:   s.Title,
		Summary: s.Summary,
		Date:    s.Date,
		Author:  author.Name,
		Cover:   whole(request, cover),
		Address: s.AbsoluteURL(),
	}
}

// whole completes an address, or all of them in a piece of HTML.
func whole(request *gotail.Request, text string) string {
	origin := request.Site().Origin
	if strings.HasPrefix(text, "/") {
		return origin + text
	}
	return strings.ReplaceAll(text, `="/`, `="`+origin+`/`)
}

func send(w http.ResponseWriter, status int, answer any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(answer)
}

func refuse(w http.ResponseWriter, status int, why string) {
	send(w, status, map[string]string{"error": why})
}
```

```go {file="main.go" at="above // Setup creates"}
	registerAPI(app)

```

`http://localhost:8080/api/stories` lists the newest twenty, and `?page=2` the next ones. `live` is the important word: without it, your drafts are public.

An app is not on your site, so `/media/crane.jpg` leads nowhere there. `whole` puts your address in front, as soon as your program knows its [BaseURL](../reference/configuration.md#baseurl).

## Show one with its text

`Body.HTML()` is the finished text of a story, with everything that its blocks and their templates make of it:

```go {file="api.go" at="at the end"}
func showStory(w http.ResponseWriter, r *http.Request) {
	request := gotail.RequestOf(r)
	var story models.Story
	online := request.DB().Where("live AND id = ?", r.PathValue("id"))
	if online.First(&story).Error != nil {
		refuse(w, http.StatusNotFound, "There is no such story.")
		return
	}
	answer := public(request, story)
	answer.Body = whole(request, string(story.Body.HTML()))
	send(w, http.StatusOK, answer)
}
```

```go {file="api.go" at="below listStories)"}
	app.Mux().HandleFunc("GET /api/stories/{id}", showStory)
```

## Open it to other websites

An app or a server may call you from anywhere. Only browsers are careful: a page on another website gets your answer, but may not read it. For content that everybody may see anyway, tell them that it is fine:

```go {file="api.go" at="in place of func registerAPI"}
func registerAPI(app *gotail.App) {
	app.Mux().HandleFunc("GET /api/stories", open(listStories))
	app.Mux().HandleFunc("GET /api/stories/{id}", open(showStory))
	app.Mux().HandleFunc("OPTIONS /api/", open(mayAsk))
	app.Mux().HandleFunc("/api/", open(nothingHere))
}

func open(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		next(w, r)
	}
}

func mayAsk(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
}

func nothingHere(w http.ResponseWriter, r *http.Request) {
	refuse(w, http.StatusNotFound, "There is nothing at this address.")
}
```

`*` never sends anybody's cookies along, so no other website can ask in the name of your reader. Before a browser sends a key or some JSON it asks whether it may, and that is the `OPTIONS` route. The last one is for typos, which would get your page for errors otherwise.

## Send blocks instead of HTML

A front end in React or Vue may want to draw every block with a component of its own. `Items` has them, each with its type and its stored value. Only texts and pictures refer to something else, so these two need a hand:

```go {file="blocks.go"}
package main

import (
	"encoding/json"

	"github.com/gotailhq/gotail"
	"github.com/gotailhq/gotail/core/media"
	"github.com/gotailhq/gotail/core/richtext"

	"harbour/models"
)

type blockJSON struct {
	Type  string `json:"type"`
	Value any    `json:"value"`
}

func blocksOf(request *gotail.Request, s models.Story) []blockJSON {
	answer := []blockJSON{}
	for _, b := range s.Body.Items {
		var value any = b.Value
		switch b.Type {
		case "rich_text":
			var text richtext.RichText
			json.Unmarshal(b.Value, &text)
			value = whole(request, string(text.HTML()))
		case "image_chooser":
			var picture media.ImageRef
			json.Unmarshal(b.Value, &picture)
			address, _ := picture.URL("max-1200x1200")
			record, _ := picture.Get()
			value = map[string]string{
				"address": whole(request, address),
				"alt":     record.Base().AltText,
			}
		}
		answer = append(answer, blockJSON{b.Type, value})
	}
	return answer
}
```

Give `storyJSON` a field `Blocks []blockJSON`, and fill it in `showStory`. A quote arrives as `{"type": "block_quote", "value": {"content": "…", "citation": "…"}}`.

## Take something in

Readers of the app write letters, too. As a snippet type they are in the admin without another line:

```go {file="models/letter.go"}
package models

import "time"

type Letter struct {
	ID       uint      `json:"id"`
	Name     string    `json:"name"`
	Message  string    `json:"message" gorm:"type:text"`
	Received time.Time `json:"received"`
}

func (Letter) TableName() string    { return "letters" }
func (Letter) DisplayName() string  { return "Letters" }
func (Letter) ListFields() []string { return []string{"Name", "Received"} }
```

```go {file="letters.go"}
package main

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/gotailhq/gotail"

	"harbour/models"
)

func takeLetter(w http.ResponseWriter, r *http.Request) {
	var letter models.Letter
	err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&letter)
	if err != nil || letter.Name == "" || letter.Message == "" {
		refuse(w, http.StatusBadRequest, "A letter has a name and a message.")
		return
	}
	letter.ID, letter.Received = 0, time.Now() // whatever was sent
	if gotail.RequestOf(r).DB().Create(&letter).Error != nil {
		refuse(w, http.StatusInternalServerError, "Please try again later.")
		return
	}
	send(w, http.StatusCreated, letter)
}
```

```go {file="main.go" at="below registerAPI(app)"}
	app.Mux().HandleFunc("POST /api/letters", open(takeLetter))
	app.RegisterSnippet(&models.Letter{})
```

A route that acts for somebody who is signed in must not be open. It also has to make sure that it was your own page that asked, as GoTail does for the [forms](forms.md) on pages. Go brings that along:

```go
own := http.NewCrossOriginProtection()
add := own.Handler(http.HandlerFunc(addBookmark))
app.Mux().Handle("POST /api/bookmarks", add)
```

There, `gotail.RequestOf(r).User()` says who it is.

## Only for partners

Some answers are not for everybody. Partners send a key, and the keys are snippets, so that somebody in the office can hand one out or take it back:

```go {file="models/partner.go"}
package models

import "crypto/rand"

type Partner struct {
	ID   uint
	Name string `json:"name"`
	Key  string `json:"key" gorm:"uniqueIndex"`
}

func (Partner) TableName() string    { return "partners" }
func (Partner) DisplayName() string  { return "Partners" }
func (Partner) ListFields() []string { return []string{"Name"} }

// Defaults puts a new key into every new form.
func (Partner) Defaults() map[string]any {
	return map[string]any{"key": rand.Text()}
}
```

```go {file="partners.go"}
package main

import (
	"net/http"
	"strings"

	"github.com/gotailhq/gotail"

	"harbour/models"
)

func partnersOnly(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		key, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		var partner []models.Partner
		gotail.RequestOf(r).DB().Where("key = ?", key).Limit(1).Find(&partner)
		if key == "" || len(partner) == 0 {
			refuse(w, http.StatusUnauthorized, "This key is not known.")
			return
		}
		next(w, r)
	}
}
```

```go {file="main.go" at="below registerAPI(app)"}
	app.Mux().HandleFunc("GET /api/partners/stories", partnersOnly(listStories))
	app.RegisterSnippet(&models.Partner{})
```

```sh
curl -H "Authorization: Bearer KEY" http://localhost:8080/api/partners/stories
```

Everybody who may see snippets in the admin can read the keys there. And keep such a route closed to browsers: a key in a web page is a key for the whole world.

## Use Gin, or another router

Do you write your routes with Gin? Go on, it fits in as it is. So do chi and Echo, because all of them are an `http.Handler`. Give it an address of its own, and use what is above inside of it:

```go
func ginAPI() http.Handler {
	router := gin.Default()
	v2 := router.Group("/api/v2")

	v2.GET("/stories/:id", func(c *gin.Context) {
		request := gotail.RequestOf(c.Request)
		var story models.Story
		online := request.DB().Where("live AND id = ?", c.Param("id"))
		if online.First(&story).Error != nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "There is no such story."})
			return
		}
		c.JSON(http.StatusOK, public(request, story))
	})

	office := v2.Group("/office", editorsOnly)
	office.GET("/drafts", listDrafts)
	return router
}

func editorsOnly(c *gin.Context) {
	if gotail.RequestOf(c.Request).User() == nil {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "Please sign in."})
	}
}
```

```go
app.Mux().Handle("/api/v2/", ginAPI())
```

Gin sees the whole address, so its group begins with the same `/api/v2`. And `User()` is who is signed in to the admin, so your editors need no second account.

Is Gin there already, with routes everywhere? Then leave it in front, and let it hand over whatever it does not know. The admin, the pictures and your pages come from GoTail:

```go
router.NoRoute(func(c *gin.Context) {
	c.Status(http.StatusOK) // or Gin sends its 404 along
	app.Handler().ServeHTTP(c.Writer, c.Request)
})
log.Fatal(app.RunWith("localhost:8080", router))
```

`RunWith` is `Run` with your own router in front.

[Huma](https://huma.rocks/) describes an API as OpenAPI, with a page to try it out, all from your Go types. It works on GoTail's mux and on Gin:

```go
api := humago.New(app.Mux(), huma.DefaultConfig("The Harbour Post", "1.0.0"))
```

## When the website is somewhere else

A front end in Next.js or Nuxt can show everything, and GoTail only keeps the content. Then no page type needs a template: `TemplatePath` returns `""`, and `/` is free.

Give both one address, and there are no other websites to open anything for. [Caddy](https://caddyserver.com/) passes on what is GoTail's:

```caddy
harbour.example {
	@gotail path /admin* /media/* /api/*
	reverse_proxy @gotail localhost:8080
	reverse_proxy localhost:3000
}
```

A front end that is built ahead of time has to hear about news. A [signal](../reference/signals.md#afterpublish) can call it whenever a page goes online.
