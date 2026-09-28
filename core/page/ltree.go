package page

import (
	"database/sql/driver"
	"fmt"
	"strings"
)

// Ltree is a custom GORM type for the PostgreSQL ltree materialized-path
// column. On non-PostgreSQL databases (e.g. SQLite in
// tests) the value is stored as plain text, which keeps subtree queries
// portable via prefix matching.
type Ltree string

// String returns the dot-separated path, e.g. "root.blog.my_post".
func (l Ltree) String() string { return string(l) }

// Segments splits the path into its dot-separated segments.
func (l Ltree) Segments() []string {
	if l == "" {
		return nil
	}
	s := string(l)
	n := strings.Count(s, ".") + 1
	out := make([]string, 0, n)
	start := 0
	for i := 0; i < len(s); i++ {
		if s[i] == '.' {
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	return append(out, s[start:])
}

// Depth is the number of segments minus one: "root" has depth 0.
func (l Ltree) Depth() int { return len(l.Segments()) - 1 }

// ChildPath returns the ltree path of a child with the given slug.
func (l Ltree) ChildPath(slug string) Ltree {
	return Ltree(string(l) + "." + slug)
}

// IsAncestorOf reports whether l is an ancestor of (or equal to) other.
func (l Ltree) IsAncestorOf(other Ltree) bool {
	if l == other {
		return true
	}
	prefix := string(l) + "."
	return len(other) > len(l) && string(other)[:len(prefix)] == prefix
}

// PathForURL is the reverse of RelativeURL: the path below l that a
// site-relative URL names, one segment per URL part.
func (l Ltree) PathForURL(url string) Ltree {
	out := l
	for _, seg := range strings.Split(strings.Trim(url, "/"), "/") {
		if seg == "" {
			continue
		}
		out = out.ChildPath(seg)
	}
	return out
}

// Slug returns the final path segment.
func (l Ltree) Slug() string {
	segs := l.Segments()
	if len(segs) == 0 {
		return ""
	}
	return segs[len(segs)-1]
}

// GormDataType declares the column type for PostgreSQL.
func (l Ltree) GormDataType() string { return "ltree" }

// Value implements driver.Valuer.
func (l Ltree) Value() (driver.Value, error) { return string(l), nil }

// Scan implements sql.Scanner.
func (l *Ltree) Scan(value any) error {
	switch v := value.(type) {
	case string:
		*l = Ltree(v)
	case []byte:
		*l = Ltree(v)
	case nil:
		*l = ""
	default:
		return fmt.Errorf("page: cannot scan %T into Ltree", value)
	}
	return nil
}

// JoinPath joins a parent path and a slug into a child path.
func JoinPath(parent, slug string) Ltree { return Ltree(parent).ChildPath(slug) }
