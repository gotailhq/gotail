---
title: Go live with PostgreSQL
description: For a site with many editors, or more than one server.
meta:
  title: Use PostgreSQL instead of SQLite
  description: "Connect your site to Cloud SQL, Amazon RDS or any other PostgreSQL: a few lines in main.go, and one command that copies what you have in SQLite."
weight: 13
project: any
also: postgres database scale backup redis load balancer docker compose systemd pgloader sqlite copy move migrate import managed hosted cloud google aws amazon rds aurora azure pooler pgbouncer
thing: barrel
things: [barrel, pencil, crate, plug, magnifier, server]
choices: [way]
---

SQLite is a good home for a site on one server, also for a busy one. PostgreSQL is the better one when many people write at the same time, when you have more than one server, or when somebody else looks after your databases.

This guide goes on where [Put it online](../tutorial/online/index.md) has ended, and describes how to move your site to a hosted PostgreSQL database. Your stories and pictures [come along](#take-your-stories-along), also those in the trash bin.

## Get a database

[Cloud SQL](https://cloud.google.com/sql/postgresql) from Google, [Amazon RDS](https://aws.amazon.com/rds/postgresql/) and many others run PostgreSQL for you, with updates and backups. Take one that is close to your server, and allow your server to reach it.

You need four things from there: the host, the user, the password and the name of the database. User and database are often both called `postgres`, as in this guide. If yours have other names, use those instead.

A PostgreSQL of your own works just as well, but then the updates and the backups are your work.

## Open the other database

```sh
go get gorm.io/driver/postgres
```

Two lines change in `main.go`:

```go {file="main.go" at="in place of the line with sqlite.Open"}
	db, err := gorm.Open(postgres.Open(os.Getenv("DATABASE_URL")), &gorm.Config{})
```

```go {file="main.go" at="in place of glebarez/sqlite"}
	"gorm.io/driver/postgres"
```

If `os` is not among your imports yet, add it. `DATABASE_URL` contains the password of your database, so it does not belong in your code. Put it beside the secret key, and don't share it with anyone:

```text {file="/etc/YOUR_PROJECT.env" at="below SECRET_KEY=" data-for="ancestors"}
DATABASE_URL=postgres://postgres:YOUR_DB_PASSWORD@YOUR_DB_HOST:5432/postgres
```

```yaml {file="docker-compose.yaml" at="below SECRET_KEY:" data-for="docker"}
      DATABASE_URL: postgres://postgres:YOUR_DB_PASSWORD@YOUR_DB_HOST:5432/postgres
```

On your own computer, set `DATABASE_URL` as well. If it cannot connect, allow your IP address in the settings of your database.

Build the program, put it in place of the old one, and run `docker compose up -d --build`. It makes its tables at the first start.
{data-for="docker"}

When the database does not answer for a moment, systemd starts the program a few times, and then gives up. With this line it goes on trying:
{data-for="ancestors"}

```ini {file="/etc/systemd/system/YOUR_PROJECT.service" at="below Restart=always" data-for="ancestors"}
RestartSec=5
```

Build the program, and copy it into your home folder on the server. This puts it in place of the old one, and starts it. It makes its tables at the first start:
{data-for="ancestors"}

```sh {data-for="ancestors"}
sudo install -o YOUR_PROJECT -m 750 app /srv/YOUR_PROJECT/app
sudo systemctl daemon-reload
sudo systemctl restart YOUR_PROJECT
```

## Take your stories along

The new database has all tables now, but nothing of yours in them. [pgloader](https://pgloader.io) fills them with what is in `gotail.db`: stories, accounts, settings and all the rest. Your program has to stand still for that:

```sh {data-for="docker"}
sudo apt install pgloader
docker compose stop app
sudo pgloader --with "data only" --with truncate --with "reset sequences" \
  data/gotail.db \
  "postgres://postgres:YOUR_DB_PASSWORD@YOUR_DB_HOST:5432/postgres?sslmode=prefer"
docker compose start app
```

```sh {data-for="ancestors"}
sudo apt install pgloader
sudo systemctl stop YOUR_PROJECT
sudo pgloader --with "data only" --with truncate --with "reset sequences" \
  /srv/YOUR_PROJECT/gotail.db \
  "postgres://postgres:YOUR_DB_PASSWORD@YOUR_DB_HOST:5432/postgres?sslmode=prefer"
sudo systemctl start YOUR_PROJECT
```

`sslmode=prefer` encrypts the connection. Most providers want that, and pgloader does not do it by itself.

It warns about columns of another type, and it finds no place for `sqlite_stat1` and `sqlite_stat4`, which belong to SQLite itself. Both are fine. All is well when the table at the end has only zeros below `errors`. Your pictures stay in `media`. Keep `gotail.db` until you have looked around.

If it stops with `failed to find column`, that is a field that you once removed from your struct. [Remove its column](changes.md#remove-a-field) from `gotail.db` as well, and run it again.

## Limit the connections

Go opens as many connections as it likes, but a database allows only so many, and the smallest ones no more than 25. Leave some for others:

```go {file="main.go" at="above // Keep the SecretKey"}
	pool, err := db.DB()
	if err != nil {
		log.Fatal(err)
	}
	pool.SetMaxOpenConns(10)
	pool.SetMaxIdleConns(10)

```

When your code saves something in a transaction, and your signal `BeforeSave` asks the database, that takes two connections. Too many of these at once wait for each other for ever, so give them a timeout: see [Signals](../reference/signals.md#example).

## Search faster

PostgreSQL has a search of its own. On a site with thousands of pages it is several times faster than the one that GoTail starts with, and it knows the forms of a word: `ships` also finds `ship`. Tell it the language of your texts:

```go {file="main.go" at="above app, err := gotail.New"}
	find, err := search.NewPostgresFTSBackend(db, "english")
	if err != nil {
		log.Fatal(err)
	}
```

```go {file="main.go" at="below DB:"}
		Search: find,
```

```go {file="main.go" at="below gotail.org"}
	"gotail.org/core/search"
```

PostgreSQL knows about thirty languages, such as `french`, `german` and `spanish`. If yours is not among them, take `simple`: it suits all of them, but finds a word only as it is written.

## More than one server

Several copies of your program can work on one database. When you start a new version, they change the tables one after the other, so you can replace them one at a time. Only if a field has [a new name](changes.md#rename-a-field) or another type, stop them all first, because the old version cannot read it any more. After an update of GoTail, the [changelog](https://github.com/gotailhq/gotail/blob/main/CHANGELOG.md) says whether you have to. Two things are different with several servers:

**Uploads.** Every server needs the same pictures, so put the folder `media` on a disk that all of them see.

**News.** Every server keeps finished pages in its own memory. When an editor publishes on one of them, the others show the page itself at once, but a list of pages, such as the front page, may be up to a minute old.

> [!TIP]
> Cloud Storage and S3 for the pictures, and Redis for finished pages, are planned. Future versions will support them.
>
> If your project can't wait, you can write your own. For pictures, that is a type for the setting [Storage](../reference/configuration.md#storage). It has five methods: `Save`, `Get`, `Delete`, `URL` and `Exists`. For finished pages, it is one for the setting [Cache](../reference/configuration.md#cache). It has three methods: `Get`, `Set` and `Incr`.
