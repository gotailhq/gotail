// Package main embeds the assets `gotail init` writes into a new project. They
// live as files rather than as string literals so they can be edited and diffed
// as what they are: an SVG.
package main

import _ "embed"

// markSVG is the GoTail mark the scaffolded landing screen shows. It is written
// to static/ in the project, which the site serves at /static/*.
//
//go:embed assets/gotail-mark.svg
var markSVG string

// githubMarkSVG is the GitHub mark the scaffolded top bar links to. It is drawn
// with currentColor, so it follows the text colour it is placed against.
//
//go:embed assets/github-mark.svg
var githubMarkSVG string
