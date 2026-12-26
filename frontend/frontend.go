// Package frontend has the admin's React app as npm run build made it. Each release has the files, and in the
// repository there is only about.txt.
package frontend

import "embed"

//go:embed all:dist
var Dist embed.FS
