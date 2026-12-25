package blocks

import (
	"context"
	"errors"
	"fmt"
	"html"
	"html/template"
	"net/url"
	"strings"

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
	src, _ := embedSrc(b.URL)
	return src
}

func (b EmbedBlock) RenderPublic(_ context.Context) (template.HTML, error) {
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

// embedSrc converts a YouTube/Vimeo watch URL to its embeddable player URL.
func embedSrc(raw string) (string, bool) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return "", false
	}
	host := strings.ToLower(u.Hostname())
	switch host {
	case "www.youtube.com", "youtube.com":
		id := u.Query().Get("v")
		if id == "" && strings.HasPrefix(u.Path, "/embed/") {
			id = strings.TrimPrefix(u.Path, "/embed/")
		}
		if id == "" {
			return "", false
		}
		return "https://www.youtube-nocookie.com/embed/" + id, true
	case "youtu.be":
		id := strings.TrimPrefix(u.Path, "/")
		if id == "" {
			return "", false
		}
		return "https://www.youtube-nocookie.com/embed/" + id, true
	case "vimeo.com", "player.vimeo.com":
		id := strings.TrimPrefix(u.Path, "/")
		if id == "" {
			return "", false
		}
		return "https://player.vimeo.com/video/" + id, true
	default:
		return "", false
	}
}
