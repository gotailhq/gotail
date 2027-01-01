---
title: Permissions
description: Who may do what, and how to add a permission that only your site needs.
meta:
  title: User roles and permissions in the admin
  description: See what viewers, editors, moderators and admins may do, change these groups or make your own, and check a new permission in your Go code.
weight: 11
also: roles groups auth authorization login access
thing: lock
things: [badge, book, key, lock, signpost]
---

What an account may do is decided by its group. Four groups are there from the start, and you can change them, add your own, and add permissions for things that only your site has.

## Change a group

In the admin, open **Settings**, then **Groups**. Every permission is a checkbox, and a change counts at once, also for people who are signed in.

| Group | May |
|---|---|
| Viewer | look at everything, accounts and the audit log included, and change nothing |
| Editor | write pages and submit them, look after snippets, pictures and documents |
| Moderator | all that, and review, publish and take offline |
| Admin | everything, accounts and settings included |

A **superuser** is outside of all this and may do everything. Your first account is one.

## Everything there is

| Permission | What it allows |
|---|---|
| `admin:access` | Sign in to the admin |
| `page:view` | See the page tree and open pages |
| `page:create` | Create pages |
| `page:edit` | Change pages |
| `page:publish` | Publish without a review, now or at a set time |
| `page:unpublish` | Take pages offline |
| `page:delete` | Delete pages; those that are online only together with `page:unpublish` |
| `page:move` | Change the order of pages, and move them to another section; those that are online move there only together with `page:publish` |
| `page:approve` | Approve what waits for a review |
| `page:reject` | Send it back |
| `snippet:view`, `snippet:create`, `snippet:edit`, `snippet:delete` | The same for snippets |
| `media:view`, `media:upload`, `media:edit`, `media:delete` | The same for pictures and documents |
| `user:view`, `user:manage` | See accounts, or create and change them |
| `settings:view`, `settings:edit` | Open the settings, or change them |
| `audit:view` | Read the audit log |

Whoever may delete something may also restore it from the trash bin. A page goes online again only if they may publish.

Whoever may approve pages may not approve their own. And nobody can give away a permission they don't have.

## Add one of your own

The Harbour Post has a newsletter, and not everybody should be able to send it. A permission is a section and a line:

```go {file="permissions/permissions.go"}
package permissions

import "gotail.org/core/rbac"

var newsletter = rbac.RegisterGroupsSection("newsletter", "Newsletter", "The letter to our readers.")

var SendNewsletter = newsletter.Add("newsletter:send", "Send the newsletter.")
```

As soon as your program uses it, as in the next step, it is a checkbox in the form of every group. No group has it yet, not even **Admin**: a superuser ticks it first.

Your code can also make a group that has it, so that every server gets the same one. This goes below `app.Setup()`:

```go
press := rbac.Role{
	Name:        "press",
	DisplayName: "Press",
	Permissions: []rbac.Perm{
		rbac.PermAdminAccess, permissions.SendNewsletter,
	},
}
err := app.DB().FirstOrCreate(&press).Error
```

A group that is there already stays as it is, with everything that somebody has changed in the admin. To change it from your code, read it, change its `Permissions`, and call `Save`.

## Check it in the admin

An admin route is a piece of your own API behind the sign-in of the admin. It takes the permission as an argument, so your function need not check it:

```go {file="newsletter.go"}
package main

import (
	"net/http"

	"gotail.org"

	"harbour/permissions"
)

func registerNewsletter(app *gotail.App) {
	send := http.HandlerFunc(sendNewsletter)
	app.RegisterAdminRoute("POST newsletter", permissions.SendNewsletter, send)
}

func sendNewsletter(w http.ResponseWriter, r *http.Request) {
	gotail.Audit(r, "Sent the newsletter")
	w.WriteHeader(http.StatusNoContent)
}
```

```go {file="main.go" at="above // Setup creates"}
	registerNewsletter(app)

```

It answers at `/admin/api/ext/newsletter`, and without the permission with a 403. The `POST` matters: whatever changes or sends something must not answer a `GET`, or a link on somebody else's website could set it off. Everything but a `GET` is in the audit log, and `gotail.Audit` gives the entry a text that people understand.

## Check it anywhere else

In `GetContext` and `Post`, the [request](request.md) knows who is signed in. On a route of your own you get one with `gotail.RequestOf`:

```go {file="readers.go"}
package main

import (
	"net/http"

	"gotail.org"

	"harbour/permissions"
)

func previewNewsletter(w http.ResponseWriter, r *http.Request) {
	user := gotail.RequestOf(r).User()
	if user == nil || !permissions.SendNewsletter.Allows(user.Base()) {
		http.NotFound(w, r)
		return
	}
	w.Write([]byte("Dear readers, ..."))
}
```

```go {file="main.go" at="above // Setup creates"}
	app.Mux().HandleFunc("GET /newsletter", previewNewsletter)

```

`user` is `nil` when nobody is signed in. In a script of the admin it is `hasPerm("newsletter:send")`, which only decides what is shown: the Go side has to check it as well.
