---
title: Page types
description: What a page type says about itself, and what its template can use.
meta:
  title: Page types and template variables
  description: The methods of a page type, the fields and methods for its template, what a request knows, and the template files that have a name of their own.
layout: reference
weight: 2
also: basepage methods template base layout extends partial include block 404 error page menu navigation breadcrumbs
thing: paper
things: [label, cog, browser, clipboard, folder]
find:
  label: Find a method or a field
  like: menu, address, 404
---

A page type is a struct that embeds `page.BasePage`. Four methods say what it is, two more what it can do, and its template finds the rest.

## What every type says

### ContentType

`ContentType() string`

The name that is stored with every page, such as `"models.Story"`. Once there are pages, it has to stay the same, even if the [struct gets another name](../guides/changes.md#rename-a-type).

### TemplatePath

`TemplatePath() string`

The file with its template, such as `"templates/story.html"`. When it is empty and there is no `GetContext` either, GoTail does not show its pages, and [a front end of yours](../guides/api.md#when-the-website-is-somewhere-else) can.

### AllowedParentTypes

`AllowedParentTypes() []string`

Below which types its pages may stand, such as `[]string{"models.HomePage"}`. The top level is `page.RootPageContentType`. Without this method they may stand anywhere.

### AllowedChildTypes

`AllowedChildTypes() []string`

Which types may stand below it. Without this method all of them may, and with `page.NoTypes` none.

## What it can do

### GetContext

`GetContext(request *gotail.Request) (any, error)`

Decides what the template gets when somebody opens the page: [What a template gets](../guides/request.md).

### Post

`Post(request *gotail.Request) (any, error)`

Takes what somebody has sent with a form on the page: [Forms](../guides/forms.md).

### EditFields, PromoteFields, DisplayName

`EditFields() []page.FieldGroup`

How the type looks in the admin: [The form](fields-and-tags.md#the-form).

## In its template

### Title, Slug

`string`

The title, and the last part of the address.

### URL, AbsoluteURL

`string`

The address of the page, such as `/the-last-crossing`, or with the address of its site in front. When there are several sites, both are the whole address.

### Children, Parent, Ancestors, Home

`page.PageInterface`

The pages below it, the one above it, all those above it from the front page down, and the front page. Each has the fields of its own type, and only pages that are online are among them: when the one above is not, `{{.Parent.Title}}` prints nothing. `Children` has the order of the page list in the admin, where **Change order** gives them another one. This is a menu:

```go-html-template
{{range .Home.Children}}<a href="{{.URL}}">{{.Title}}</a>{{end}}
```

### Site

`page.SiteTree`

The site it belongs to, with its `Hostname`, `SiteName` and `Origin`: [Several sites](../guides/sites.md).

### IsPreview

`bool`

Whether somebody only looks at the page while it is written. `{{if not .IsPreview}}` keeps out what is meant for real visitors, such as a counter: [Previews](../guides/previews/index.md).

### PublishedAt, LastPublishedAt

`*time.Time`

Since when it is online, and when it was changed last: `{{.LastPublishedAt.Format "2 January 2006"}}`. Your code can [set `PublishedAt`](../guides/code.md#create-a-page) to put a page online. A page that comes back online gets its old date again.

### ParentID

`uint`

The ID of the page above it: `db.Where("parent_id = ?", news.ID).Find(&stories)`.

### MetaTitle, MetaDescription

`string`

What an editor wrote in the tab **Promote** for search engines. Both may be empty, so ask for `{{or .MetaTitle .Title}}`.

### OGTitle, OGDescription, OGImageURL

`string`

The same for people who share the page. The picture comes in 1200 x 630 pixels, with its whole address.

### CanonicalURL, NoIndex

`string, bool`

The address that search engines should use instead, and whether they should leave the page out. A page they should leave out is not in the sitemap either.

## The request

### User

`request.User() auth.UserModel`

Who is signed in to the admin, or `nil`. The fields that all accounts have are in `Base()`, such as `request.User().Base().FirstName`.

### Site

`request.Site() page.SiteTree`

The site the visitor is on. `db.Scopes(request.Site().Pages)` narrows a query to its pages.

### HTTP

`request.HTTP() *http.Request`

Go's own request, with the address, the form, the cookies and the context of the visit.

### IsPreview

`request.IsPreview() bool`

The same as `{{.IsPreview}}`, for your code.

### Preview

`request.Preview(into page.PageInterface) error`

For a front end of your own: fills in the page that a link to a [preview](../guides/previews/index.md#with-a-front-end-of-your-own) is about, as its editor has it in the form. When the link has ended, or the page is of another type, it returns `page.ErrNotFound`. With GORM alone it is `db.Scopes(page.Preview(token)).First(&story)`.

### DB

`request.DB() *gorm.DB`

The database.

### Pages, Media

`request.Pages() *page.Store`

Create, change and publish [pages](../guides/code.md#create-a-page), and store pictures and documents, from your own code.

### Config

`request.Config() gotail.Config`

The [settings](configuration.md) from `main.go`, but for the secret key. Your own things are in `Custom`.

## Files with a name of their own

### base.html

`{{template "base.html" .}}`

A template uses any other file by its name, seen from its own folder. When it does that at its top level, it extends the other one: what it defines, such as `{{define "body"}}`, takes the place of the block with that name.

### 404.html, 500.html

`templates/404.html`

For an address without a page, and for errors. They get everything a page has, so they can use your `base.html`, and `{{.Path}}` is the address somebody asked for. Without these files GoTail shows plain ones of its own.

### blocks

`templates/blocks/TYPE.html`

The HTML of a [block](blocks.md) that comes with GoTail, or that you make with one of its functions, such as a struct block. A block that you [write as a Go type](../guides/blocks.md) names its template itself.
