---
title: Extend the admin
description: Your name on it, a button of yours in it, and an answer from your own Go code.
meta:
  title: "Customize the admin: logo, colors, buttons"
  description: Put your own name, logo and colors on the admin, then add a button that asks a route in Go and downloads the selected stories as a CSV file.
weight: 12
also: theme brand white label colours colors css button plugin
thing: puzzle
things: [paint, server, button, cog, puzzle]
---

The admin is yours, too. It can carry your name and your colors, and a script can add buttons, screens and cards. In this guide it gets a button that downloads stories as a table.

## Your name and your logo

Two settings, and nobody sees a rabbit in the admin any more:

```go {file="main.go" at="below BaseURL:"}
		AdminName: "Harbour Desk",
		AdminLogo: "/static/anchor.svg",
```

The logo is a file in your `static` folder. Take this one for a start:

[anchor.svg](anchor.svg)

It is on the dark sidebar and on the white sign-in screen, so a logo needs a color that you can see on both. In the admin it is also the icon in the tab of the browser. Your site has the rabbit there until you put a `favicon.ico` into `static`.

For more than that, a style sheet of yours is loaded after the admin's own:

```go {file="main.go" at="below AdminLogo:"}
		AdminStyles:  []string{"/static/admin.css"},
		AdminScripts: []string{"/static/admin.js"},
```

```css {file="static/admin.css"}
:root { --accent: #c2255c; }
```

## An answer from Go

The button needs somebody to ask. This route is behind the sign-in of the admin, and only for accounts that may see pages:

```go {file="export.go"}
package main

import (
	"encoding/csv"
	"net/http"

	"gotail.org"
	"gotail.org/core/rbac"

	"harbour/models"
)

func registerExport(app *gotail.App) {
	app.RegisterAdminRoute("GET stories", rbac.PermPageView, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var stories []models.Story
		err := app.DB().Where("id IN ?", r.URL.Query()["id"]).Order("date DESC").Find(&stories).Error
		if err != nil {
			http.Error(w, "The stories could not be read.", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="stories.csv"`)
		table := csv.NewWriter(w)
		table.Write([]string{"Title", "Date", "Address"})
		for _, s := range stories {
			table.Write([]string{s.Title, s.Date.Format("2006-01-02"), s.AbsoluteURL()})
		}
		table.Flush()
	}))
}
```

It needs a call in `main.go`, before `app.Setup()`:

```go {file="main.go" at="above // Setup creates"}
	registerExport(app)

```

The addresses in the table are complete as soon as your program knows its [BaseURL](../../reference/configuration.md#baseurl).

## A button that asks

```js {file="static/admin.js"}
gotailAdmin.registerPageAction({
  key: "download",
  label: "Download as a table",
  place: ["toolbar", "row"],
  types: ["models.Story"],
  run({ pages }) {
    const ids = pages.map((page) => "id=" + page.id).join("&");
    location.href = "/admin/api/ext/stories?" + ids;
  },
});
```

Select some stories in the list, and the button is there. `toolbar` is the bar above selected rows, `row` the buttons of a single one, and `form` would be the bar below a page.

## What else a script can do

- a screen of its own with an entry in the sidebar,
- a card on the dashboard,
- an editor for a block or for a kind of field,
- a button in the text editor,
- something of yours whenever a screen opens or a page is saved.

All of it is in [Admin scripts](../../reference/admin-scripts.md). To run Go code when content changes, there are [signals](../../reference/signals.md).

## As a package for others

A Go package can bring its script along, so that nobody has to copy files:

```go
//go:embed download.js
var script []byte

func Register(app *gotail.App) {
	app.RegisterAdminScript("download.js", script)
}
```

Whoever wants the button imports your package and calls `Register(app)`.
