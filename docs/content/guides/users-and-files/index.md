---
title: Extend users, images and documents
linkTitle: Extend users and files
description: What your project has to know about its accounts, images and documents.
meta:
  title: Add fields to users, images and documents
  description: "Embed GoTail's user, image or document in a struct of yours, and add the fields: a photo credit, a job title, or a phone number."
weight: 10
also: custom user model auth user profile avatar account image model credit copyright licence photographer document model more fields embed embedded struct table members
thing: key
things: [frame, key, folder]
---

For GoTail an image has a title and an alt text, and an account has a name and an e-mail address. When your project has to know more, such as who took a picture, write a struct of your own and put GoTail's into it. The admin then uses yours.

## Say who took a picture

`Photo` is an image with two more fields:

```go {file="models/photo.go"}
package models

import "gotail.org/core/media"

type Photo struct {
	media.Image `gorm:"embedded"`

	Credit  *string `json:"credit" help:"Who took it."`
	Licence *string `json:"licence"`
}
```

```go {file="main.go" at="below BaseURL:"}
		ImageModel: &models.Photo{},
```

After a restart, every image in the admin has them, old ones too:

![The page of an image in the admin, with a credit and a licence below the alt text.](photo.webp)

In the database they are two more columns of the table `gotail_images`.

What else a field can be, and what its tags do, is in [Fields and struct tags](../../reference/fields-and-tags.md). An upload asks for none of them, so take `*string` for a text that may stay empty. A plain `string` has to be filled in as soon as somebody saves the image.

In a template, `Get` leads from a picture to its record. This goes below the cover of a story:

```go-html-template {file="templates/story.html" at="below fill-1600x700"}
{{with .Cover.Get.Credit}}<p class="credit">Photo: {{.}}</p>{{end}}
```

And this is for the pictures between its paragraphs:

```go-html-template {file="templates/blocks/image_chooser.html"}
<figure>
{{.HTML "max-1200x1200"}}
{{with .Get.Credit}}<figcaption>Photo: {{.}}</figcaption>{{end}}
</figure>
```

In Go, `Get` returns what all image models have in common, so say which one is yours. GORM knows it as any other model:

```go
record, err := story.Cover.Get()
photo := record.(*models.Photo)
```

```go
var photos []models.Photo
err := request.DB().Where("credit = ?", "Yann Le Goff").Find(&photos).Error
```

## Know more about your people

It is the same with accounts:

```go {file="models/account.go"}
package models

import (
	"gotail.org/core/auth"
	"gotail.org/core/media"
)

type Account struct {
	auth.User `gorm:"embedded"`

	JobTitle *string         `json:"job_title"`
	Phone    *string         `json:"phone"`
	Portrait *media.ImageRef `json:"portrait"`
}
```

```go {file="main.go" at="below BaseURL:"}
		AuthUserModel: &models.Account{},
```

Everybody keeps their account. Signing in, groups and permissions go on as before. The new fields are in the form of every account, and in everybody's own profile. Where a request tells you who is signed in, it is an `Account` now:

```go
if me, ok := request.User().(*models.Account); ok {
	context.Phone = me.Phone
}
```

When nobody is signed in, `ok` is false.

> [!WARNING]
> **Everybody can change these fields in their own profile.** So never let one of them decide what somebody may do. That is what [permissions](../../guides/permissions.md) are for.

People whose name stands below a story need no account. They are [authors](../../tutorial/authors/index.md), and those are snippets.

## The same for documents

A document has a title and a file. The timetable of the ferry is only good for one season:

```go {file="models/file.go"}
package models

import "gotail.org/core/media"

type File struct {
	media.Document `gorm:"embedded"`

	Season *string `json:"season"`
}
```

```go {file="main.go" at="below BaseURL:"}
		DocumentModel: &models.File{},
```

For a field of the type `media.DocumentRef`, such as `Timetable`, the template then has `{{.Timetable.Get.Season}}`.
