---
title: Your first site
description: From an empty folder to a page you have changed yourself.
meta:
  title: Your first Go site with an admin
  description: "From an empty folder to a running website: start a project with one command, create your account, change the home page and publish it."
weight: 2
also: init new project quick start quickstart superuser password
thing: radish
things: [radish, key, pencil, folder]
---

This takes a few minutes. At the end you have a site, an admin, and a page that says what you want.

## Start a project

```sh
gotail init mysite --site-name "My site"
cd mysite
go mod tidy
go run .
```

The last command starts the site. The very first time that takes a little longer, because Go compiles everything once.

## Create your account

The first start prints a link that works once:

```
Create the first account:
http://localhost:8080/admin/setup?token=K7QX2MZ5RVH4...
```

Open it and fill in the form, and you are in the admin. From now on you find it at [localhost:8080/admin/](http://localhost:8080/admin/).

## Change a page

Your site already has a home page. Look at it at [localhost:8080](http://localhost:8080/), then change it: in the admin, open **Pages**, choose **Home** and give it another title. Then open the little menu beside **Save draft** and choose **Publish changes**. Reload the site: the new title is in the tab of your browser, and further down on the page, below **Make this page yours**.

**Save draft** keeps a change in the admin until you publish it. Until then, visitors see the page as it was. And if you change your mind, **Discard draft** in the same menu takes the page back to that version.

## What is in the folder

| File | What it is for |
|---|---|
| `main.go` | Starts the site, and says what belongs to it. |
| `embed.go` | Tells Go to pack your templates and static files into the program, so that you can deploy your site as a single file. |
| `models/page.go` | The kinds of pages you have. There is one so far. |
| `templates/` | The HTML of your pages, plain files. |
| `static/` | Your styles, scripts and pictures, served at `/static/`. |
| `gotail.db` | The database. It appears with the first start, with two files of SQLite beside it. |
| `media/` | What people upload in the admin. It appears with the first picture. |

Change a template or a style, and the next reload shows it. After a change in a `.go` file, stop the program with Ctrl+C and run `go run .` again.

> [!TIP]
> **Curious what it can do?** In the tutorial you turn an empty project into a small newspaper, one step at a time.
