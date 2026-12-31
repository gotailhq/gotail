---
title: Pictures in every size
description: Upload a picture once, and ask for the size you need where you need it.
meta:
  title: Resize and crop images in Go templates
  description: Ask for a picture in any size, as WebP if you like, and choose the focal point that a crop keeps in view. Then let the front page fill itself.
weight: 5
also: image images resize thumbnail rendition crop focal point focus object-position webp list latest
thing: frame
things: [frame, camera, magnifier, newspaper, pencil]
---

The pictures on your site are as large as the photographer made them, and every phone has to load them like that. In this chapter you ask for smaller copies, and the front page gets a small picture for every story.

## Ask for a size

In `templates/story.html`, give the cover a filter:

```go-html-template {file="templates/story.html" at="in place of the line with .Cover.HTML"}
{{.Cover.HTML "fill-1600x700|format-webp"}}
```

`fill-1600x700` crops the picture to exactly that size, and `format-webp` makes the file a lot smaller. Reload the story: GoTail makes the copy when somebody asks for it the first time, and keeps it. The original stays as it was.

| Filter | What you get |
|---|---|
| `width-800` | 800 pixels wide, as high as it has to be |
| `height-400` | 400 pixels high, as wide as it has to be |
| `fill-300x200` | exactly 300 x 200, cropped around the [focal point](#keep-what-matters-in-view) |
| `max-800x600` | as large as fits into 800 x 600, and never enlarged |
| `format-webp` | another format: `webp`, `jpeg` or `png` |
| `quality-70` | a smaller file for a little less quality |

Join as many as you like with `|`.

Crops and formats are for photos. Vector images such as SVG are sharp in every size, so GoTail leaves them as they are and serves the original files directly. Because of this, a field offers them only when you ask for them:

```go
Logo media.ImageRef `gotail:"formats=svg|png"`
```

An SVG with a script inside is refused when you upload it.

## Keep what matters in view

`fill` cuts off what is too much, and keeps the middle. But a face is rarely in the middle, and neither is the ferry. Open the picture under **Images** in the admin, and click on what matters most:

![An image in the admin. A ring marks the ferry, and below it are three samples: a wide, a square and a tall one, all of them with the ferry.](focal-point.webp)

The ring is the focal point. The samples below the picture show at once what a crop makes of it. Press **Save**, and your site has new copies.

When there is a better picture one day, press **Replace file** on this screen. Every page shows the new one at once, and nobody has to choose it again.

A browser crops, too. On a phone the cover of a story is higher than it is wide, so both of its sides are cut off. The style sheet from the first chapter has `object-position: var(--focal-point)` for that, and `.HTML` writes this value into every picture that has a focal point.

## Find the newest stories

The front page needs the newest stories, and it has no field for them. So far its template gets the page and nothing else. With one more method, the page type decides what the template gets:

```go {file="models/page.go" at="at the end"}
// homeContext is what the template gets: the page, and the newest stories.
type homeContext struct {
	HomePage
	Latest []Story
}

func (p HomePage) GetContext(request *gotail.Request) (any, error) {
	context := homeContext{HomePage: p}
	newest := request.DB().Where("live").Order("featured DESC, date DESC")
	err := newest.Limit(6).Find(&context.Latest).Error
	return context, err
}
```

And one more import:

```go {file="models/page.go" at="above gotail.org/core/page"}
	"gotail.org"
```

`homeContext` has the page in it, so `{{.Title}}` and everything else goes on working. The `request` knows the database you opened in `main.go`, the site, and who is signed in. A story is a GORM model, so the rest is a query like any other. `live` is true for the pages that are online. The stories that you have marked as **Featured** come first, and then the newest.

What else you can do there is in [What a template gets](../../guides/request.md).

## Show them on the front page

```go-html-template {file="templates/home_page.html"}
{{define "body"}}
<main class="front">
<h1>{{.Title}}</h1>
<div class="cards">
{{range .Latest}}
<a class="card" href="{{.URL}}">
{{.Cover.HTML "fill-640x420|format-webp"}}
<h2>{{.Title}}</h2>
<p>{{.Summary}}</p>
</a>
{{end}}
</div>
</main>
{{end}}

{{template "base.html" .}}
```

Inside `{{range .Latest}}`, everything belongs to one of the stories: its title, its summary, its address.

## Fill the front page

Start the program again, write two or three more stories, and look at the front page.

> [!NOTE]
> **Out of images?** Here are two more: one for a story about the fog, and one for Yann, who mends his nets.
>
> [ferry-in-the-fog.jpg](ferry-in-the-fog.jpg)
> [nets-drying.jpg](nets-drying.jpg)

![The front page with three stories, each with a small picture, a title and a summary.](front.webp)

## What you have now

A front page that fills itself, and pictures that are only as heavy as they have to be, with what matters in view. The same picture is a wide strip in the story and a small card on the front page.
