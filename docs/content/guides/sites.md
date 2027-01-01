---
title: Several sites
description: One program and one admin, for more than one address.
meta:
  title: "Multi-site: several websites in one Go program"
  description: Serve more than one domain with the same admin, accounts and pictures. Add a site, try it on localhost, and keep the queries of each site apart.
weight: 4
also: multisite multi-site domain subdomain hostname tenant
thing: globe
things: [globe, signpost, magnifier, label]
choices: [server]
---

One program can serve several sites, each at an address of its own. They share the admin, the accounts and the pictures, and every site has its own part of the page tree.

## Add a site

1. Set [BaseURL](../reference/configuration.md#baseurl), and start the program again. It is the address of your default site, the one that answers when somebody uses a hostname that has no site. On your own computer that is `http://localhost:8080`.
2. In **Pages**, create and publish the page that visitors of the new site see first. Its parent is the top level, just like that of your first front page.
3. In **Settings**, open **Sites** and press **New site**. Give it a hostname, such as `sea.harbour.example`, and choose your new page as its root page.

On your own computer take `sea.localhost` as the hostname. Browsers know that this is your computer, so `http://sea.localhost:8080` leads there without any change to it.

On a server the new name needs an entry in your DNS, and the [web server in front](../tutorial/online/index.md#give-it-a-name) has to know it, too:

```nginx {file="/etc/nginx/sites-enabled/sea" for="nginx"}
# The same as for the first site, with the other name.
server {
	listen 80;
	listen [::]:80;
	server_name sea.YOUR_DOMAIN;
	client_max_body_size 40m;

	location / {
		proxy_pass http://127.0.0.1:8080;
		proxy_set_header Host $host;
		proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
	}
}
```

```sh {for="nginx"}
sudo systemctl reload nginx
sudo certbot --nginx -d sea.YOUR_DOMAIN
```

```caddy {file="/etc/caddy/Caddyfile" for="Caddy"}
YOUR_DOMAIN, sea.YOUR_DOMAIN {
	reverse_proxy localhost:8080
}
```

```sh {for="Caddy"}
sudo systemctl reload caddy
```

```apache {file="/etc/apache2/sites-enabled/sea.conf" for="Apache"}
# The same as for the first site, with the other name.
<VirtualHost *:80>
	ServerName sea.YOUR_DOMAIN
	ProxyPreserveHost On
	ProxyPass / http://127.0.0.1:8080/
</VirtualHost>
```

```sh {for="Apache"}
sudo systemctl reload apache2
sudo certbot --apache -d sea.YOUR_DOMAIN
```

## Ask where you are

Every page knows its site, in its own template and in the frame around it:

```go-html-template
{{if eq .Site.Hostname "sea.harbour.example"}}<p>High tide at 14:20</p>{{end}}
```

`.Site` also has the `SiteName` from the admin, and `Origin`, the whole address such as `https://sea.harbour.example`. In a method it is `request.Site()`, and that is also how a block finds out. A block in a snippet that was chosen in a field is the exception: it knows nothing of the visit, and gets the default site.

## Find only its pages

The pages of all sites are in one table. A query for the newest stories finds those of the other sites, too, unless you narrow it down:

```go {file="models/page.go" at="in place of newest := request.DB()"}
	newest := request.DB().Scopes(request.Site().Pages).Where("live").Order("featured DESC, date DESC")
```

Do the same with every query of yours: for the archive, the feed, the other stories by an author. `.Children`, `.Parent` and `.Home` stay on the site of their page by themselves, as long as every front page is at the top level.

A [search page](code.md#let-visitors-search) also finds the pages of all sites. With `request.DB().Scopes(request.Site().Pages, search.For(context.Words))` it leaves out the others. In the admin, the search has a list of the sites as soon as there are two.

## What belongs to one of them

Snippets and settings are the same on all sites. What only one of them has, such as the line at the bottom, is best a field of its front page. Every other page finds it there:

```go {file="models/page.go" at="below page.BasePage"}
	Imprint *string `json:"imprint"`
```

```go-html-template {file="templates/base.html" at="above </body>"}
<footer>{{.Home.Imprint}}</footer>
```

The front page of every site has to be of a type that has this field.
