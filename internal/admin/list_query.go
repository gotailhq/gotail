package admin

import (
	"math"
	"net/http"
	"strconv"
	"strings"
)

// listPaging is the parsed query of a list endpoint. Without page or per_page the whole
// list is returned; ID asks for a single item, and IDs for those of a list.
type listPaging struct {
	Query   string
	Page    int
	PerPage int // 0 = unpaginated
	ID      uint
	IDs     []uint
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
	p.IDs = idsOf(r, "ids")
	p.Exclude = idsOf(r, "exclude")
	return p
}

// idsOf reads a comma-separated parameter ("exclude=3,8").
func idsOf(r *http.Request, name string) (ids []uint) {
	for part := range strings.SplitSeq(r.URL.Query().Get(name), ",") {
		if id := parseID(part); id != 0 {
			ids = append(ids, id)
		}
	}
	return ids
}

// effectivePerPage is the per_page of a list response: the total when there is no paging.
func effectivePerPage(p listPaging, total int) int {
	if p.PerPage > 0 {
		return p.PerPage
	}
	return total
}

// formatsOf reads a comma-separated parameter ("formats=pdf,docx"). No formats mean no filter.
func formatsOf(r *http.Request) []string {
	var formats []string
	for part := range strings.SplitSeq(r.URL.Query().Get("formats"), ",") {
		if part = strings.TrimSpace(part); part != "" {
			formats = append(formats, part)
		}
	}
	return formats
}
