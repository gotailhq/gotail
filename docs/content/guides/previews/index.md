---
title: Previews
description: See a page while you write it, and show it around before it is online.
meta:
  title: Live previews and draft links to share
  description: See a page next to its form while you type, and share a draft with somebody who has no account. Also works with a front end in React or Vue.
weight: 7
also: preview draft live share link token uuid previewurl headless decoupled front end react vue next nuxt svelte iframe frame templ
thing: browser
things: [browser, signpost, braces, plug, bell, magnifier]
choices: [router]
---

A page can be looked at before it is online. In the admin it stands beside its form and follows what you type, and with a link you can show it to somebody else.

## Look while you write

Open a page in the admin and press **Preview**:

![The form of a story, and beside it the story as it looks on a phone.](panel.webp)

The page follows as soon as you stop typing for a moment. It can be as wide as a phone, a tablet or a desktop, and looking at it saves nothing. It comes from the same template as on your site, with the same menus and pictures. Only a block that is not finished yet is left out, such as a video without an address.

You have nothing to do for it: every page type with a template has the button. How the others get it is [further down](#with-a-front-end-of-your-own).

## Show it to somebody

**Copy link** gives you an address that works without an account. Whoever has it sees the page as it is in your form while you write, and after that as you have saved it. Every editor has a link of their own, so yours never shows what somebody else is writing.

A link ends

- **when the page is published, or its draft discarded.** Nobody can find out with an old link what comes next.
- **a day after your last edit**, or after you have copied it.

Then **Copy link** gives you a new one. Search engines are asked to leave these addresses alone, and no cache keeps the page.

> [!NOTE]
> An account that may see pages but not edit them has the button, too. It shows the draft as it is saved.

## Tell it from a visit

What counts your readers should not count you, and a draft could say that it is one. Ask for `.IsPreview`, which every page has:

```go-html-template {file="templates/base.html" at="above </body>"}
{{if .IsPreview}}
<p class="draft">Draft</p>
{{else}}
<script src="/static/visits.js" defer></script>
{{end}}
```

In [GetContext](../../guides/request.md), also in that of a block, it is `request.IsPreview()`.

GoTail opens a page once by itself after it was published, to make its pictures before anybody comes. That is no reader either, so `IsPreview` is true then, too.

Nothing is saved, so no [signal](../../reference/signals.md) is sent. The admin sends no form from a preview either. Behind a link, a form that goes back to its own page is refused, and its `Post` does not run. Only a form that names another address in its `action` is sent there, as on your site.

## With a front end of your own

When React or Vue draws your pages, GoTail cannot know what they look like. So your front end shows the preview. Say where:

```go {file="main.go" at="below BaseURL:"}
		PreviewURL: "/preview",
```

That is a path on your site. With `https://harbour.example` as [BaseURL](../../reference/configuration.md#baseurl) it is `https://harbour.example/preview`. When you have [several sites](../../guides/sites.md), every page gets its preview on its own site.

GoTail and the front end share one address for this, on your own computer as well: [this is how](../../guides/api.md#when-the-website-is-somewhere-else). If yours have two, write the whole address of the front end instead, such as `"http://localhost:3000/preview"`. The admin then also opens your pages there.

Now the page types without a template have the button as well. What it shows is that address, with two things added to it:

```text
https://harbour.example/preview
  ?content_type=models.Story
  &token=2f1c9b0e-5d0c-4f1a-9a56-0b7b1f0c2d3e
```

The content type tells your front end which component to take. The token tells GoTail which page it is, and which editor's. Your front end passes both on to a route of [your API](../../guides/api.md), where `request.Preview` fills in the story:

```go {file="answers.go" at="at the end"}
func preview(request *gotail.Request) (int, any) {
	var story models.Story
	if request.Preview(&story) != nil {
		return problem(http.StatusNotFound, "This preview has ended.")
	}
	return http.StatusOK, complete(request, story)
}
```

And this is the route, beside the others in `registerAPI`:

```go {file="api.go" at="below showStory)" for="net/http"}
	router.HandleFunc("GET /api/preview", showPreview)
```

```go {file="api.go" at="at the end" for="net/http"}
func showPreview(w http.ResponseWriter, r *http.Request) {
	status, answer := preview(gotail.RequestOf(r))
	send(w, status, answer)
}
```

```go {file="api.go" at="below showStory)" for="Gin"}
	router.GET("/api/preview", showPreview)
```

```go {file="api.go" at="at the end" for="Gin"}
func showPreview(c *gin.Context) {
	c.JSON(preview(gotail.RequestOf(c.Request)))
}
```

```go {file="api.go" at="below showStory)" for="chi"}
	router.Get("/api/preview", showPreview)
```

```go {file="api.go" at="at the end" for="chi"}
func showPreview(w http.ResponseWriter, r *http.Request) {
	status, answer := preview(gotail.RequestOf(r))
	send(w, status, answer)
}
```

```go {file="api.go" at="below showStory)" for="Echo"}
	router.GET("/api/preview", showPreview)
```

```go {file="api.go" at="at the end" for="Echo"}
func showPreview(c *echo.Context) error {
	return c.JSON(preview(gotail.RequestOf(c.Request())))
}
```

With several page types, ask for one after the other. `request.Preview` returns `page.ErrNotFound` when the page is of another type, and when the link has ended.

Where you have only GORM and no request, `page.Preview` does the same in a query:

```go
var story models.Story
err := db.Scopes(page.Preview(token)).First(&story).Error
```

GoTail keeps every token in its table `gotail_page_previews`, together with what is in the form. Your own tables only have what is saved. So the scope looks up the token there, and puts the content of the form into your story.

The token is all that it needs, because `&story` says which type you want. Without a match GORM finds nothing, as ever: `gorm.ErrRecordNotFound`.

In the front end, `/preview` fetches the story and gives it to the component that shows the real one. In React:

```jsx
import { useEffect, useState } from "react";
import { Story } from "./story";

export function Preview() {
  const [story, setStory] = useState();
  useEffect(() => {
    let newest;
    const load = async () => {
      const asked = (newest = fetch("/api/preview" + location.search));
      const answer = await asked;
      const story = await answer.json();
      if (asked === newest) setStory(story);
    };
    load();
  }, []);
  if (story?.error) return <p>{story.error}</p>;
  return story && <Story {...story} />;
}
```

What counts your readers should stay out of this page. It should also have the headers that GoTail gives its own previews: `Cache-Control: no-store`, `X-Robots-Tag: noindex` and `Referrer-Policy: strict-origin`.

## Follow without loading again

After every pause in your typing the admin loads that address again, and the page begins at its top. Your front end can do better, because it knows how to fetch the story. It says so with a message, and gets the same message back whenever there is something new:

```jsx
    load();
    const listen = (event) => event.data === "gotail:preview" && load();
    window.addEventListener("message", listen);
    window.parent.postMessage("gotail:preview", "*");
    return () => window.removeEventListener("message", listen);
```

These lines take the place of the last `load()`. From then on only the words change, and the page stays where you have scrolled to.

## When it stays empty

With one address for both, look at [BaseURL](../../reference/configuration.md#baseurl). If you have set it, it has to be the address that you open in the browser. On your own computer that is the one of the front end's server, such as `http://localhost:3000`.

When your front end has another address, the admin shows it in a frame, and a browser refuses to do that

- **when the front end forbids it**, with the header `X-Frame-Options` or with `frame-ancestors` in its content security policy. Drop the first, and name your admin in the second: `frame-ancestors https://harbour.example`.
- **when the admin has HTTPS and the front end has not.** Only `localhost` may do without.

A site that was added just now is shown once you have loaded the admin again.

Is the frame there, but without a story? Then the API has to be [open to other websites](../../guides/api.md#open-it-to-other-websites).

> [!TIP]
> **Does your own Go code draw the pages, with templ for example?** Then `/preview` is a route on `app.Mux()`, and it begins with `request.Preview`, too.
