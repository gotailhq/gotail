---
title: The admin without pages
description: For a shop, a booking tool, or any Go program that needs a place to edit its tables.
weight: 7
also: pageless snippets only crud back office backoffice dashboard models tables existing database sidebar menu icon direct django admin
thing: key
things: [block, frame, pencil, paper, braces, key]
---

Not everything is a page. A shop has products and orders, a harbour has berths. If that is all you have, register only [snippets](../../tutorial/authors/index.md), and GoTail is the admin for your tables.

## Start with your tables

A model becomes a part of the admin with two methods, `TableName` and `DisplayName`:

```go {file="shop/product.go"}
package main

import (
	"github.com/gotailhq/gotail/core/media"
	"github.com/gotailhq/gotail/core/snippet"
)

type Product struct {
	ID      uint
	Name    string         `json:"name"`
	Price   float64        `json:"price" gotail:"min=0,step=0.01"`
	InStock bool           `json:"in_stock"`
	Picture media.ImageRef `json:"picture"`
}

func (Product) TableName() string   { return "products" }
func (Product) DisplayName() string { return "Products" }

func (Product) ListFields() []string {
	return []string{"Name", "Price", "InStock"}
}

func (Product) Meta() snippet.SnippetMeta {
	return snippet.SnippetMeta{
		Direct:      true,
		Icon:        "icons/box.svg",
		Description: "What is on the shelves.",
	}
}
```

```go {file="shop/main.go"}
package main

import (
	"fmt"
	"log"
	"net/http"
	"os"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"github.com/gotailhq/gotail"
)

func main() {
	db, err := gorm.Open(sqlite.Open("shop.db"), &gorm.Config{})
	if err != nil {
		log.Fatal(err)
	}
	app, err := gotail.New(gotail.Config{
		DB:        db,
		SiteName:  "The Rope Shop",
		SecretKey: os.Getenv("SECRET_KEY"),
	})
	if err != nil {
		log.Fatal(err)
	}

	app.RegisterSnippet(&Product{})
	app.Setup()

	app.Mux().HandleFunc("GET /{$}", listProducts)
	log.Fatal(app.Run("localhost:8080"))
}

func listProducts(w http.ResponseWriter, r *http.Request) {
	var products []Product
	gotail.GetApp().DB().Where("in_stock").Order("name").Find(&products)
	for _, p := range products {
		fmt.Fprintf(w, "%s: %.2f\n", p.Name, p.Price)
	}
}
```

There is no page type, and that is the whole trick. Pages, sites and redirects are gone from the admin, and the dashboard counts your products and lists who changed what:

![The dashboard of a rope shop. The sidebar has products, orders and makers, cards count them, and below is what was edited last.](admin.webp)

## Put it into the sidebar

`Direct` gives a type an entry of its own in the sidebar. The others share the entry **Snippets**, which disappears when all of them are direct.

- They stand in the order in which you register them.
- `Icon` is an SVG or a PNG in your `static` folder: `icons/box.svg` is `static/icons/box.svg`. The sidebar is always dark, so take a light gray such as `#a1a1aa`.
- `Description` is the line below the title of the list.

## Shape the list and the form

These methods are optional as well:

| Method | What it decides |
|---|---|
| `ListFields() []string` | The columns of the list. The first one is the name of an entry. |
| `SearchFields() []string` | Where the search of the list looks, if not in its columns |
| `EditFields() []snippet.FieldGroup` | Groups of fields in the form, each with a title |
| `Defaults() map[string]any` | What a new entry starts with |

Which field gets which control is in [Fields and tags](../../reference/fields-and-tags.md). An entry can also have [blocks](../../guides/blocks.md), and refer to entries of another type with a `snippet.Ref`.

## Show something at /

`/` and everything else that is not below `/admin/`, `/media/` or `/static/` is yours. Write HTML with a template, as a site does:

```go
site.Render(w, r, "templates/shop.html", products)
```

Or answer with JSON: [An API of your own](../../guides/api.md) works the same way, only that `request.Site()` is empty without pages. Take the start of an address from `request.Config().BaseURL`.

## Move into a program that is already there

The router that you have can go on as before, with GoTail in front of it. That works with Go's own mux, with Gin, chi and Echo:

```go
app.Mux().Handle("/", router)
```

Or the other way round, when your router has to stay in front:

```go
for _, path := range []string{"/admin/", "/media/", "/static/"} {
	mux.Handle(path, app.Handler())
}
log.Fatal(app.RunWith("localhost:8080", mux))
```

How Gin, chi and Echo do that is in [An API of your own](../../guides/api.md#leave-your-router-in-front).

It can use your database, too. GoTail's own tables all start with `gotail_`, so it does not mind that you have `users` already. For a table of yours, `Setup` adds the columns that your model has and the table has not, and gives the others the types of the model. It never deletes one.

People sign in to the admin with accounts of its own. Your customers stay in your table.

## Decide who may do what

[Permissions](../../guides/permissions.md) work as on any site, except that there is nothing about pages in the form of a group. Those for snippets count for all your types: who may edit products may edit orders.

For more than editing, such as sending an invoice, give the admin a [button of your own](../../guides/extend.md) and a permission to go with it. A [signal](../../reference/signals.md) runs your code when somebody saves an entry in the admin.
