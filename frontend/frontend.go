// Package frontend has the admin's React app as npm run build made it. dist is committed, so a
// plain `go build` includes it.
package frontend

import "embed"

//go:embed all:dist
var Dist embed.FS
