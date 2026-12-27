---
title: Webhooks
description: Tell a chat, a website or a program of yours when a story goes online.
meta:
  title: "Webhooks in Go: tell others what is new"
  description: Call other programs when a page goes online, moves or is deleted. With another try when nobody answers, and a signature that shows who has sent it.
weight: 8
also: webhook slack discord netlify vercel rebuild build deploy hook notify integration zapier hmac signature retry signals hooks events
thing: bell
things: [bubble, plug, lock]
---

A webhook is a message from your program to another one. A [signal](../reference/signals.md) tells you when to send it, and the rest is a few lines of Go.

## Tell a chat

Slack, Discord and many others give you an address, and what you send there appears in a channel. So everybody hears of a new story:

```go {file="webhooks.go"}
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"os"
	"time"

	"gotail.org/core/hooks"

	"harbour/models"
)

func registerWebhooks() {
	hooks.AfterPublish(tellTheChat)
}

func tellTheChat(ctx context.Context, s *models.Story) error {
	if !s.FirstPublishedAt.Equal(*s.LastPublishedAt) {
		return nil // it was online before, and has only changed
	}
	news := s.Title + " is online: " + s.AbsoluteURL()
	go deliver(os.Getenv("CHAT_URL"), map[string]string{"text": news})
	return nil
}

// deliver tries again when nobody takes the message.
func deliver(to string, message any) {
	if to == "" {
		return // such as on your own computer
	}
	body, err := json.Marshal(message)
	for _, minutes := range []time.Duration{0, 1, 10, 60} {
		time.Sleep(minutes * time.Minute)
		if err = post(to, body); err == nil {
			return
		}
	}
	log.Print("a message was not delivered: ", err)
}

func post(to string, body []byte) error {
	request, err := http.NewRequest("POST", to, bytes.NewReader(body))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/json")
	client := http.Client{Timeout: 10 * time.Second}
	answer, err := client.Do(request)
	if err != nil {
		return errors.Unwrap(err) // without the address, a secret
	}
	defer answer.Body.Close()
	if answer.StatusCode >= 300 {
		return errors.New(answer.Status)
	}
	return nil
}
```

```go {file="main.go" at="above // Setup creates"}
	registerWebhooks()

```

Slack wants the message in `text`, and Discord in `content`. Whoever knows the address can write into your channel, so it comes from the environment, like the secret key.

The `go` in front of `deliver` matters. Without it, your editor would wait until the chat has answered.

The address of a story is complete as soon as your program knows its [BaseURL](../reference/configuration.md#baseurl).

> [!NOTE]
> When nobody answers, `deliver` tries again after 1, 10 and 60 minutes. If your program stops before that, the message is lost.

## Tell a program of your own

A program wants data, not a sentence. This tells it what has happened, and to which page:

```go {file="webhooks.go" at="below hooks.AfterPublish(tellTheChat)"}
	hooks.AfterPublish(tell("published"))
	hooks.AfterUnpublish(tell("unpublished"))
	hooks.AfterDelete(tell("deleted"))
	hooks.AfterMove(tellMoved)
```

```go {file="webhooks.go" at="at the end"}
type event struct {
	Event   string `json:"event"`
	Type    string `json:"type"`
	ID      uint   `json:"id"`
	Address string `json:"address"`
}

func tell(what string) func(context.Context, *page.BasePage) error {
	return func(ctx context.Context, p *page.BasePage) error {
		news := event{what, p.ContentType, p.ID, p.AbsoluteURL()}
		go deliver(os.Getenv("NEWS_URL"), news)
		return nil
	}
}

func tellMoved(ctx context.Context, p *page.BasePage, _, _ string) error {
	return tell("moved")(ctx, p)
}
```

```go {file="webhooks.go" at="below gotail.org/core/hooks"}
	"gotail.org/core/page"
```

It arrives as `{"event": "published", "type": "models.Story", "id": 7, "address": "https://…"}`. You can send whatever you want: just add it to `event`.

## Sign what you send

Anybody who finds the address can send messages there. A signature shows the other program which ones are from you. Both need the same secret, and `gotail secret` prints a good one:

```go {file="webhooks.go" at="below Content-Type"}
	mac := hmac.New(sha256.New, []byte(os.Getenv("NEWS_SECRET")))
	mac.Write(body)
	request.Header.Set("X-Signature", hex.EncodeToString(mac.Sum(nil)))
```

```go {file="webhooks.go" at="below \"context\""}
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
```

The other program does the same with the message it gets, and compares:

```go
func isYours(r *http.Request, body []byte) bool {
	mac := hmac.New(sha256.New, []byte(os.Getenv("NEWS_SECRET")))
	mac.Write(body)
	signature, _ := hex.DecodeString(r.Header.Get("X-Signature"))
	return hmac.Equal(signature, mac.Sum(nil))
}
```

> [!TIP]
> **Is there something else to tell?** GoTail has more signals than the four above, for example when a snippet is saved, a picture is uploaded or a page waits for a review. You find them all in the reference: [Signals](../reference/signals.md).
