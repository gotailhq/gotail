---
title: Several sites
description: One program and one admin, for more than one address.
weight: 4
also: multisite multi-site domain subdomain hostname tenant
thing: frame
things: [radish, paper, braces, block]
---

One program can serve several sites, each at an address of its own. They share the admin, the accounts and the pictures, and every site has its own part of the page tree.

## Add a site

1. In **Pages**, create the page that visitors of the new site see first. Its parent is the top level, just like that of your first front page.
2. In **Settings**, open **Sites** and press **New site**. Give it a hostname, such as `sea.harbour.example`, and choose your new page as its root page.

On your own computer take `sea.localhost` as the hostname. Browsers know that this is your computer, so `http://sea.localhost:8080` works without any setup.

The setting [BaseURL](../reference/configuration.md#baseurl) is the address of your default site. That is the one that answers when somebody uses a hostname that has no site.

## Ask where you are

Every page knows its site, in every template:

```go-html-template
{{if eq .Site.Hostname "sea.harbour.example"}}<p>High tide at 14:20</p>{{end}}
```

`.Site` also has the `SiteName` from the admin, and `Origin`, the whole address such as `https://sea.harbour.example`. In a method it is `request.Site()`.

## Find only its pages

The pages of all sites are in one table. A query for the newest stories finds those of the other sites, too, unless you narrow it down:

```go {file="models/page.go" at="in place of newest := request.DB()"}
	newest := request.DB().Scopes(request.Site().Pages).Where("live").Order("date DESC")
```

`.Children`, `.Parent` and `.Home` never leave the site of their page.

## What belongs to one of them

Snippets and settings are the same on all sites. What only one of them has, such as the line at the bottom, is best a field of its front page. Every other page finds it there:

```go-html-template
<footer>{{.Home.Imprint}}</footer>
```
