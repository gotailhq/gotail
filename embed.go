package gotail

import "io/fs"

var embedded fs.FS

// Embed takes the project's templates and its StaticDir, packed into the program with go:embed. The file embed.go of a new
// project calls it before main runs. A folder that is on the disk as well when the program starts goes first, so that an
// edit shows at once. Without this call, both folders are read from the disk.
func Embed(files fs.FS) { embedded = files }
