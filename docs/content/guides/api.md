---
title: An API of your own
description: JSON next to your pages, for an app, a front end or somebody else's program.
meta:
  title: "Headless CMS in Go: a JSON API of your own"
  description: Write a REST API next to your pages with net/http, Gin, chi or Echo. With CORS, API keys, and a front end in React, Vue or Next.js if you want one.
weight: 6
also: rest json public endpoint headless decoupled cors preflight openapi swagger huma react vue next mobile token bearer key router gin chi echo runwith nethttp servemux middleware image picture thumbnail rendition resize size
thing: plug
things: [paper, bubble, globe, frame, block, mailbox, key, signpost, server, browser]
choices: [router, server]
---

An API is a few routes of your own next to your pages. Write them with the router you like: GoTail takes any `http.Handler`. The addresses below `/admin/api/` belong to the admin and change with it, so build yours beside them.

## Decide what others see

Don't send your models as they are. A story has fields that are nobody's business, its picture is only a number in it, and an app breaks when you rename a field. A struct of its own is the promise you give:

```go {file="stories.go"}
package main

import (
	"strings"
	"time"

	"gotail.org"
	"gotail.org/core/media"

	"harbour/models"
)

type storyJSON struct {
	ID      uint            `json:"id"`
	Title   string          `json:"title"`
	Summary string          `json:"summary"`
	Date    time.Time       `json:"date"`
	Author  string          `json:"author"`
	Cover   media.Rendition `json:"cover"`
	Address string          `json:"address"`
	Body    string          `json:"body,omitempty"`
}

func public(request *gotail.Request, s models.Story) storyJSON {
	author, _ := s.Author.Get()
	cover, _ := s.Cover.Rendition("fill-640x420|format-webp")
	cover.URL = whole(request, cover.URL)
	return storyJSON{
		ID:      s.ID,
		Title:   s.Title,
		Summary: s.Summary,
		Date:    s.Date,
		Author:  author.Name,
		Cover:   cover,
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
```

An app is not on your site, so `/media/crane.jpg` leads nowhere there. `whole` puts your address in front, as soon as your program knows its [BaseURL](../reference/configuration.md#baseurl).

What there is to answer has nothing to do with the router. So this file only says what comes back, and with which status:

```go {file="answers.go"}
package main

import (
	"net/http"
	"strconv"

	"gotail.org"

	"harbour/models"
)

func newest(request *gotail.Request) (int, any) {
	page, _ := strconv.Atoi(request.HTTP().FormValue("page"))
	var found []models.Story
	online := request.DB().Where("live").Order("date DESC, id DESC")
	err := online.Limit(20).Offset(20 * max(page-1, 0)).Find(&found).Error
	if err != nil {
		return problem(http.StatusInternalServerError, "Please try again later.")
	}
	stories := []storyJSON{}
	for _, s := range found {
		stories = append(stories, public(request, s))
	}
	return http.StatusOK, stories
}

func single(request *gotail.Request, id string) (int, any) {
	number, _ := strconv.Atoi(id)
	var found []models.Story
	err := request.DB().Limit(1).Find(&found, "live AND id = ?", number).Error
	if err != nil {
		return problem(http.StatusInternalServerError, "Please try again later.")
	}
	if len(found) == 0 {
		return problem(http.StatusNotFound, "There is no such story.")
	}
	return http.StatusOK, complete(request, found[0])
}

func complete(request *gotail.Request, s models.Story) storyJSON {
	story := public(request, s)
	story.Body = whole(request, string(s.Body.HTML()))
	return story
}

func problem(status int, why string) (int, any) {
	return status, map[string]string{"error": why}
}
```

`live` is the important word in both queries: without it, your drafts are public.

## Answer with it

The rest is up to the router. `gotail.RequestOf` makes the request of GoTail out of the one that it has:

```go {file="api.go" for="net/http"}
package main

import (
	"encoding/json"
	"net/http"

	"gotail.org"
)

func registerAPI(app *gotail.App) {
	router := http.NewServeMux()
	router.HandleFunc("GET /api/stories", listStories)
	router.HandleFunc("GET /api/stories/{id}", showStory)
	app.Mux().Handle("/api/", router)
}

func listStories(w http.ResponseWriter, r *http.Request) {
	status, answer := newest(gotail.RequestOf(r))
	send(w, status, answer)
}

func showStory(w http.ResponseWriter, r *http.Request) {
	status, answer := single(gotail.RequestOf(r), r.PathValue("id"))
	send(w, status, answer)
}

func send(w http.ResponseWriter, status int, answer any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(answer)
}
```

```go {file="api.go" for="Gin"}
package main

import (
	"github.com/gin-gonic/gin"

	"gotail.org"
)

func registerAPI(app *gotail.App) {
	router := gin.Default()
	router.GET("/api/stories", listStories)
	router.GET("/api/stories/:id", showStory)
	app.Mux().Handle("/api/", router)
}

func listStories(c *gin.Context) {
	c.JSON(newest(gotail.RequestOf(c.Request)))
}

func showStory(c *gin.Context) {
	c.JSON(single(gotail.RequestOf(c.Request), c.Param("id")))
}
```

```go {file="api.go" for="chi"}
package main

import (
	"encoding/json"
	"net/http"

	"github.com/go-chi/chi/v5"

	"gotail.org"
)

func registerAPI(app *gotail.App) {
	router := chi.NewRouter()
	router.Get("/api/stories", listStories)
	router.Get("/api/stories/{id}", showStory)
	app.Mux().Handle("/api/", router)
}

func listStories(w http.ResponseWriter, r *http.Request) {
	status, answer := newest(gotail.RequestOf(r))
	send(w, status, answer)
}

func showStory(w http.ResponseWriter, r *http.Request) {
	status, answer := single(gotail.RequestOf(r), chi.URLParam(r, "id"))
	send(w, status, answer)
}

func send(w http.ResponseWriter, status int, answer any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(answer)
}
```

```go {file="api.go" for="Echo"}
package main

import (
	"github.com/labstack/echo/v5"

	"gotail.org"
)

func registerAPI(app *gotail.App) {
	router := echo.New()
	router.GET("/api/stories", listStories)
	router.GET("/api/stories/:id", showStory)
	app.Mux().Handle("/api/", router)
}

func listStories(c *echo.Context) error {
	return c.JSON(newest(gotail.RequestOf(c.Request())))
}

func showStory(c *echo.Context) error {
	return c.JSON(single(gotail.RequestOf(c.Request()), c.Param("id")))
}
```

```go {file="main.go" at="above // Setup creates"}
	registerAPI(app)

```

`http://localhost:8080/api/stories` lists the newest twenty, `?page=2` the next ones, and `/api/stories/7` is a single story with its text. Your router sees the whole address, so its routes begin with `/api` as well.

The first list has to make the small copies of all its pictures, and that can take some seconds. Ask for it once yourself. After that it takes milliseconds. If a great many apps ask, let them and everything on the way keep it for a minute, with the header `Cache-Control: public, max-age=60`.

## Open it to other websites

An app or a server may call you from anywhere. Only browsers are careful: a page on another website gets your answer, but may not read it. For content that everybody may see anyway, tell them that it is fine:

```go {file="api.go" at="in place of app.Mux().Handle" for="net/http"}
	app.Mux().Handle("/api/", open(router))
```

```go {file="api.go" at="at the end" for="net/http"}
func open(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
		if r.Method != http.MethodOptions {
			next.ServeHTTP(w, r)
		}
	})
}
```

```go {file="api.go" at="below gin.Default()" for="Gin"}
	router.Use(cors.Default())
```

```go {file="api.go" at="above gin-gonic/gin" for="Gin"}
	"github.com/gin-contrib/cors"
```

```go {file="api.go" at="below chi.NewRouter()" for="chi"}
	router.Use(cors.AllowAll().Handler)
```

```go {file="api.go" at="below go-chi/chi" for="chi"}
	"github.com/go-chi/cors"
```

```go {file="api.go" at="below echo.New()" for="Echo"}
	router.Use(middleware.CORS("*"))
```

```go {file="api.go" at="below labstack/echo" for="Echo"}
	"github.com/labstack/echo/v5/middleware"
```

Browsers also ask with `OPTIONS` before they send some JSON, and this is the answer to that, too.

> [!WARNING]
> **This opens the answers, and it stops nobody.** A page on another website can still send a request, and sometimes the cookie of your reader comes with it. So nothing on this router may act for somebody who is signed in. How to do that safely is [further down](#take-something-in).

## Send pictures in the right size

Nobody wants to load a photo of ten megabytes into a list on a phone. So `public` asks for a rendition, which is a copy in the size you need: `s.Cover.Rendition("fill-640x420|format-webp")`. It takes the same [filters](../tutorial/pictures/index.md#ask-for-a-size) as a template, and gives you all that an app has to know:

```json
"cover": {
  "url": "http://localhost:8080/media/images/renditions/….webp",
  "alt": "The harbour at dawn",
  "width": 640,
  "height": 420
}
```

With the width and the height, an app keeps the place free until the picture is there. If somebody has set a [focal point](../tutorial/pictures/index.md#keep-what-matters-in-view), there is also a `focus`, such as `"63% 40%"`. It is for a front end that crops the picture once more, and just what `object-position` wants.

A single story has room for a larger one:

```go {file="answers.go" at="below story.Body ="}
	story.Cover, _ = s.Cover.Rendition("width-1600|format-webp")
	story.Cover.URL = whole(request, story.Cover.URL)
```

When the address is all you need, `s.Cover.URL("width-1600")` is shorter. Without a filter, both give you the original. An SVG has the same address in every size, because it is always the original.

## Send blocks instead of HTML

A front end in React or Vue may want to draw every block with a component of its own. `Blocks` has them, and `Encode` turns one into JSON. Texts and pictures refer to something else, so these two need a hand:

```go {file="blocks.go"}
package main

import (
	"gotail.org"
	"gotail.org/core/media"
	"gotail.org/core/richtext"
	"gotail.org/core/streamfield"
	"gotail.org/core/streamfield/blocks"

	"harbour/models"
)

type blockJSON struct {
	Type  string `json:"type"`
	Value any    `json:"value"`
}

func blocksOf(request *gotail.Request, s models.Story) []blockJSON {
	answer := []blockJSON{}
	for _, block := range s.Body.Blocks() {
		var value any
		switch b := block.(type) {
		case *blocks.RichTextBlock:
			text := richtext.RichText(b.HTML)
			value = whole(request, string(text.HTML()))
		case *blocks.ImageChooserBlock:
			image := media.ImageRef(b.ImageID)
			picture, _ := image.Rendition("max-1200x1200")
			picture.URL = whole(request, picture.URL)
			value = picture
		default:
			value, _ = streamfield.Encode(block)
		}
		answer = append(answer, blockJSON{block.Type(), value})
	}
	return answer
}
```

`storyJSON` gets a field for them, and `complete` fills it:

```go {file="stories.go" at="below omitempty"}
	Blocks  []blockJSON `json:"blocks,omitempty"`
```

```go {file="answers.go" at="below story.Body ="}
	story.Blocks = blocksOf(request, s)
```

A quote arrives as `{"type": "block_quote", "value": {"content": "…", "citation": "…"}}`, and a picture just like the cover.

A chosen page or document is stored as its ID, and a chosen snippet as `{"snippet_type": "authors", "snippet_id": 7}`. Read it with GORM, as `single` does.

## Take something in

Readers of the app write letters, too. As a snippet type they are in the admin without another line:

```go {file="models/letter.go"}
package models

import (
	"time"

	"gorm.io/gorm"
)

type Letter struct {
	ID       uint      `json:"id"`
	Name     string    `json:"name"`
	Message  string    `json:"message" gorm:"type:text"`
	Received time.Time `json:"received"`

	DeletedAt gorm.DeletedAt `json:"-"`
}

func (Letter) TableName() string    { return "letters" }
func (Letter) DisplayName() string  { return "Letters" }
func (Letter) ListFields() []string { return []string{"Name", "Received"} }
```

```go {file="main.go" at="below registerAPI(app)"}
	app.RegisterSnippet(&models.Letter{})
```

This is the answer to a letter:

```go {file="letters.go"}
package main

import (
	"encoding/json"
	"io"
	"net/http"
	"time"

	"gotail.org"

	"harbour/models"
)

func take(request *gotail.Request) (int, any) {
	var letter models.Letter
	body := io.LimitReader(request.HTTP().Body, 64<<10)
	err := json.NewDecoder(body).Decode(&letter)
	if err != nil || letter.Name == "" || letter.Message == "" {
		return problem(http.StatusBadRequest, "A letter has a name and a message.")
	}
	letter.ID, letter.Received = 0, time.Now() // whatever was sent
	if request.DB().Create(&letter).Error != nil {
		return problem(http.StatusInternalServerError, "Please try again later.")
	}
	return http.StatusCreated, letter
}
```

And this is its route, beside the others in `registerAPI`:

```go {file="api.go" at="below showStory)" for="net/http"}
	router.HandleFunc("POST /api/letters", takeLetter)
```

```go {file="api.go" at="at the end" for="net/http"}
func takeLetter(w http.ResponseWriter, r *http.Request) {
	status, answer := take(gotail.RequestOf(r))
	send(w, status, answer)
}
```

```go {file="api.go" at="below showStory)" for="Gin"}
	router.POST("/api/letters", takeLetter)
```

```go {file="api.go" at="at the end" for="Gin"}
func takeLetter(c *gin.Context) {
	c.JSON(take(gotail.RequestOf(c.Request)))
}
```

```go {file="api.go" at="below showStory)" for="chi"}
	router.Post("/api/letters", takeLetter)
```

```go {file="api.go" at="at the end" for="chi"}
func takeLetter(w http.ResponseWriter, r *http.Request) {
	status, answer := take(gotail.RequestOf(r))
	send(w, status, answer)
}
```

```go {file="api.go" at="below showStory)" for="Echo"}
	router.POST("/api/letters", takeLetter)
```

```go {file="api.go" at="at the end" for="Echo"}
func takeLetter(c *echo.Context) error {
	return c.JSON(take(gotail.RequestOf(c.Request())))
}
```

```sh
curl -d '{"name":"Tomas","message":"I saw a whale."}' \
  http://localhost:8080/api/letters
```

In PowerShell that is:

```powershell
irm http://localhost:8080/api/letters -Method Post `
  -Body '{"name":"Tomas","message":"I saw a whale."}'
```

The whole world can write now, programs included. Before you go live, limit how often one address may do it. Your proxy can, and there is a middleware for most routers, such as [httprate](https://github.com/go-chi/httprate) for chi and Go's own.

What acts for somebody who is signed in must not be open. Put such routes on a router of their own, and let Go make sure that it was your own page that asked, as GoTail does for the [forms](forms.md) on pages:

```go
protected := http.NewCrossOriginProtection().Handler(office)
app.Mux().Handle("/office/", protected)
```

There, `gotail.RequestOf(r).User()` is who has signed in, or `nil`. Your editors need no second account for it. But the [members](forms.md) of your site sign in the same way, so always ask what somebody may do:

```go
user := gotail.RequestOf(r).User()
if user == nil || !rbac.PermSnippetEdit.Allows(user.Base()) {
	http.Error(w, "This is for the office.", http.StatusForbidden)
	return
}
```

Your own permissions work here, too: see [Check it anywhere else](permissions.md#check-it-anywhere-else).

## Only for partners

Some answers are not for everybody. Partners send a key, and the keys are snippets, so that somebody in the office can hand one out or take it back:

```go {file="models/partner.go"}
package models

import (
	"crypto/rand"

	"gorm.io/gorm"
)

type Partner struct {
	ID   uint
	Name string `json:"name"`
	Key  string `json:"key" gorm:"uniqueIndex"`

	DeletedAt gorm.DeletedAt `json:"-"`
}

func (Partner) TableName() string    { return "partners" }
func (Partner) DisplayName() string  { return "Partners" }
func (Partner) ListFields() []string { return []string{"Name"} }

// Defaults puts a new key into every new form.
func (Partner) Defaults() map[string]any {
	return map[string]any{"key": rand.Text()}
}
```

```go {file="main.go" at="below registerAPI(app)"}
	app.RegisterSnippet(&models.Partner{})
```

```go {file="partners.go"}
package main

import (
	"net/http"
	"strings"

	"gotail.org"

	"harbour/models"
)

func isKnown(request *gotail.Request) (int, any) {
	sent := request.HTTP().Header.Get("Authorization")
	key, _ := strings.CutPrefix(sent, "Bearer ")
	var found []models.Partner
	err := request.DB().Limit(1).Find(&found, "key = ?", key).Error
	if err != nil {
		return problem(http.StatusInternalServerError, "Please try again later.")
	}
	if key == "" || len(found) == 0 {
		return problem(http.StatusUnauthorized, "This key is not known.")
	}
	return http.StatusOK, nil
}
```

A middleware asks for the key, and the route has it in front:

```go {file="api.go" at="below showStory)" for="net/http"}
	partners := partnersOnly(http.HandlerFunc(listStories))
	router.Handle("GET /api/partners/stories", partners)
```

```go {file="api.go" at="at the end" for="net/http"}
func partnersOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		status, answer := isKnown(gotail.RequestOf(r))
		if answer != nil {
			send(w, status, answer)
			return
		}
		next.ServeHTTP(w, r)
	})
}
```

```go {file="api.go" at="below showStory)" for="Gin"}
	router.GET("/api/partners/stories", partnersOnly, listStories)
```

```go {file="api.go" at="at the end" for="Gin"}
func partnersOnly(c *gin.Context) {
	status, answer := isKnown(gotail.RequestOf(c.Request))
	if answer != nil {
		c.AbortWithStatusJSON(status, answer)
	}
}
```

```go {file="api.go" at="below showStory)" for="chi"}
	router.With(partnersOnly).Get("/api/partners/stories", listStories)
```

```go {file="api.go" at="at the end" for="chi"}
func partnersOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		status, answer := isKnown(gotail.RequestOf(r))
		if answer != nil {
			send(w, status, answer)
			return
		}
		next.ServeHTTP(w, r)
	})
}
```

```go {file="api.go" at="below showStory)" for="Echo"}
	router.GET("/api/partners/stories", listStories, partnersOnly)
```

```go {file="api.go" at="at the end" for="Echo"}
func partnersOnly(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c *echo.Context) error {
		status, answer := isKnown(gotail.RequestOf(c.Request()))
		if answer != nil {
			return c.JSON(status, answer)
		}
		return next(c)
	}
}
```

```sh
curl -H "Authorization: Bearer KEY" \
  http://localhost:8080/api/partners/stories
```

In PowerShell that is:

```powershell
irm http://localhost:8080/api/partners/stories `
  -Headers @{Authorization = "Bearer KEY"}
```

Everybody who may see snippets in the admin can read the keys there. And don't put one into a web page: there it is a key for the whole world.

## Leave your router in front

So far GoTail stands in front and passes on `/api/`. When your program already has a router with routes everywhere, it can be the other way round. The router hands over what it does not know, and the admin, the pictures and your pages come from GoTail:

```go {file="front.go" for="net/http"}
package main

import (
	"net/http"

	"gotail.org"
)

func front(app *gotail.App) http.Handler {
	router := http.NewServeMux()
	// your own routes
	router.Handle("/", app.Handler())
	return router
}
```

```go {file="front.go" for="Gin"}
package main

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"gotail.org"
)

func front(app *gotail.App) http.Handler {
	router := gin.Default()
	// your own routes
	router.NoRoute(func(c *gin.Context) {
		c.Status(http.StatusOK) // or Gin sends its 404 along
		app.Handler().ServeHTTP(c.Writer, c.Request)
	})
	return router
}
```

```go {file="front.go" for="chi"}
package main

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"gotail.org"
)

func front(app *gotail.App) http.Handler {
	router := chi.NewRouter()
	// your own routes
	router.NotFound(app.Handler().ServeHTTP)
	return router
}
```

```go {file="front.go" for="Echo"}
package main

import (
	"net/http"

	"github.com/labstack/echo/v5"

	"gotail.org"
)

func front(app *gotail.App) http.Handler {
	router := echo.New()
	// your own routes
	router.Any("/*", echo.WrapHandler(app.Handler()))
	return router
}
```

In `main.go`, `app.RunWith("localhost:8080", front(app))` takes the place of `app.Run`. It does the same, with your router in front. The routes of `registerAPI` can then move to your own, and the line `registerAPI(app)` goes.

If you start an `http.Server` of your own instead, call `app.StartJobs()` after `app.Setup()`. It publishes pages at the time that was set for them and cleans up what is too old, which `Run` and `RunWith` do by themselves.

> [!TIP]
> **Do you want a description of your API?** [Huma](https://huma.rocks/) writes it as OpenAPI from your Go types, with a page to try it out. It works on all of these routers, and on `app.Mux()`.

## Make it a program of its own

Your API can also be a second program, on another server if you like. It needs only your `models` folder and the same database:

```go
package main

import (
	"encoding/json"
	"log"
	"net/http"
	"os"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"

	"harbour/models"
)

const site = "https://harbour.example"

func main() {
	db, err := gorm.Open(postgres.Open(os.Getenv("DATABASE_URL")))
	if err != nil {
		log.Fatal(err)
	}
	http.HandleFunc("GET /stories", func(w http.ResponseWriter, r *http.Request) {
		var stories []models.Story
		db.Where("live").Order("date DESC").Limit(20).Find(&stories)
		list := []map[string]string{}
		for _, s := range stories {
			cover, _ := s.Cover.URL("width-640")
			list = append(list, map[string]string{
				"title": s.Title, "address": site + s.URL(), "cover": site + cover,
			})
		}
		json.NewEncoder(w).Encode(list)
	})
	log.Fatal(http.ListenAndServe("localhost:8090", nil))
}
```

Everything in [Your content in Go](code.md#create-a-page) works here as well, only with `db` instead of `app.DB()`. Your site and its search show at once what the API saves.

- Addresses have no `https://…` in front, because only your site knows its [BaseURL](../reference/configuration.md#baseurl).
- Only your site can store files. Send a new picture, or another file for one, to a route there. When the API deletes a picture or brings it back, the file follows within a minute, and the search within an hour.
- Your [signals](../reference/signals.md) run in the program that registers them. If both need one, register it in both.
- Authors and other snippets that the API saves call no signals, and show on your pages within a minute.
- `db.Where("authors", ada)` finds pages here, too. For snippets and everything else, add one line after `gorm.Open`: `db.Use(core.Plugin{})`, from `gotail.org/core`.
- After you have changed a struct, start your site first: it makes the new columns.
- `story.Parent()` needs to know the types of other pages: call `page.RegisterPageType(&models.HomePage{})` once.

## When the website is somewhere else

A front end in Next.js or Nuxt can show everything, and GoTail only keeps the content, as a headless CMS. Then no page type needs a template: `TemplatePath` returns `""`, `GetContext` goes, and `/` is free.

Give both one address, and there are no other websites to open anything for. The [web server in front](../tutorial/online/index.md#let-your-readers-in) passes on what is GoTail's:

```nginx {file="/etc/nginx/sites-enabled/default" at="in place of location /" for="nginx"}
location / {
	proxy_pass http://127.0.0.1:3000;
	proxy_set_header Host $host;
}

location ~ ^/(admin|media|static|api)(/|$) {
	proxy_pass http://127.0.0.1:8080;
	proxy_set_header Host $host;
	proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
}
```

```caddy {file="/etc/caddy/Caddyfile" for="Caddy"}
YOUR_DOMAIN {
	@gotail path /admin /admin/* /media/* /static/* /api/*
	reverse_proxy @gotail localhost:8080
	reverse_proxy localhost:3000
}
```

```apache {file="/etc/apache2/sites-enabled/000-default-le-ssl.conf" at="in place of ProxyPass" for="Apache"}
ProxyPass /admin http://127.0.0.1:8080/admin
ProxyPass /media http://127.0.0.1:8080/media
ProxyPass /static http://127.0.0.1:8080/static
ProxyPass /api http://127.0.0.1:8080/api
ProxyPass / http://127.0.0.1:3000/
```

On your own computer, the server that your front end runs on can do the same. With Vite:

```js
const gotail = "http://localhost:8080";

export default {
  server: {
    port: 3000,
    proxy: { "/admin": gotail, "/media": gotail, "/static": gotail, "/api": gotail },
  },
};
```

Next.js calls this `rewrites`, and Nuxt `routeRules`. Everything is then at `http://localhost:3000`, the admin too. If you have set [BaseURL](../reference/configuration.md#baseurl), that is its value there.

Your editors can see a page there while they write it: [Previews](previews/index.md#with-a-front-end-of-your-own).

A static site has to be built again whenever a page changes. Netlify, Vercel and Cloudflare have an address that starts a build, and a [webhook](webhooks.md) can call it.
