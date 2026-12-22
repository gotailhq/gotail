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

// PathForURL is the reverse of RelativeURL. It is "" for a URL that no page can have.
func (p Path) PathForURL(url string) Path {
	for _, slug := range strings.Split(strings.Trim(url, "/"), "/") {
		if slug == "" {
			continue
		}
		if ValidateSlug(slug) != nil {
			return ""
		}
		p = p.ChildPath(slug)
	}
	return p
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
