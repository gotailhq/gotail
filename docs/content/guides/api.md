---
title: An API of your own
description: JSON next to your pages, for an app, a front end or somebody else's program.
weight: 6
also: rest json public endpoint headless decoupled cors preflight openapi swagger huma react vue next mobile token bearer key router gin chi echo runwith nethttp servemux middleware
thing: braces
things: [paper, stamp, frame, block, pencil, key, braces, radish]
routers: true
---

An API is a few routes of your own next to your pages. Write them with the router you like: GoTail takes any `http.Handler`. The addresses below `/admin/api/` belong to the admin and change with it, so build yours beside them.

## Decide what others see

Don't send your models as they are. A story has fields that are nobody's business, its picture is only a number in it, and an app breaks when you rename a field. A struct of its own is the promise you give:

```go {file="stories.go"}
package main

import (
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

func newest(request *gotail.Request, page int) ([]storyJSON, error) {
	var stories []models.Story
	online := request.DB().Where("live").Order("date DESC, id DESC")
	err := online.Limit(20).Offset(20 * max(page-1, 0)).Find(&stories).Error
	answer := []storyJSON{}
	for _, s := range stories {
		answer = append(answer, public(request, s))
	}
	return answer, err
}

func find(request *gotail.Request, id string) (storyJSON, error) {
	var story models.Story
	err := request.DB().Where("live AND id = ?", id).First(&story).Error
	if err != nil {
		return storyJSON{}, err
	}
	answer := public(request, story)
	answer.Body = whole(request, string(story.Body.HTML()))
	return answer, nil
}

func problem(why string) map[string]string {
	return map[string]string{"error": why}
}
```

`live` is the important word in both queries: without it, your drafts are public.

An app is not on your site, so `/media/crane.jpg` leads nowhere there. `whole` puts your address in front, as soon as your program knows its [BaseURL](../reference/configuration.md#baseurl).

## Answer with it

`gotail.RequestOf` makes the request of GoTail out of the one that your router has. The rest is up to the router:

```go {file="api.go" for="net/http"}
package main

import (
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/gotailhq/gotail"
)

func registerAPI(app *gotail.App) {
	router := http.NewServeMux()
	router.HandleFunc("GET /api/stories", listStories)
	router.HandleFunc("GET /api/stories/{id}", showStory)
	app.Mux().Handle("/api/", router)
}

func listStories(w http.ResponseWriter, r *http.Request) {
	page, _ := strconv.Atoi(r.FormValue("page"))
	stories, err := newest(gotail.RequestOf(r), page)
	if err != nil {
		send(w, http.StatusInternalServerError, problem("Please try again later."))
		return
	}
	send(w, http.StatusOK, stories)
}

func showStory(w http.ResponseWriter, r *http.Request) {
	story, err := find(gotail.RequestOf(r), r.PathValue("id"))
	if err != nil {
		send(w, http.StatusNotFound, problem("There is no such story."))
		return
	}
	send(w, http.StatusOK, story)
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
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/gotailhq/gotail"
)

func registerAPI(app *gotail.App) {
	router := gin.Default()
	router.GET("/api/stories", listStories)
	router.GET("/api/stories/:id", showStory)
	app.Mux().Handle("/api/", router)
}

func listStories(c *gin.Context) {
	page, _ := strconv.Atoi(c.Query("page"))
	stories, err := newest(gotail.RequestOf(c.Request), page)
	if err != nil {
		c.JSON(http.StatusInternalServerError, problem("Please try again later."))
		return
	}
	c.JSON(http.StatusOK, stories)
}

func showStory(c *gin.Context) {
	story, err := find(gotail.RequestOf(c.Request), c.Param("id"))
	if err != nil {
		c.JSON(http.StatusNotFound, problem("There is no such story."))
		return
	}
	c.JSON(http.StatusOK, story)
}
```

```go {file="api.go" for="chi"}
package main

import (
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	"github.com/gotailhq/gotail"
)

func registerAPI(app *gotail.App) {
	router := chi.NewRouter()
	router.Get("/api/stories", listStories)
	router.Get("/api/stories/{id}", showStory)
	app.Mux().Handle("/api/", router)
}

func listStories(w http.ResponseWriter, r *http.Request) {
	page, _ := strconv.Atoi(r.FormValue("page"))
	stories, err := newest(gotail.RequestOf(r), page)
	if err != nil {
		send(w, http.StatusInternalServerError, problem("Please try again later."))
		return
	}
	send(w, http.StatusOK, stories)
}

func showStory(w http.ResponseWriter, r *http.Request) {
	story, err := find(gotail.RequestOf(r), chi.URLParam(r, "id"))
	if err != nil {
		send(w, http.StatusNotFound, problem("There is no such story."))
		return
	}
	send(w, http.StatusOK, story)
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
	"net/http"
	"strconv"

	"github.com/labstack/echo/v5"

	"github.com/gotailhq/gotail"
)

func registerAPI(app *gotail.App) {
	router := echo.New()
	router.GET("/api/stories", listStories)
	router.GET("/api/stories/:id", showStory)
	app.Mux().Handle("/api/", router)
}

func listStories(c *echo.Context) error {
	page, _ := strconv.Atoi(c.QueryParam("page"))
	stories, err := newest(gotail.RequestOf(c.Request()), page)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, problem("Please try again later."))
	}
	return c.JSON(http.StatusOK, stories)
}

func showStory(c *echo.Context) error {
	story, err := find(gotail.RequestOf(c.Request()), c.Param("id"))
	if err != nil {
		return c.JSON(http.StatusNotFound, problem("There is no such story."))
	}
	return c.JSON(http.StatusOK, story)
}
```

```go {file="main.go" at="above // Setup creates"}
	registerAPI(app)

```

`http://localhost:8080/api/stories` lists the newest twenty, `?page=2` the next ones, and `/api/stories/7` is a single story with its text. Your router sees the whole address, so its routes begin with `/api` as well.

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

That never sends anybody's cookies along, so no other website can ask in the name of your reader. Browsers also ask with `OPTIONS` before they send some JSON, and this is the answer to that, too.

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

Give `storyJSON` a field `Blocks []blockJSON`, and fill it in `find`. A quote arrives as `{"type": "block_quote", "value": {"content": "…", "citation": "…"}}`.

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

```go {file="main.go" at="below registerAPI(app)"}
	app.RegisterSnippet(&models.Letter{})
```

The route goes to the others in `registerAPI`, and its function into a file of its own:

```go {file="api.go" at="below showStory)" for="net/http"}
	router.HandleFunc("POST /api/letters", takeLetter)
```

```go {file="letters.go" for="net/http"}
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
		send(w, http.StatusBadRequest, problem("A letter has a name and a message."))
		return
	}
	letter.ID, letter.Received = 0, time.Now() // whatever was sent
	if gotail.RequestOf(r).DB().Create(&letter).Error != nil {
		send(w, http.StatusInternalServerError, problem("Please try again later."))
		return
	}
	send(w, http.StatusCreated, letter)
}
```

```go {file="api.go" at="below showStory)" for="Gin"}
	router.POST("/api/letters", takeLetter)
```

```go {file="letters.go" for="Gin"}
package main

import (
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/gotailhq/gotail"

	"harbour/models"
)

func takeLetter(c *gin.Context) {
	var letter models.Letter
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 64<<10)
	if c.ShouldBindJSON(&letter) != nil || letter.Name == "" || letter.Message == "" {
		c.JSON(http.StatusBadRequest, problem("A letter has a name and a message."))
		return
	}
	letter.ID, letter.Received = 0, time.Now() // whatever was sent
	if gotail.RequestOf(c.Request).DB().Create(&letter).Error != nil {
		c.JSON(http.StatusInternalServerError, problem("Please try again later."))
		return
	}
	c.JSON(http.StatusCreated, letter)
}
```

```go {file="api.go" at="below showStory)" for="chi"}
	router.Post("/api/letters", takeLetter)
```

```go {file="letters.go" for="chi"}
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
		send(w, http.StatusBadRequest, problem("A letter has a name and a message."))
		return
	}
	letter.ID, letter.Received = 0, time.Now() // whatever was sent
	if gotail.RequestOf(r).DB().Create(&letter).Error != nil {
		send(w, http.StatusInternalServerError, problem("Please try again later."))
		return
	}
	send(w, http.StatusCreated, letter)
}
```

```go {file="api.go" at="below showStory)" for="Echo"}
	router.POST("/api/letters", takeLetter, middleware.BodyLimit(64<<10))
```

```go {file="letters.go" for="Echo"}
package main

import (
	"net/http"
	"time"

	"github.com/labstack/echo/v5"

	"github.com/gotailhq/gotail"

	"harbour/models"
)

func takeLetter(c *echo.Context) error {
	var letter models.Letter
	if c.Bind(&letter) != nil || letter.Name == "" || letter.Message == "" {
		return c.JSON(http.StatusBadRequest, problem("A letter has a name and a message."))
	}
	letter.ID, letter.Received = 0, time.Now() // whatever was sent
	if gotail.RequestOf(c.Request()).DB().Create(&letter).Error != nil {
		return c.JSON(http.StatusInternalServerError, problem("Please try again later."))
	}
	return c.JSON(http.StatusCreated, letter)
}
```

What acts for somebody who is signed in must not be open. Put such routes on a router of their own, and let Go make sure that it was your own page that asked, as GoTail does for the [forms](forms.md) on pages:

```go
app.Mux().Handle("/office/", http.NewCrossOriginProtection().Handler(office))
```

There, `gotail.RequestOf(r).User()` is who has signed in to the admin, or `nil`. So your editors need no second account.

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

```go {file="main.go" at="below registerAPI(app)"}
	app.RegisterSnippet(&models.Partner{})
```

```go {file="partners.go"}
package main

import (
	"strings"

	"github.com/gotailhq/gotail"

	"harbour/models"
)

func isPartner(request *gotail.Request, authorization string) bool {
	key, _ := strings.CutPrefix(authorization, "Bearer ")
	var found []models.Partner
	request.DB().Where("key = ?", key).Limit(1).Find(&found)
	return key != "" && len(found) > 0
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
		if !isPartner(gotail.RequestOf(r), r.Header.Get("Authorization")) {
			send(w, http.StatusUnauthorized, problem("This key is not known."))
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
	if !isPartner(gotail.RequestOf(c.Request), c.GetHeader("Authorization")) {
		c.AbortWithStatusJSON(http.StatusUnauthorized, problem("This key is not known."))
	}
}
```

```go {file="api.go" at="below showStory)" for="chi"}
	router.With(partnersOnly).Get("/api/partners/stories", listStories)
```

```go {file="api.go" at="at the end" for="chi"}
func partnersOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isPartner(gotail.RequestOf(r), r.Header.Get("Authorization")) {
			send(w, http.StatusUnauthorized, problem("This key is not known."))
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
		authorization := c.Request().Header.Get("Authorization")
		if !isPartner(gotail.RequestOf(c.Request()), authorization) {
			return c.JSON(http.StatusUnauthorized, problem("This key is not known."))
		}
		return next(c)
	}
}
```

```sh
curl -H "Authorization: Bearer KEY" http://localhost:8080/api/partners/stories
```

Everybody who may see snippets in the admin can read the keys there. And don't put one into a web page: there it is a key for the whole world.

## Leave your router in front

So far GoTail stands in front and passes on `/api/`. When your program already has a router with routes everywhere, it can be the other way round. The router hands over what it does not know, and the admin, the pictures and your pages come from GoTail:

```go {file="front.go" for="net/http"}
package main

import (
	"net/http"

	"github.com/gotailhq/gotail"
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

	"github.com/gotailhq/gotail"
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

	"github.com/gotailhq/gotail"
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

	"github.com/gotailhq/gotail"
)

func front(app *gotail.App) http.Handler {
	router := echo.New()
	// your own routes
	router.Any("/*", echo.WrapHandler(app.Handler()))
	return router
}
```

In `main.go`, `app.RunWith("localhost:8080", front(app))` takes the place of `app.Run`. It does the same, with your router in front.

> [!TIP]
> **Do you want a description of your API?** [Huma](https://huma.rocks/) writes it as OpenAPI from your Go types, with a page to try it out. It works on all of these routers, and on `app.Mux()`.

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
