---
title: Go live with PostgreSQL
description: For a site with many editors, or more than one server.
weight: 12
also: postgres database scale backup redis load balancer
thing: barrel
things: [barrel, pencil, plug, server, buoy]
---

SQLite is a good home for a site on one server, also for a busy one. PostgreSQL is the better one when many people write at the same time, when you have more than one server, or when somebody else looks after your databases.

## Start with an empty database

```sql
CREATE USER harbour WITH PASSWORD 'secret';
CREATE DATABASE harbour OWNER harbour;
```

GoTail makes its tables at the first start. It does not copy what is in an SQLite file, so switch before there is much to lose.

## Change two lines

```sh
go get gorm.io/driver/postgres
```

In `main.go`, open the other database:

```go {file="main.go" at="in place of gorm.Open(sqlite.Open"}
	db, err := gorm.Open(postgres.Open(os.Getenv("DATABASE_URL")), &gorm.Config{})
```

```go {file="main.go" at="in place of glebarez/sqlite"}
	"gorm.io/driver/postgres"
```

If `os` is not among your imports yet, add it. The address of the database comes from the environment, like the secret key:

```sh
export DATABASE_URL="postgres://harbour:secret@localhost:5432/harbour?TimeZone=Europe/Paris"
```

`TimeZone` is the zone of your server. It makes sure that a time comes back exactly as somebody typed it, also when a connection pooler such as PgBouncer is in between.

When the database is on the same server as your program, tell systemd to wait for it. Without that, the program may give up while the server is still starting:

```ini
[Unit]
After=postgresql.service

[Service]
RestartSec=5
```

## Limit the connections

Go opens as many connections as it likes, and PostgreSQL has 100 for everybody. Leave some for others:

```go {file="main.go" at="above // Keep the SecretKey"}
	pool, err := db.DB()
	if err != nil {
		log.Fatal(err)
	}
	pool.SetMaxOpenConns(20)
	pool.SetMaxIdleConns(20)

```

## More than one server

Several copies of your program can work on one database. When you start a new version, they change the tables one after the other, so you can replace them one at a time. Two things they have to share:

**Uploads.** Every server needs the same pictures. Put `media` on a disk that all of them see, or give the setting [Storage](../reference/configuration.md#storage) a type of yours that keeps files somewhere else. It has five methods: `Save`, `Get`, `Delete`, `URL` and `Exists`.

**News.** Every server keeps finished pages in its own memory. When an editor publishes on one of them, the others show the page itself at once, but a list of pages, such as the front page, may be up to a minute old. If that is too long, give the setting [Cache](../reference/configuration.md#cache) something that all of them share, such as Redis. It has four methods: `Get`, `Set`, `Delete` and `Incr`.

## Save it every night

```sh
pg_dump "${DATABASE_URL%%\?*}" > new.sql && mv new.sql harbour.sql
```

`pg_dump` does not know `TimeZone`, so this leaves out what stands behind the question mark. And when it fails, the file from last night is still there. Save the folder `media` as well, or wherever your pictures are.
