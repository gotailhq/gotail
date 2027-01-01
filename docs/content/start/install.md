---
title: Install
description: One command, and Go is all you need for it.
meta:
  title: Install GoTail with one Go command
  description: One go install, and the gotail command is ready to start your first project. You need Go 1.26 or newer, but no C compiler, Node or database server.
weight: 1
also: installation download setup requirements version windows mac linux
thing: terminal
things: [cog, terminal, paper, braces]
---

GoTail is a Go module, and there is a small command that starts new projects with it. All you need is Go.

## Go

You need Go 1.26 or newer. This tells you which one you have:

```sh
go version
```

No Go yet? [go.dev/dl](https://go.dev/dl/) has it for every system.

You don't need a C compiler, Node, or a database server. The admin comes ready inside the module, and a new project keeps its content in an SQLite file.

## The gotail command

```sh
go install gotail.org/cmd/gotail@latest
```

Then try it:

```sh
gotail help
```

If your terminal does not know `gotail`, the folder where Go puts its programs is not in your `PATH`. `go env GOPATH` prints a folder, and the programs are in `bin` below it.

## Update GoTail

In the folder of your project:

```sh
go get gotail.org@latest
go mod tidy
```

When there is a newer version, superusers see it on the dashboard ([you can switch that off](../reference/configuration.md#disableupdatecheck)). The [changelog](https://github.com/gotailhq/gotail/blob/main/CHANGELOG.md) says what is new, and what you have to change in your code for it. Before the new version starts on your server, [make a backup](../tutorial/online/index.md#keep-it-safe).

## Without the command

The command only writes a few files. In a project of your own, `go get gotail.org` and a `main.go` like this are enough:

```go {file="main.go"}
package main

import (
	"log"

	"gotail.org"
)

func main() {
	app, err := gotail.New(gotail.Config{
		SecretKey: "YOUR_SECRET_KEY",
	})
	if err != nil {
		log.Fatal(err)
	}
	app.Setup()
	log.Fatal(app.Run("localhost:8080"))
}
```

The secret key has to be random, so do not invent one: `gotail secret` or `openssl rand -base64 48` makes it for you.

That is the admin with a database in `gotail.db`. It has no pages yet, because you haven't said what a page is. Maybe you don't even need any: see [The admin without pages](../guides/without-pages/index.md).

Once you have the folders `templates` and `static`, add this file. It tells Go to pack them into the program, so that you can deploy your site as a single file:

```go {file="embed.go"}
package main

import (
	"embed"

	"gotail.org"
)

//go:embed all:templates all:static
var files embed.FS

func init() { gotail.Embed(files) }
```
