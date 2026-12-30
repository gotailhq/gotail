---
title: Admin scripts
description: Everything a script of yours can add to the admin.
meta:
  title: JavaScript API for the admin interface
  description: Add buttons, screens, dashboard cards and field editors to the admin with a script of yours. Every function of gotailAdmin, with what it takes.
layout: reference
weight: 6
also: javascript plugin extension customize
thing: puzzle
things: [button, label, browser, pencil, clipboard, bell]
find:
  label: Find a function
  like: button, screen, editor
---

Everything a script of yours can add to the admin. All of it hangs on `gotailAdmin`, which is there before your script runs. How to load a script is in the guide [Extend the admin](../guides/extend/index.md).

## Buttons

### registerPageAction

`gotailAdmin.registerPageAction(action)`

A button for pages: above the selected rows of the list, in a row, or in the form. The other screens have their own: `registerMediaAction`, `registerDocumentAction`, `registerSnippetAction`, `registerRedirectAction`, `registerSiteAction`, `registerGroupAction`, `registerUserAction` and `registerSettingAction`.

### registerBlockAction

`gotailAdmin.registerBlockAction(action)`

A button on every block of a StreamField. `blocks[0].value` is the block as it is stored, with its `type` and its `value`.

### registerRichTextAction

`gotailAdmin.registerRichTextAction(action)`

A button in the toolbar of the text editor. `richText.selection` is the selected text, and `richText.insert(html)` puts something in its place.

## What a button is

### key, label, place

`{ key: "export", label: "Export", place: ["toolbar", "row", "form"] }`

A name for the code, a text for people, and where the button is: `row` is in every list but that of the settings, `form` below every form, and `toolbar` above the selected rows of the pages. `place` is not needed for blocks and texts.

### run

`run: async ({ pages, api, toast, refresh, data, save }) => { … }`

What it does. The rows are under the name of their screen: `pages`, `media`, `documents`, `snippets` and so on. Each has an `id` and a `label`, and a page also its `type` and whether it is `live`. In a form, `data` holds what is typed so far, and `save()` saves it.

### perm, types

`{ perm: "page:edit", types: ["models.Story"] }`

Only for accounts with this permission, and only for these types.

### when, why

`why: ({ pages }) => pages[0].live ? "" : "Publish it first."`

`when` hides the button. `why` leaves it there, but it can't be pressed, and says the reason.

### confirm

`confirm: ({ pages }) => "Export 3 pages?"`

A question before it runs. `tone: "danger"` makes the button red.

## Screens and cards

### registerNavItem

`gotailAdmin.registerNavItem({ label, to, perm, group, render })`

An entry in the sidebar, with a screen of its own. The label is its title, and `render(el, extras)` fills what is below. Without `render` it leads to a screen that exists. `group` is `"content"` or `"site"`.

### registerDashboardCard

`gotailAdmin.registerDashboardCard({ title, render })`

A card on the dashboard.

### registerSlot

`gotailAdmin.registerSlot("page.header", (el, { pageId, type, api }) => { … })`

Something of yours in a place that GoTail has prepared: `page.header` above the form of a page, and `dashboard.afterStats` below the numbers on the dashboard.

## Editors

### registerBlockEditor

`gotailAdmin.registerBlockEditor("map", { render: (el, { value, onChange }) => { … } })`

Your own editor for one type of block.

### registerFieldEditor

`gotailAdmin.registerFieldEditor("number", { render: (el, { value, onChange, view }) => { … } })`

Your own editor for one kind of field, in every form: `text`, `textarea`, `number`, `checkbox`, `select`, `multi_choice`, `datetime`, `rich_text`, `image`, `document`, `snippet`, `page`, `list` or `stream`. `view.name` and `view.label` say which field it is.

### registerRichTextEditor

`gotailAdmin.registerRichTextEditor({ render: (el, ctx) => { … } })`

Another text editor in place of the one GoTail has. With the setting [RichText](configuration.md#richtext) a Go package can bring its own.

## What your functions get

### api

`await api.get("/ext/tides")`

The client of the admin: `get`, `post`, `put` and `del`. It sends the sign-in along and reads the answer as JSON. What is below `/ext/` is yours: this asks the [route](../guides/extend/index.md#an-answer-from-go) that is registered as `GET tides`. After the method comes one word, and all addresses below it, such as `/ext/tides/today`, go to the same route.

### hasPerm

`hasPerm("page:publish")`

Whether the account may do something. It decides only what is shown; your route in Go has to check it as well.

### toast, navigate

`toast("ok", "Exported.")`

A short message, `"ok"` or `"err"`. `navigate("/pages")` opens another screen.

### ui

`ui.mount(el, ui.react.createElement(Chart))`

React, if you like to use it. It has to be the one of the admin: a second copy breaks hooks.

### Cleaning up

`return () => clearInterval(timer)`

A `render` may return a function. It runs when the element goes away.

## Events

### ready

`gotailAdmin.ready(({ api, hasPerm }) => { … })`

Runs once somebody has signed in.

### on

`gotailAdmin.on("screen", ({ path }) => { … })`

Runs when a screen opens (`"screen"`), when the draft of a page was saved (`"save"`), and when the account is known (`"signIn"`).
