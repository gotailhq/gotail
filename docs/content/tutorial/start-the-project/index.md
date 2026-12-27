---
title: Start the project
description: An empty newspaper with a name, a look and an editor in chief.
meta:
  title: Start a newspaper website in Go
  description: Create the project, make yourself its first account, and give the site a style sheet, a header and a front page. The tutorial begins here.
weight: 1
thing: newspaper
things: [terminal, key, newspaper, label]
---

In this chapter you start The Harbour Post, make yourself its first account, and give the site the look of a newspaper.

## Make the project

You need the `gotail` command from [Install](../../start/install.md). If your first site is still running, stop it with Ctrl+C, and leave its folder with `cd ..`.

```sh
gotail init harbour --site-name "The Harbour Post"
cd harbour
go mod tidy
go run .
```

The site is at [localhost:8080](http://localhost:8080/) now. It greets you with a rabbit, and that is all it does so far.

## Create your account

The program has printed a link that works once. Open it and create your account, and you are in the admin. You are the editor in chief now.

![The setup page: first name, last name, e-mail address and password.](setup.webp)

## Give it the look of a newspaper

Put this into a new file, `static/style.css`. It is all the CSS this tutorial needs.

```css {file="static/style.css"}
:root { --ink: #001f52; --blue: #0160e0; --soft: #5b77a8; --pale: #d3e7fa; --serif: "Iowan Old Style", "Palatino Linotype", Georgia, serif; }
* { box-sizing: border-box; margin: 0; }
body { background: #f9fbfd; color: var(--ink); font: 19px/1.6 system-ui, sans-serif; }
h1, h2, blockquote, .name { font-family: var(--serif); font-weight: 400; line-height: 1.15; }
a { color: var(--blue); }
img { display: block; width: 100%; height: auto; }

.top, .front { max-width: 1080px; margin: auto; padding: 26px 24px; }
.name { color: inherit; font-size: 30px; text-decoration: none; }

.front h1 { margin: 26px 0 34px; font-size: 56px; }
.cards { display: grid; grid-template-columns: repeat(auto-fill, minmax(300px, 1fr)); gap: 34px 28px; }
.card { color: inherit; text-decoration: none; }
.card h2 { margin: 16px 0 6px; font-size: 28px; }
.card p { color: var(--soft); font-size: 17px; line-height: 1.5; }

.story > * { max-width: 720px; margin-inline: auto; padding-inline: 24px; }
.story > img { max-width: none; height: 440px; padding: 0; object-fit: cover; object-position: var(--focal-point); }
.story h1 { margin-top: 48px; font-size: clamp(40px, 7vw, 64px); }
.lead { margin-top: 18px; font-size: 24px; line-height: 1.45; }
.by { margin-top: 18px; color: var(--soft); font-size: 16px; }
.text { margin-top: 30px; padding-bottom: 80px; }
.text > * + * { margin-top: 1em; }
.text blockquote { padding: 16px 0; color: var(--blue); font-size: 28px; }
.text cite { display: block; margin-top: 8px; font: 16px system-ui, sans-serif; }

.facts { padding: 24px 28px; border-radius: 16px; background: var(--pale); }
.facts--loud { background: var(--ink); color: white; }
.author { display: flex; align-items: center; gap: 16px; margin-top: 26px; font-size: 17px; line-height: 1.4; }
.author img { width: 64px; border-radius: 50%; }
```

Then the frame that all pages share, `templates/base.html`. It gets two lines from you. The first one loads the style sheet, above the line with `block "head"`:

```go-html-template {file="templates/base.html" at="above block \"head\""}
<link rel="stylesheet" href="/static/style.css">
```

The second one is a header. The line with `block "body"` is where each page puts its own content, so the header goes above that:

```go-html-template {file="templates/base.html" at="above block \"body\""}
<header class="top"><a class="name" href="/">The Harbour Post</a></header>
```

And the front page, which only shows its own title for now:

```go-html-template {file="templates/home_page.html"}
{{define "body"}}
<main class="front">
<h1>{{.Title}}</h1>
</main>
{{end}}

{{template "base.html" .}}
```

The last line puts the page into `base.html`, and `{{define "body"}}` is what goes into its middle. The rabbit is gone now, so you can delete `welcome.css` and `welcome.svg` in `static`. Reload the site: GoTail reads templates and styles again whenever they change.

## Name the front page

In the admin, open **Pages** and choose **Home**. Change the title to "News from the harbour". Then open the little menu beside **Save draft**, choose **Publish changes**, and look at the site again.

![The front page: the name of the newspaper and the title, nothing else.](front.webp)

## What you have now

A site with a name and a look, an admin, and an account that may do everything. What it lacks is news.
