---
title: Put it online
description: One file on a server, and The Harbour Post has readers.
weight: 7
also: deploy deployment production hosting server systemd caddy https environment
thing: ship
things: [lock, cog, server, signpost, buoy]
---

The Harbour Post is ready for readers. In this chapter it moves to a server: one file, and two values that are different there.

## Two values from outside

The secret key signs the sessions of everybody who is signed in, so nobody else may know it. `gotail init` has made a long random one for you, but it is in `main.go`, where everybody can read it who can read your code. Copy it, because you need it in a moment. Then take it from the environment, together with the public address of the site:

```go {file="main.go" at="in place of SecretKey:"}
		SecretKey: os.Getenv("SECRET_KEY"),
```

```go {file="main.go" at="in place of BaseURL:"}
		BaseURL:   os.Getenv("BASE_URL"),
```

```go {file="main.go" at="below \"log\""}
	"os"
```

On your own computer, put the key that you have copied into the terminal before you start the program. `BASE_URL` may stay empty:

```sh
export SECRET_KEY="the key that was in main.go"
go run .
```

In PowerShell the first line is `$env:SECRET_KEY = "..."`.

**The server gets a key of its own.** Never invent one: what a person makes up, a program can guess. This prints a new one, as long and as random as the first:

```sh
gotail secret
```

Where there is no `gotail` command, `openssl rand -base64 48` does the same. If a key ever gets into the wrong hands, put a new one in its place. Everybody has to sign in again then, and nothing else is lost.

## Build the program

```sh
go build -ldflags="-s -w" -o harbour .
```

That is all there is to deploy. The admin, your templates and your styles are in that file, and it is about 20 MB. `-s -w` leaves out what only a debugger needs. If your server runs Linux and your own computer does not, say so:

```sh
GOOS=linux GOARCH=amd64 go build -ldflags="-s -w" -o harbour .
```

In PowerShell that is:

```powershell
$env:GOOS = "linux"; $env:GOARCH = "amd64"
go build -ldflags="-s -w" -o harbour .
Remove-Item Env:GOOS, Env:GOARCH
```

What is not in it is your content: that is in `gotail.db` and in the folder `media`. Take both with you if you want to go on with the stories you have.

## Start it on the server

Copy the program to your server. There it gets an account and a folder of its own:

```sh
sudo useradd --system harbour
sudo install -d -o harbour -g harbour /srv/harbour
sudo install -m 755 harbour /srv/harbour/harbour
```

If you have brought `gotail.db` and `media`, put them beside it. Then `sudo chown -R harbour: /srv/harbour` makes them the program's own.

The two values go into a file that nobody else can read. This also makes a new key:

```sh
sudo install -m 600 /dev/null /etc/harbour.env
echo "SECRET_KEY=$(openssl rand -base64 48)" | sudo tee -a /etc/harbour.env > /dev/null
echo "BASE_URL=https://harbour.example" | sudo tee -a /etc/harbour.env > /dev/null
```

On most Linux servers systemd looks after the program, and starts it again when it stops:

```ini
# /etc/systemd/system/harbour.service
[Service]
User=harbour
WorkingDirectory=/srv/harbour
ExecStart=/srv/harbour/harbour
EnvironmentFile=/etc/harbour.env
Restart=always

[Install]
WantedBy=multi-user.target
```

```sh
sudo systemctl enable --now harbour
sudo journalctl -u harbour
```

The second command shows what the program prints. If you left your database at home, the link for the first account is there.

## Give it an address

The program answers on `localhost:8080`, and only to its own computer. A web server in front of it takes care of HTTPS. With [Caddy](https://caddyserver.com/) that is three lines:

```caddy
harbour.example {
	reverse_proxy localhost:8080
}
```

Open `https://harbour.example`, and read your own newspaper.

## Keep it safe

Save `gotail.db` and `media` somewhere else, every night. A database that is in use is best copied by SQLite itself:

```sh
sqlite3 gotail.db ".backup backup.db"
```

A new version of your site is a new file. Put it in place of the old one:

```sh
sudo install -m 755 harbour /srv/harbour/harbour
sudo systemctl restart harbour
```

GoTail changes the tables by itself when a struct has changed.

## What you have now

A newspaper on the internet, with stories, authors and a newsroom, that is one program and one folder. When it grows, [move it to PostgreSQL](../../guides/postgresql.md). When it needs something that GoTail does not have, [extend the admin](../../guides/extend.md).
