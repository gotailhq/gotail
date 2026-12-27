package page

import (
	"database/sql/driver"
	"fmt"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

// Path is a page's place in the tree: the slugs from the root down, "root.blog.my_post".
type Path string

// String returns the path as text.
func (p Path) String() string { return string(p) }

// Segments splits the path into its slugs.
func (p Path) Segments() []string {
	if p == "" {
		return nil
	}
	return strings.Split(string(p), ".")
}

// Depth is the number of segments minus one: "root" has depth 0.
func (p Path) Depth() int { return len(p.Segments()) - 1 }

// ChildPath returns the path of a child with the given slug.
func (p Path) ChildPath(slug string) Path { return p + "." + Path(slug) }

// IsAncestorOf reports whether p is an ancestor of (or equal to) other.
func (p Path) IsAncestorOf(other Path) bool {
	return p == other || strings.HasPrefix(string(other), string(p)+".")
}

// MaxURLPathLength is the longest page address whose path is looked up. A limit keeps
// PathForURL from spending time and memory on an address that no page can have.
const MaxURLPathLength = 64 << 10

// PathForURL is the reverse of RelativeURL. It is "" for a URL that no page can have.
func (p Path) PathForURL(url string) Path {
	url = strings.Trim(url, "/")
	if url == "" {
		return p
	}
	if len(url) > MaxURLPathLength {
		return ""
	}
	var out strings.Builder
	out.Grow(len(p) + len(url))
	out.WriteString(string(p))
	for url != "" {
		slug, rest, _ := strings.Cut(url, "/")
		url = rest
		if slug == "" {
			continue
		}
		if ValidateSlug(slug) != nil {
			return ""
		}
		out.WriteByte('.')
		out.WriteString(slug)
	}
	return Path(out.String())
}

// Slug returns the last segment.
func (p Path) Slug() string { return string(p[strings.LastIndexByte(string(p), '.')+1:]) }

// GormDataType declares the column type.
func (Path) GormDataType() string { return "text" }

// GormDBDataType makes PostgreSQL compare paths byte by byte, as SQLite does: subtreeWhere
// relies on it.
func (Path) GormDBDataType(db *gorm.DB, _ *schema.Field) string {
	if db.Dialector.Name() == "postgres" {
		return `text COLLATE "C"`
	}
	return "text"
}

// Value implements driver.Valuer.
func (p Path) Value() (driver.Value, error) { return string(p), nil }

// Scan implements sql.Scanner.
func (p *Path) Scan(value any) error {
	switch v := value.(type) {
	case string:
		*p = Path(v)
	case []byte:
		*p = Path(v)
	case nil:
		*p = ""
	default:
		return fmt.Errorf("page: cannot scan %T into a Path", value)
	}
	return nil
}

// RelativeURL returns the public URL of a page under base ("/" for base
// itself), or "" when the page is not under base.
func RelativeURL(base, path Path) string {
	if !base.IsAncestorOf(path) {
		return ""
	}
	if base == path {
		return "/"
	}
	// base is a strict ancestor here, so path is base + "." + the rest.
	return "/" + strings.ReplaceAll(string(path[len(base)+1:]), ".", "/")
}

func parentPathOf(path Path) Path {
	segs := path.Segments()
	if len(segs) <= 1 {
		return ""
	}
	return Path(strings.Join(segs[:len(segs)-1], "."))
}

// pathUpperBound is the exclusive end of a subtree's path range: "{" sorts after every
// character a slug may hold.
func pathUpperBound(path Path) string { return string(path) + ".{" }

// subtreeWhere narrows q to the pages below path, plus path itself when self is true.
func subtreeWhere(q *gorm.DB, path Path, self bool) *gorm.DB {
	if self {
		return q.Where("path = ? OR (path >= ? AND path < ?)", string(path), string(path)+".", pathUpperBound(path))
	}
	return q.Where("path >= ? AND path < ?", string(path)+".", pathUpperBound(path))
}

// childrenWhere narrows q to the pages exactly one segment below path.
func childrenWhere(q *gorm.DB, path Path) *gorm.DB {
	return subtreeWhere(q, path, false).Where("path NOT LIKE ?", string(path)+".%.%")
}

// withoutSubtreesWhere leaves out the given paths and everything below them.
func withoutSubtreesWhere(q *gorm.DB, paths []string) *gorm.DB {
	for _, p := range paths {
		q = q.Where("NOT (path = ? OR (path >= ? AND path < ?))", p, p+".", pathUpperBound(Path(p)))
	}
	return q
}
