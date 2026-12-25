package admin

import (
	"math"
	"net/http"
	"strconv"
	"strings"

	"gotail.org/core/streamfield"
)

// listPaging is the parsed query of a list endpoint. Without page or per_page the whole
// list is returned; ID asks for a single item.
type listPaging struct {
	Query   string
	Page    int
	PerPage int // 0 = unpaginated
	ID      uint
	// Exclude leaves out these pages with everything below them, for the move dialog: a
	// page cannot go under itself or under another page that is moving.
	Exclude []uint
}

const defaultPerPage = 20

func parseListPaging(r *http.Request) listPaging {
	q := r.URL.Query()
	p := listPaging{Query: strings.TrimSpace(q.Get("q")), Page: 1}
	if v := q.Get("page"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			p.Page = n
		}
	}
	if v := q.Get("per_page"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			p.PerPage = n
		} else {
			p.PerPage = defaultPerPage
		}
	}
	if p.Page > 1 && p.PerPage == 0 {
		p.PerPage = defaultPerPage
	}
	if p.PerPage > 0 {
		p.Page = min(p.Page-1, math.MaxInt/p.PerPage) + 1 // so that the rows before it can be counted
	}
	p.ID = parseID(q.Get("id"))
	for _, part := range strings.Split(q.Get("exclude"), ",") {
		if id := parseID(part); id != 0 {
			p.Exclude = append(p.Exclude, id)
		}
	}
	return p
}

// effectivePerPage is the per_page of a list response: the total when there is no paging.
func effectivePerPage(p listPaging, total int) int {
	if p.PerPage > 0 {
		return p.PerPage
	}
	return total
}

// listFilter parses a comma-separated parameter ("formats=pdf,docx") into a set of
// canonical values. An empty one returns nil, meaning no filter.
func listFilter(raw string) map[string]bool {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	out := map[string]bool{}
	for _, part := range strings.Split(raw, ",") {
		if part = streamfield.CanonicalExt(strings.TrimSpace(part)); part != "" {
			out[part] = true
		}
	}
	return out
}

// mimesForFormats turns formats ("jpeg", "pdf") into MIME types, ignoring unknown ones.
func mimesForFormats(formats map[string]bool) []string {
	if len(formats) == 0 {
		return nil
	}
	out := make([]string, 0, len(formats))
	for ext := range formats {
		out = append(out, streamfield.MimesForExt(ext)...)
	}
	return out
}
