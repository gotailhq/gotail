---
title: The admin without pages
description: For a shop, a booking tool, or any Go program that needs a place to edit its tables.
meta:
  title: Golang admin panel for your GORM models
  description: Have a shop, a booking tool or a program with tables of its own? Use GoTail as the admin for them, next to net/http, Gin, chi or Echo routes.
weight: 9
project: any
also: pageless snippets only crud back office backoffice dashboard models tables existing database sidebar menu icon direct django admin
thing: clipboard
things: [braces, label, clipboard, browser, puzzle, barrel, key]
---

Not everything is a page. A shop has products and orders, a harbour has berths. If that is all you have, register only [snippets](../../tutorial/authors/index.md), and GoTail is the admin for your tables.

## Start with your tables

A model becomes a part of the admin with two methods, `TableName` and `DisplayName`:

```go {file="shop/product.go"}
package main

import (
	"gorm.io/gorm"

	"gotail.org/core/media"
	"gotail.org/core/snippet"
)

type Product struct {
	ID      uint
	Name    string          `json:"name"`
	Price   float64         `json:"price" gotail:"min=0,step=0.01"`
	InStock bool            `json:"in_stock"`
	Picture *media.ImageRef `json:"picture"`

	DeletedAt gorm.DeletedAt `json:"-"`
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

`DeletedAt` is not in the form. It gives your shop a trash bin: what somebody deletes goes there first, pictures and documents as well. Without this line it would be gone right away.

```go {file="shop/main.go"}
package main

import (
	"fmt"
	"log"
	"net/http"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"gotail.org"
)

func main() {
	db, err := gorm.Open(sqlite.Open("shop.db"), &gorm.Config{})
	if err != nil {
		log.Fatal(err)
	}
	app, err := gotail.New(gotail.Config{
		DB:        db,
		SiteName:  "The Rope Shop",
		SecretKey: "YOUR_SECRET_KEY",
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

`gotail secret` prints a long random text for the `SecretKey`. The icon belongs in `static/icons`, beside your program. Take this one for a start:

[box.svg](box.svg)

Then run it:

```sh
go mod init shop
go mod tidy
go run .
```

The program prints a link that works once. Open it and create your account.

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
| `ListFields() []string` | The columns of the list |
| `String() string` | What an entry is called everywhere in the admin. By default, that is what is in the first column. |
| `Filters() []snippet.Filter` | What editors can narrow the list by |
| `EditFields() []snippet.FieldGroup` | Groups of fields in the form, each with a title |
| `Defaults() map[string]any` | What a new entry starts with |

An order, for example, can be called after its number and its customer, and not only after one of them:

```go
func (o Order) String() string { return o.Number + ", " + o.Customer }
```

Use only fields of the order itself there, because lists and choosers call `String` for every entry.

A filter for a field offers what fits its type: the [choices](../../reference/fields-and-tags.md#a-type-with-choices), yes or no, a range of days, or a chooser for a reference. A filter with a condition of your own is a switch:

```go
func (Order) Filters() []snippet.Filter {
	return []snippet.Filter{
		{Field: "Status"},
		{Field: "Customer"},
		{Name: "Overdue", Where: overdue},
	}
}

func overdue(db *gorm.DB) *gorm.DB {
	return db.Where("paid = ? AND due < ?", false, time.Now())
}
```

`overdue` is a scope of GORM, so your own code can use it as well: `db.Scopes(overdue).Find(&orders)`. The address of the list has what is chosen, so editors can bookmark it or send it to each other.

The search above the list looks in its columns and in all other texts of an entry, except in fields with the tag [`nosearch`](../../reference/fields-and-tags.md#nosearch). Entries with the word in their name come first.

Which field gets which control is in [Fields and struct tags](../../reference/fields-and-tags.md). An entry can also have [blocks](../../guides/blocks.md).

When an entry belongs to another one, as a product to its maker, write a `snippet.Ref` in place of the bare id. The column stays the same, but in the form it becomes a chooser, and the list shows the name:

```go
MakerID snippet.Ref[Maker] `json:"maker_id" label:"Maker"`
```

## Show something at /

`/` and everything else that is not below `/admin/`, `/media/` or `/static/` is yours. The list above is plain text. With a template it becomes a page:

```go {file="shop/main.go" at="in place of func listProducts"}
func listProducts(w http.ResponseWriter, r *http.Request) {
	var products []Product
	gotail.GetApp().DB().Where("in_stock").Order("name").Find(&products)
	gotail.Render(w, r, "templates/shop.html", products)
}
```

In `shop/main.go`, the import of `fmt` can go.

In the template, `{{.}}` is what you hand over, here the list of products:

```go-html-template {file="shop/templates/shop.html"}
<h1>The Rope Shop</h1>
<ul>
{{range .}}
<li>{{.Picture.HTML "fill-80x80"}} {{.Name}}, {{printf "%.2f" .Price}}</li>
{{end}}
</ul>
```

Or answer with JSON: [An API of your own](../../guides/api.md) works the same way, only that `request.Site()` is empty without pages. Take the start of an address from `request.Config().BaseURL`.

## Move into a program that is already there

The router that you have can go on as before, with GoTail in front of it. That works with Go's own mux, with Gin, chi and Echo:

```go
app.Mux().Handle("/", router)
```

GoTail adds the headers `X-Content-Type-Options`, `Referrer-Policy` and `X-Frame-Options: DENY` to every answer. If another website shows one of your pages in a frame, remove the last one there: `w.Header().Del("X-Frame-Options")`.

Or the other way round, when your router has to stay in front:

```go
for _, path := range []string{"/admin/", "/media/", "/static/"} {
	mux.Handle(path, app.Handler())
}
log.Fatal(app.RunWith("localhost:8080", mux))
```

How Gin, chi and Echo do that is in [An API of your own](../../guides/api.md#leave-your-router-in-front).

Once a page type has a template, `/` belongs to your pages. Your router has to stay in front then, and pass on everything that it does not know.

`/admin/` and `/media/` have to be free. If your program has a `/static/` of its own, name that folder in [StaticDir](../../reference/configuration.md#staticdir), and GoTail serves it, `/favicon.ico` included.

## Use the database that you have

> [!WARNING]
> **Make a backup first.** The first start changes tables. For SQLite, copy the file while no program uses it. For PostgreSQL, take `pg_dump`.

GoTail's own tables all start with `gotail_`, so it does not mind that you have `users` already. People sign in to the admin with accounts of its own, and your customers stay in your table.

A table of yours is touched only when you register its model. Then it follows the model, as with GORM's `AutoMigrate`. Missing columns are added, and none is ever deleted. But a column gets the type of its field, and it loses what the model does not say, such as a default or `not null`.

To keep a column exactly as it is, tell GORM so. This model adds a picture to a table and leaves the rest alone:

```go
type Product struct {
	ID      uint
	Name    string          `json:"name" gorm:"-:migration"`
	Price   float64         `json:"price" gorm:"-:migration"`
	InStock bool            `json:"in_stock" gorm:"-:migration"`
	Picture *media.ImageRef `json:"picture"`
}
```

Three things about the models that you have:

- The primary key has to be a whole number, such as `ID uint`. With any other, the program says so and stops.
- A model with a `DeletedAt`, as `gorm.Model` has one, gets a trash bin. What your program has deleted in the last [30 days](../../reference/configuration.md#trashretentiondays) is in there too. Whatever is older stays in your table, and GoTail leaves it alone.
- The form shows texts, numbers, switches, times, and the types of GoTail. Other fields, such as a `sql.NullTime` or a list, keep their value, but nobody can edit them there.

## Decide who may do what

[Permissions](../../guides/permissions.md) work as on any site, except that there is nothing about pages in the form of a group. Those for snippets count for all your types: who may edit products may edit orders.

For more than editing, such as sending an invoice, give the admin a [button of your own](../../guides/extend/index.md) and a permission to go with it. A [signal](../../reference/signals.md) runs your code when an entry is saved, in the admin or by your own code.
