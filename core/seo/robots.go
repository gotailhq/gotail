package seo

import (
	"fmt"
	"strings"
)

// RobotsConfig controls robots.txt generation.
type RobotsConfig struct {
	SitemapURL string   // base URL of the site; empty omits the Sitemap: line
	UserAgents []string // agents the rules apply to; empty means "User-agent: *"
	Disallows  []string // path prefixes to disallow
}

// RobotsTXT renders a robots.txt document.
func RobotsTXT(cfg RobotsConfig) string {
	var b strings.Builder
	for _, ua := range cfg.UserAgents {
		fmt.Fprintf(&b, "User-agent: %s\n", ua)
	}
	if len(cfg.UserAgents) == 0 {
		b.WriteString("User-agent: *\n")
	}
	for _, d := range cfg.Disallows {
		fmt.Fprintf(&b, "Disallow: %s\n", d)
	}
	if cfg.SitemapURL != "" {
		fmt.Fprintf(&b, "\nSitemap: %s\n", strings.TrimRight(cfg.SitemapURL, "/")+"/sitemap.xml")
	}
	return b.String()
}
