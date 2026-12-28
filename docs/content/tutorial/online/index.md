---
title: Put it online
description: One small server, a few commands, and The Harbour Post has readers.
meta:
  title: "Deploy a Go site: Docker, nginx, HTTPS, systemd"
  description: Run your site in a Docker container, or as one file with systemd, on a small Linux server with nginx and HTTPS. With backups and updates for both.
weight: 7
also: deploy deployment production hosting server systemd nginx caddy apache proxy proxy_pass certbot letsencrypt certificate ssl https domain dns ip address firewall environment docker dockerfile docker-compose compose container image volume
thing: ship
things: [lock, cog, crate, server, browser, signpost, buoy]
choices: [way, server]
---

The Harbour Post is ready for readers, and in this chapter it moves to a server. The smallest Linux one that you can rent is enough, and a domain can wait until the end. Which way would you like to go?

## Two values from outside

The secret key signs the sessions of everybody who is signed in, so nobody else may know it. `gotail init` has made a long random one for you, but it is in `main.go`, where everybody who can read your code can read it, too. Copy it, because you need it in a moment. Then take it from the environment, together with the public address of the site:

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

Where there is no `gotail` command, `openssl rand -base64 48` does the same. If a key ever gets into the wrong hands, put a new one in its place, and start the program again. Everybody has to sign in then, and nothing else is lost.

## Build the program

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 \
  go build -ldflags="-s -w" -o app .
```

That is all there is to deploy: one file, `app`, of about 20 MB. The admin, your templates and your styles are in it. It is made for Linux, whatever your own computer runs. If your server has an ARM processor, write `arm64`. `CGO_ENABLED=0` does without the C libraries of your computer, and `-s -w` leaves out what only a debugger needs.

In PowerShell that is:

```powershell
$env:CGO_ENABLED = "0"; $env:GOOS = "linux"; $env:GOARCH = "amd64"
go build -ldflags="-s -w" -o app .
Remove-Item Env:CGO_ENABLED, Env:GOOS, Env:GOARCH
```

What is not in it is your content: that is in `gotail.db` and in the folder `media`.

## Start it on the server {#start-the-container data-for="docker"}

Copy `app` to your server, into a folder such as `/srv/YOUR_PROJECT`, and create two files next to it. The `Dockerfile` puts the program into an image:

```dockerfile {file="Dockerfile"}
FROM alpine:3
RUN apk add --no-cache tzdata
COPY --chmod=755 app /usr/local/bin/
USER 1000
WORKDIR /data
CMD ["app"]
```

And `docker-compose.yaml` says how it runs. Fill in the IP address of your server and your time zone. Without `TZ` the container is in UTC, and so are the times on your site. Then put the new key from `gotail secret` in place of `YOUR_SECRET_KEY`, in the file on your server and nowhere else:

```yaml {file="docker-compose.yaml"}
services:
  app:
    build: .
    restart: always
    network_mode: host
    environment:
      BASE_URL: http://YOUR_SERVER_IP
      SECRET_KEY: YOUR_SECRET_KEY
      TZ: Europe/Paris
    volumes:
      - ./data:/data
```

**Your content is not in the container.** A container is thrown away whenever there is a new version, and nothing that matters may go with it. So `gotail.db` and `media` are in the folder `data`, next to this file. With `network_mode: host` the program answers on the port that is in your `main.go`, `8080` if you have not changed it, and only to the server itself.

Hide the key from everybody else, make the folder, and start the program:

```sh
chmod 600 docker-compose.yaml
mkdir -p data
sudo chown -R 1000:1000 data
docker compose up -d --build
docker compose logs -f
```

In the container the program runs as user 1000, so the folder has to belong to that user. If you want to go on with the stories you've made locally, stop the program there, and put `gotail.db` and `media` into `data` before the third line.

The last line shows what the program prints, until you press Ctrl+C. If you left your database at home, the link for the first account is there. It works after the next step.

**For a new version of your site**, build the program again, replace `app` on the server, and run `docker compose up -d --build`. GoTail changes the tables by itself when a struct has changed.

## Start it on the server {data-for="ancestors"}

Copy `app` to your server, into a folder such as `/srv/YOUR_PROJECT`. If you want to go on with the stories you've made locally, stop the program there, and put `gotail.db` and `media` beside it. Then give the folder to an account that can do nothing but run the program:

```sh
sudo useradd --system YOUR_PROJECT
sudo chown -R YOUR_PROJECT: /srv/YOUR_PROJECT
sudo chmod 750 /srv/YOUR_PROJECT /srv/YOUR_PROJECT/app
```

Now the server needs two files. The first one has the values from outside. Fill in the IP address of your server and your time zone. Without `TZ`, most servers are in UTC, and so are the times on your site. Then put the new key from `gotail secret` in place of `YOUR_SECRET_KEY`, in the file on your server and nowhere else:

```text {file="/etc/YOUR_PROJECT.env"}
SECRET_KEY=YOUR_SECRET_KEY
BASE_URL=http://YOUR_SERVER_IP
TZ=Europe/Paris
```

The second one is for systemd, which looks after the programs on most Linux servers. It starts yours, and starts it again when it stops:

```ini {file="/etc/systemd/system/YOUR_PROJECT.service"}
[Service]
User=YOUR_PROJECT
WorkingDirectory=/srv/YOUR_PROJECT
ExecStart=/srv/YOUR_PROJECT/app
EnvironmentFile=/etc/YOUR_PROJECT.env
Restart=always

[Install]
WantedBy=multi-user.target
```

Hide the key from everybody else, and start the program:

```sh
sudo chmod 600 /etc/YOUR_PROJECT.env
sudo systemctl enable --now YOUR_PROJECT
sudo journalctl -u YOUR_PROJECT -o cat -f
```

The last line shows what the program prints, until you press Ctrl+C. If you left your database at home, the link for the first account is there. It works after the next step.

**For a new version of your site**, build the program again, and copy `app` into your home folder on the server. This puts it in place of the old one, and starts it:

```sh
sudo install -o YOUR_PROJECT -m 750 app /srv/YOUR_PROJECT/app
sudo systemctl restart YOUR_PROJECT
```

GoTail changes the tables by itself when a struct has changed.

## Let your readers in

The program answers on `localhost:8080`, and only to its own computer. A web server in front of it passes on what your readers ask for. Take the one that you know. The files are where Debian and Ubuntu have them:

```nginx {file="/etc/nginx/sites-enabled/default" for="nginx"}
server {
	listen 80;
	listen [::]:80;
	server_name YOUR_SERVER_IP;

	# Without this, nginx refuses a picture of more than 1 MB.
	client_max_body_size 40m;

	location / {
		proxy_pass http://127.0.0.1:8080;
		# The site, and the visitor's address for the audit log:
		proxy_set_header Host $host;
		proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
	}
}
```

```sh {for="nginx"}
sudo systemctl reload nginx
```

```caddy {file="/etc/caddy/Caddyfile" for="Caddy"}
:80 {
	reverse_proxy localhost:8080
}
```

```sh {for="Caddy"}
sudo systemctl reload caddy
```

```apache {file="/etc/apache2/sites-enabled/000-default.conf" for="Apache"}
<VirtualHost *:80>
	# GoTail has to know which site is meant.
	ProxyPreserveHost On
	ProxyPass / http://127.0.0.1:8080/
</VirtualHost>
```

```sh {for="Apache"}
sudo a2enmod proxy_http
sudo systemctl restart apache2
```

Open `http://YOUR_SERVER_IP`, and read your own newspaper. If nothing answers, a firewall may be in the way: port 80 has to be open.

## Give it a name

An IP address is fine for a first look. But nobody remembers it, and without HTTPS others can read along on the way, your password included. For a name and for HTTPS you need a domain.

When you have one, add an `A` record with the IP address of your server, on the website where you bought it. Then tell your web server the name:

```nginx {file="/etc/nginx/sites-enabled/default" at="in place of server_name YOUR_SERVER_IP;" for="nginx"}
server_name YOUR_DOMAIN;
```

```sh {for="nginx"}
sudo systemctl reload nginx
# This gets a certificate, and changes the file to HTTPS.
sudo apt install certbot python3-certbot-nginx
sudo certbot --nginx -d YOUR_DOMAIN
```

```caddy {file="/etc/caddy/Caddyfile" for="Caddy"}
# With a name in place of :80, Caddy gets a certificate for HTTPS.
YOUR_DOMAIN {
	reverse_proxy localhost:8080
}
```

```sh {for="Caddy"}
sudo systemctl reload caddy
```

```apache {file="/etc/apache2/sites-enabled/000-default.conf" at="below <VirtualHost *:80>" for="Apache"}
ServerName YOUR_DOMAIN
```

```sh {for="Apache"}
sudo systemctl reload apache2
# This gets a certificate, and adds a second file for HTTPS.
sudo apt install certbot python3-certbot-apache
sudo certbot --apache -d YOUR_DOMAIN
```

HTTPS needs port 443, so that has to be open as well. And GoTail has to know its new address:

In `docker-compose.yaml`, write `BASE_URL: https://YOUR_DOMAIN`, and run `docker compose up -d`.
{data-for="docker"}

In `/etc/YOUR_PROJECT.env`, write `BASE_URL=https://YOUR_DOMAIN`, and run `sudo systemctl restart YOUR_PROJECT`.
{data-for="ancestors"}

From now on you sign in at `https://YOUR_DOMAIN/admin/`, and only there.

## Keep it safe

Save your content on another computer, every night: the folder `media`, and a copy of the database. SQLite itself makes the best one while the program is running:

```sh {data-for="docker"}
sudo apt install sqlite3
sudo sqlite3 data/gotail.db ".backup backup.db"
```

```sh {data-for="ancestors"}
sudo apt install sqlite3
sudo sqlite3 /srv/YOUR_PROJECT/gotail.db \
  ".backup /srv/YOUR_PROJECT/backup.db"
```

Copy the file itself only while the program is stopped.

To bring it back, run `docker compose stop`, put `backup.db` in place of `data/gotail.db`, delete `data/gotail.db-wal` and `data/gotail.db-shm`, and put your pictures into `data/media`. Then repeat `sudo chown -R 1000:1000 data`, and start the program again with `docker compose up -d`.
{data-for="docker"}

To bring it back, stop the program with `sudo systemctl stop YOUR_PROJECT`, put `backup.db` in place of `gotail.db` and `media` beside it, and delete `gotail.db-wal` and `gotail.db-shm`. Then repeat `sudo chown -R YOUR_PROJECT: /srv/YOUR_PROJECT`, and start the program again.
{data-for="ancestors"}

## What you have now

A newspaper on the internet, with stories, authors and a newsroom. When it grows, [move it to PostgreSQL](../../guides/postgresql.md). When it needs something that GoTail does not have, [extend the admin](../../guides/extend/index.md).
