---
title: Signals
description: Run your own code when something happens to your content.
meta:
  title: "Signals: run Go code on save or publish"
  description: Let a Go function of yours run when something is saved, published, moved or sent to review. It can refuse a save, or tell others about the news.
layout: reference
weight: 5
also: hooks events webhook
thing: bell
things: [disk, paper, stamp, cog, braces]
---

A signal runs your own code when something happens to your content: a page goes online, an author is saved, a picture is uploaded. It doesn't matter whether an editor has done it, or your code with GORM. How it tells a chat or another program is in the guide [Webhooks](../guides/webhooks.md).

## When something is saved

### BeforeSave

`hooks.BeforeSave(fn, models...)`

Before a page, a snippet, a setting, a picture, a document or an account is written. What your code changes in it is saved as well. An error refuses it, and the editor reads your message.

### AfterSave

`hooks.AfterSave(fn, models...)`

After it was written, new or changed. For a page that is online this is the draft: visitors don't see it yet. When your code saves such a page, there is no draft, so `AfterUpdate` is called instead. When somebody discards a draft, your code gets the page as visitors see it. To change the content itself, use `BeforeSave`, or the history misses it.

### AfterDelete

`hooks.AfterDelete(fn, models...)`

After it was deleted, also when it only went to the trash bin: then its `DeletedAt` is set. Your code gets the rest as it was just before. When somebody restores it, `AfterPublish` is called for a page that is online again, and `AfterSave` for everything else.

## When a page moves

### AfterPublish

`hooks.AfterPublish(fn, models...)`

After a page has gone online: a new one, or one that was offline or in the trash bin. With **Publish later**, that is at the time that was set.

### AfterUpdate

`hooks.AfterUpdate(fn, models...)`

After a page that is online has changed, as soon as visitors see it.

### AfterUnpublish

`hooks.AfterUnpublish(fn, models...)`

After a page was taken offline.

### AfterMove

`hooks.AfterMove(fn, models...)`

After the address of a page has changed. It is not called for the pages below. It can make [old addresses](../guides/changes.md#keep-old-addresses) lead to the new ones.

## When somebody asks for a review

### AfterSubmit

`hooks.AfterSubmit(fn, models...)`

An editor has submitted a page. This is the place to write an e-mail to the people who decide.

### AfterApprove

`hooks.AfterApprove(fn, models...)`

The page was approved, and is online.

### AfterSendBack

`hooks.AfterSendBack(fn, models...)`

The page goes back to its editor, with a comment.

## The function

### One type

`func(ctx context.Context, s *models.Story) error`

It is called for stories only, and has all of their fields.

### With more to say

`func(ctx context.Context, s *models.Story, r hooks.Review) error`

The three about reviews also get the review, with its `Note` and `Comment` and with who asked and who decided: `SubmittedBy` and `DecidedBy`. `AfterMove` gets two addresses instead: `from, to string`.

### Any page

`func(ctx context.Context, p *page.BasePage) error`

It is called for every page, with the fields that all pages have. Name some types after the function, and it is called for those alone.

The same goes for `*media.Image`, `*media.Document` and `*auth.User`, also when your program has [models of its own](../guides/users-and-files/index.md) for them.

### Anything

`func(ctx context.Context, m any) error`

It is called for everything that has this signal, or for the types you name.

## Example

Two signals of The Harbour Post:

```go {file="signals.go"}
package main

import (
	"context"
	"errors"
	"log"
	"unicode/utf8"

	"gotail.org/core/hooks"

	"harbour/models"
)

func registerSignals() {
	hooks.BeforeSave(shortSummary)
	hooks.AfterPublish(announce, &models.Story{})
}

func shortSummary(ctx context.Context, s *models.Story) error {
	if utf8.RuneCountInString(s.Summary) > 200 {
		return errors.New("The summary has to fit on a card: 200 characters at most.")
	}
	return nil
}

func announce(ctx context.Context, s *models.Story) error {
	log.Printf("%s is online at %s", s.Title, s.AbsoluteURL())
	return nil
}
```

```go {file="main.go" at="above // Setup creates"}
	registerSignals()

```

Signals run one after the other, in the order you registered them. An error or a panic of any but `BeforeSave` is only written to the log, because the thing has already happened.

When your code saves several things in a transaction, the signals wait until that is over, and come only for what is really stored. `BeforeSave` can't wait, because it may still refuse something.

A signal may save something itself, such as another page. Use your `db` for it.

It may also save the very thing that it was called for. GoTail doesn't call it again for that, so nothing goes round in circles, and all other signals hear of the change. GoTail can't see what a goroutine does that your signal starts, so don't save the same thing in one.

`BeforeSave` comes before the save and isn't a part of it. When two people change the same entry at once, something that your signal makes of several fields, such as a full name, can be out of date until the next save.

In a transaction of your own, `BeforeSave` needs a second connection to the database. On SQLite it can't save anything there, because only one can write at a time. If you [limit the connections](../guides/postgresql.md#limit-the-connections), many such transactions at once can take all of them and then wait for ever, so give them a context with a timeout: `db.WithContext(ctx).Transaction(…)`. `db.CreateInBatches` is such a transaction, too. With a signal that saves something, use `db.Create` instead, for one part of a long list after the other.

`auth.SessionFrom(ctx)`, from `gotail.org/core/auth`, says who has done it, with `UserID` and `Email`. It is `nil` when your own code has.
