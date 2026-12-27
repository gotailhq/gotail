package blocks

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"html"
	"html/template"
	"net/url"
	"regexp"
	"strings"
	"time"

	"gotail.org/core/streamfield"
)

// EmbedBlock embeds media by URL: YouTube and Vimeo in a player, the rest as a link.
type EmbedBlock struct {
	URL string `json:"url"`
}

func (b EmbedBlock) Type() string      { return "embed" }
func (b EmbedBlock) ScalarKey() string { return "url" }

func (b EmbedBlock) Meta() streamfield.BlockMeta {
	return streamfield.BlockMeta{Label: "Embed", Icon: "video", Description: "Embedded video or media", Category: "Media"}
}

func (b EmbedBlock) Validate() error {
	if b.URL == "" {
		return errors.New("the URL is empty")
	}
	if !validURL(b.URL) {
		return notURL(b.URL)
	}
	return nil
}

// Player is the address of the video in the player of YouTube or Vimeo, or "".
func (b EmbedBlock) Player() string {
	u, err := url.Parse(b.URL)
	if err != nil || u.Scheme != "http" && u.Scheme != "https" {
		return ""
	}
	switch strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.") {
	case "youtube.com", "m.youtube.com", "music.youtube.com", "youtube-nocookie.com", "youtu.be":
		return youTubePlayer(u)
	case "vimeo.com", "player.vimeo.com":
		return vimeoPlayer(u)
	}
	return ""
}

func (b EmbedBlock) RenderPublic(_ context.Context) (template.HTML, error) {
	if !validURL(b.URL) {
		return template.HTML(html.EscapeString(b.URL)), nil
	}
	if src := b.Player(); src != "" {
		return template.HTML(fmt.Sprintf(
			`<iframe class="embed" src="%s" width="560" height="315" frameborder="0" allowfullscreen></iframe>`,
			html.EscapeString(src))), nil
	}
	return template.HTML(fmt.Sprintf(`<a href="%s">%s</a>`, html.EscapeString(b.URL), html.EscapeString(b.URL))), nil
}

func (b EmbedBlock) Describe() streamfield.BlockView {
	return streamfield.ViewOf(b, "embed")
}

var (
	youTubeID = regexp.MustCompile(`^[\w-]+$`)
	// The ID, and the hash that opens an unlisted video.
	vimeoPath = regexp.MustCompile(`^/(?:(?:channels|ondemand)/[^/]+/|(?:groups/[^/]+|manage)/videos/|(?:(?:album|showcase)/\d+/)?video/)?(\d+)(?:/([0-9a-f]+))?/?$`)
)

func youTubePlayer(u *url.URL) string {
	kind, id, _ := strings.Cut(strings.Trim(u.Path, "/"), "/")
	query := u.Query()
	switch {
	case query.Get("v") != "":
		id = query.Get("v")
	case strings.EqualFold(u.Hostname(), "youtu.be"):
		id = kind
	case kind != "embed" && kind != "shorts" && kind != "live":
		return ""
	}
	if !youTubeID.MatchString(id) {
		return ""
	}
	player := &url.URL{Scheme: "https", Host: "www.youtube-nocookie.com", Path: "/embed/" + id}
	if kind == "embed" {
		player.RawQuery = u.RawQuery // it is for the player already
	} else if start := seconds(query.Get("t")); start > 0 {
		player.RawQuery = fmt.Sprint("start=", start)
	}
	return player.String()
}

// seconds reads a start time such as "90", "90s" or "1m30s".
func seconds(t string) int {
	d, err := time.ParseDuration(t)
	if err != nil {
		d, _ = time.ParseDuration(t + "s")
	}
	return int(d.Seconds())
}

func vimeoPlayer(u *url.URL) string {
	found := vimeoPath.FindStringSubmatch(u.Path)
	if found == nil {
		return ""
	}
	player := &url.URL{Scheme: "https", Host: "player.vimeo.com", Path: "/video/" + found[1]}
	if strings.EqualFold(u.Hostname(), player.Host) {
		player.RawQuery = u.RawQuery
	} else if hash := cmp.Or(found[2], u.Query().Get("h")); hash != "" {
		player.RawQuery = "h=" + url.QueryEscape(hash)
	}
	if strings.HasPrefix(u.Fragment, "t=") {
		player.Fragment = u.Fragment // where it starts
	}
	return player.String()
}
