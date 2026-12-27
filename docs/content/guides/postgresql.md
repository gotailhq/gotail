---
title: Go live with PostgreSQL
description: For a site with many editors, or more than one server.
meta:
  title: Use PostgreSQL instead of SQLite
  description: A few lines in main.go and an empty database, and your site runs on PostgreSQL. With connection limits, several servers and a backup.
weight: 13
project: any
also: postgres database scale backup redis load balancer docker compose systemd
thing: barrel
things: [barrel, barrel, pencil, plug, server, buoy, buoy]
choices: [way]
---

SQLite is a good home for a site on one server, also for a busy one. PostgreSQL is the better one when many people write at the same time, when you have more than one server, or when somebody else looks after your databases.

GoTail does not copy what is in an SQLite file. The new site starts empty, and uses neither the old `gotail.db` nor the old pictures. So switch before there is much to lose. This guide goes on where [Put it online](../tutorial/online/index.md) has ended, in the way that you have chosen there.

## Start with an empty database {data-for="ancestors"}

Install PostgreSQL on your server, and open its prompt:

```sh
sudo apt install postgresql
sudo -u postgres psql
```

Make an account for your program there, and a database that belongs to it:

```sql
CREATE USER gotail WITH PASSWORD 'YOUR_DB_PASSWORD';
CREATE DATABASE gotail OWNER gotail;
```

`gotail secret` makes a good password, too, and so does `openssl rand -hex 24`. GoTail makes its tables at the first start. If somebody else looks after your database, all you need from them is its address.

## Start with an empty database {#a-database-in-a-container data-for="docker"}

In `docker-compose.yaml`, PostgreSQL becomes a second service, with a folder of its own on your server:

```yaml {file="docker-compose.yaml" at="below services:"}
  postgres:
    image: postgres:17
    restart: always
    ports:
      - "127.0.0.1:5432:5432"
    environment:
      POSTGRES_USER: gotail
      POSTGRES_PASSWORD: YOUR_DB_PASSWORD
    volumes:
      - ./postgres:/var/lib/postgresql/data

```

`gotail secret` makes a good password, too, and so does `openssl rand -hex 24`. GoTail makes its tables at the first start.

## Open the other database

```sh
go get gorm.io/driver/postgres
```

`main.go` opens PostgreSQL when there is an address for it. On your own computer there is none, so everything stays as it is there:

```go {file="main.go" at="in place of gorm.Open(sqlite.Open"}
	source := sqlite.Open("gotail.db")
	if address := os.Getenv("DATABASE_URL"); address != "" {
		source = postgres.Open(address)
	}
	db, err := gorm.Open(source, &gorm.Config{})
```

```go {file="main.go" at="below glebarez/sqlite"}
	"gorm.io/driver/postgres"
```

If `os` is not among your imports yet, add it. On the server the address comes from the environment, like the secret key:

```text {file="/etc/YOUR_PROJECT.env" at="below SECRET_KEY=" data-for="ancestors"}
DATABASE_URL=postgres://gotail:YOUR_DB_PASSWORD@localhost:5432/gotail?TimeZone=Europe/Paris
```

```yaml {file="docker-compose.yaml" at="below SECRET_KEY:" data-for="docker"}
      DATABASE_URL: postgres://gotail:YOUR_DB_PASSWORD@localhost:5432/gotail?TimeZone=Europe/Paris
```

`TimeZone` is the zone of your server. It makes sure that a time comes back exactly as somebody typed it, also when a connection pooler such as PgBouncer is in between.

Build the program, put it in place of the old one, and `docker compose up -d --build` starts both services. Until the database is ready, the program tries again every few seconds.
{data-for="docker"}

When the database is on the same server as your program, tell systemd to wait for it. Without that, the program may give up while the server is still starting:
{data-for="ancestors"}

```ini {file="/etc/systemd/system/YOUR_PROJECT.service" at="at the top" data-for="ancestors"}
[Unit]
After=postgresql.service

[Service]
RestartSec=5
```

Build the program, and copy it into your home folder on the server. This puts it in place of the old one, and starts it:
{data-for="ancestors"}

```sh {data-for="ancestors"}
sudo install -o YOUR_PROJECT -m 750 app /srv/YOUR_PROJECT/app
sudo systemctl daemon-reload
sudo systemctl restart YOUR_PROJECT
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

Several copies of your program can work on one database. When you start a new version, they change the tables one after the other, so you can replace them one at a time. Only if a field has [a new name](changes.md#rename-a-field) or another type, stop them all first, because the old version cannot read it any more. Two things they have to share:

**Uploads.** Every server needs the same pictures. Put `media` on a disk that all of them see, or give the setting [Storage](../reference/configuration.md#storage) a type of yours that keeps files somewhere else. It has five methods: `Save`, `Get`, `Delete`, `URL` and `Exists`. `URL` returns `/media/` and the path if GoTail serves the file, or else its whole address. When you move to it, copy every file with the path that it has in `media`. Your content stays the same. The files of deleted pictures and documents are below `trash/`, which should not be public there.

**News.** Every server keeps finished pages in its own memory. When an editor publishes on one of them, the others show the page itself at once, but a list of pages, such as the front page, may be up to a minute old. If that is too long, give the setting [Cache](../reference/configuration.md#cache) something that all of them share, such as Redis. It has three methods: `Get`, `Set` and `Incr`.

## Save it every night {#save-the-container-every-night data-for="docker"}

```sh
docker compose exec -T postgres pg_dump -U gotail > new.sql && mv new.sql backup.sql
```

When it fails, the file from last night is still there. Save the folder `media` as well. But a copy of the folder `postgres` is no backup, because the database writes into it all the time.

To bring it back, the database has to be empty first. Stop your program, make a new database in place of the old one, and put your pictures back into `data/media` before you start it again:

```sh
docker compose stop app
docker compose exec -T postgres dropdb -U gotail gotail
docker compose exec -T postgres createdb -U gotail gotail
docker compose exec -T postgres psql -U gotail -q < backup.sql
sudo chown -R 1000:1000 data
docker compose start app
```

## Save it every night {data-for="ancestors"}

```sh
sudo -u postgres pg_dump gotail > new.sql && mv new.sql backup.sql
```

When it fails, the file from last night is still there. Save the folder `media` as well, or wherever your pictures are.

To bring it back, the database has to be empty first. Stop your program, make a new database in place of the old one, and put your pictures back before you start it again:

```sh
sudo systemctl stop YOUR_PROJECT
sudo -u postgres dropdb gotail
sudo -u postgres createdb -O gotail gotail
sudo -u postgres psql -q gotail < backup.sql
sudo chown -R YOUR_PROJECT: /srv/YOUR_PROJECT
sudo systemctl start YOUR_PROJECT
```
