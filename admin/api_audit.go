package admin

import (
	"context"
	"encoding/csv"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gotailhq/gotail/core/audit"
	"github.com/gotailhq/gotail/core/auth"
)

// auditRow is one entry in the Audit log list. The actor's email is resolved
// here (the row stores the id) and "who" stays empty for an action nobody was
// signed in for, such as a failed sign-in.
type auditRow struct {
	ID         uint   `json:"id"`
	Action     string `json:"action"`
	UserID     uint   `json:"user_id,omitempty"`
	User       string `json:"user,omitempty"`
	ObjectType string `json:"object_type,omitempty"`
	ObjectID   uint   `json:"object_id,omitempty"`
	Summary    string `json:"summary,omitempty"`
	Details    string `json:"details,omitempty"`
	IPAddress  string `json:"ip_address,omitempty"`
	Status     int    `json:"status"`
	Failed     bool   `json:"failed"`
	CreatedAt  string `json:"created_at"`
}

// auditDisabled answers 404 when the audit log is turned off, so the three
// audit endpoints behave as if they did not exist (which is what a project that
// disabled auditing wants: no screen, no API, no data). It returns true when it
// has answered.
func (s *Server) auditDisabled(w http.ResponseWriter, r *http.Request) bool {
	if !s.auditOff {
		return false
	}
	apiError(w, http.StatusNotFound, "The audit log is disabled.")
	return true
}

// apiAuditList returns one page of audit entries, newest first, with the total
// count so the SPA can paginate. Filters: q, action, object_type, user_id and
// failed=1.
func (s *Server) apiAuditList(w http.ResponseWriter, r *http.Request) {
	if s.auditDisabled(w, r) {
		return
	}
	if s.audit == nil {
		apiError(w, http.StatusInternalServerError, "audit log is not available")
		return
	}
	filter, ok := s.auditFilter(w, r)
	if !ok {
		return
	}

	entries, total, err := s.audit.List(r.Context(), filter)
	if err != nil {
		apiError(w, http.StatusInternalServerError, err.Error())
		return
	}
	emails := s.auditEmails(r.Context(), entries)
	rows := make([]auditRow, 0, len(entries))
	for _, e := range entries {
		rows = append(rows, auditRowOf(e, emails))
	}
	writeJSON(w, http.StatusOK, H{
		"rows":        rows,
		"total":       total,
		"page":        filter.Page,
		"per_page":    filter.PerPage,
		"search_help": auditSearchHelp,
	})
}

// apiAuditActions lists the distinct actions recorded, for the filter dropdown.
func (s *Server) apiAuditActions(w http.ResponseWriter, r *http.Request) {
	if s.auditDisabled(w, r) {
		return
	}
	if s.audit == nil {
		apiError(w, http.StatusInternalServerError, "audit log is not available")
		return
	}
	actions, err := s.audit.Actions(r.Context())
	if err != nil {
		apiError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, H{"actions": actions})
}

// apiAuditExport streams the selected entries as a CSV file. The same filters as
// the list apply, so "everything" is what the screen is currently showing; with
// no filters that is the whole log.
//
// It streams: rows are read and written one at a time, so exporting a large log
// does not load it into memory. Nothing is written to the response until the
// entries are fetched, so a failure still answers with JSON.
func (s *Server) apiAuditExport(w http.ResponseWriter, r *http.Request) {
	if s.auditDisabled(w, r) {
		return
	}
	if s.audit == nil {
		apiError(w, http.StatusInternalServerError, "audit log is not available")
		return
	}
	filter, ok := s.auditFilter(w, r)
	if !ok {
		return
	}
	filter.Page, filter.PerPage = 0, 0 // everything that matches

	entries, total, err := s.audit.List(r.Context(), filter)
	if err != nil {
		apiError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.recordAction(r, sessionUserID(r), "audit.export", "audit", nil, http.StatusOK,
		fmt.Sprintf("Exported %d audit entries", total))

	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+auditFileName()+`"`)
	w.Header().Set("Cache-Control", "no-store")

	csvOut := csv.NewWriter(w)
	if err := csvOut.Write(csvHeader); err != nil {
		s.logf("audit export: writing header: %v", err)
		return
	}
	emails := s.auditEmails(r.Context(), entries)
	for _, e := range entries {
		if err := csvOut.Write(csvRow(e, emails)); err != nil {
			s.logf("audit export: writing row: %v", err)
			return
		}
	}
	csvOut.Flush()
	if err := csvOut.Error(); err != nil {
		s.logf("audit export: %v", err)
	}
}

// csvHeader is the exported column order. It mirrors the screen, plus the fields
// the screen only shows as sub-text (object id, status).
var csvHeader = []string{"created_at", "user", "action", "object_type", "object_id", "summary", "details", "status", "result", "ip_address"}

// csvRow renders one entry as CSV fields.
func csvRow(e audit.Entry, emails map[uint]string) []string {
	user := ""
	if e.UserID != nil {
		user = auditUser(emails, *e.UserID)
	}
	objectID := ""
	if e.ObjectID != nil {
		objectID = strconv.FormatUint(uint64(*e.ObjectID), 10)
	}
	result := "ok"
	if e.Status >= 400 {
		result = "failed"
	}
	return []string{
		e.CreatedAt.UTC().Format(time.RFC3339),
		user,
		e.Action,
		e.ObjectType,
		objectID,
		summaryOf(e.Details),
		e.Details,
		strconv.Itoa(e.Status),
		result,
		e.IPAddress,
	}
}

// auditFileName is the download name, stamped with the day so several exports
// can coexist in a downloads folder.
func auditFileName() string {
	return "audit-log-" + time.Now().UTC().Format("2006-01-02") + ".csv"
}

// auditFilter reads the list filters shared by the list and the export. A date
// that cannot be understood is refused rather than ignored: silently dropping a
// bound would answer a narrower question with a wider log.
func (s *Server) auditFilter(w http.ResponseWriter, r *http.Request) (audit.Filter, bool) {
	paging := parseListPaging(r)
	filter := audit.Filter{
		Query:      paging.Query,
		Action:     strings.TrimSpace(r.URL.Query().Get("action")),
		ObjectType: strings.TrimSpace(r.URL.Query().Get("object_type")),
		FailedOnly: r.URL.Query().Get("failed") == "1",
		Page:       paging.Page,
		PerPage:    paging.PerPage,
	}
	if id := r.URL.Query().Get("user_id"); id != "" {
		if n, err := strconv.Atoi(id); err == nil && n > 0 {
			filter.UserID = uint(n)
		}
	}

	// from is inclusive, to is inclusive of the whole day it names.
	if raw := strings.TrimSpace(r.URL.Query().Get("from")); raw != "" {
		from, err := parseAuditTime(raw, false)
		if err != nil {
			apiError(w, http.StatusBadRequest, "Invalid from date: use 2026-09-18 or a full timestamp.")
			return filter, false
		}
		filter.From = from
	}
	if raw := strings.TrimSpace(r.URL.Query().Get("to")); raw != "" {
		to, err := parseAuditTime(raw, true)
		if err != nil {
			apiError(w, http.StatusBadRequest, "Invalid to date: use 2026-09-18 or a full timestamp.")
			return filter, false
		}
		filter.To = to
	}
	if !filter.From.IsZero() && !filter.To.IsZero() && !filter.From.Before(filter.To) {
		apiError(w, http.StatusBadRequest, "The start of the range must be before its end.")
		return filter, false
	}
	// "What did Anna do?" is one of the first questions an audit log is asked, so
	// the searched text is matched against the acting account's email as well.
	// The accounts are resolved here because the audit store deliberately knows
	// nothing about them.
	if filter.Query != "" {
		filter.ActorsByWord = s.actorsByWord(r, filter.Query)
	}
	return filter, true
}

// actorsByWord resolves each word of the search to the accounts whose email
// contains it, so a row can be matched by who acted.
//
// Per word, not per query, so the two ways of asking the same question both
// work: "anna.svensson" finds her entries because the word matches her address,
// and "anna publish" finds what she published because "anna" matches her as an
// actor while "publish" matches the action.
func (s *Server) actorsByWord(r *http.Request, query string) map[string][]uint {
	out := make(map[string][]uint)
	for _, word := range audit.QueryWords(query) {
		if ids := s.actorIDsMatching(r, word); len(ids) > 0 {
			out[word] = ids
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// actorIDsMatching returns the ids of the accounts whose email contains the
// searched word.
func (s *Server) actorIDsMatching(r *http.Request, word string) []uint {
	var ids []uint
	err := s.db.WithContext(r.Context()).
		Table(auth.UserTable()).
		Where(`email LIKE ? ESCAPE '\'`, likePattern(word)).
		Limit(200). // enough accounts to match a person's name; not a user directory
		Pluck("id", &ids).Error
	if err != nil {
		s.logf("audit search: resolving accounts: %v", err)
		return nil
	}
	return ids
}

// auditSearchHelp documents what the search box looks at, for the UI's
// placeholder and its help text.
const auditSearchHelp = "action, object, details, address or who did it"

// auditDateLayouts are the accepted forms of a date or timestamp bound: the day
// the picker sends, and a full timestamp for API callers who want an exact
// moment.
var auditDateLayouts = []string{time.RFC3339, "2006-01-02"}

// parseAuditTime reads a date bound. A plain date means the whole UTC day: its
// start for a lower bound, and the start of the next day for an upper bound, so
// that "to = today" includes today rather than stopping at midnight.
func parseAuditTime(raw string, upper bool) (time.Time, error) {
	for _, layout := range auditDateLayouts {
		t, err := time.ParseInLocation(layout, raw, time.UTC)
		if err != nil {
			continue
		}
		if upper && layout == "2006-01-02" {
			t = t.AddDate(0, 0, 1)
		}
		return t.UTC(), nil
	}
	return time.Time{}, fmt.Errorf("unrecognized date %q", raw)
}

// auditRowOf resolves one entry for the API: the actor's email, the summary a
// handler attached to the request, and whether the action was refused.
func auditRowOf(e audit.Entry, emails map[uint]string) auditRow {
	row := auditRow{
		ID:         e.ID,
		Action:     e.Action,
		ObjectType: e.ObjectType,
		IPAddress:  e.IPAddress,
		Status:     e.Status,
		Failed:     e.Status >= 400,
		CreatedAt:  e.CreatedAt.UTC().Format("2006-01-02T15:04:05Z"),
		Details:    e.Details,
	}
	if e.UserID != nil {
		row.UserID = *e.UserID
		row.User = auditUser(emails, *e.UserID)
	}
	if e.ObjectID != nil {
		row.ObjectID = *e.ObjectID
	}
	row.Summary = summaryOf(e.Details)
	return row
}

// auditEmails resolves the actors named by entries, keyed by account id: one
// query for the rows being shown rather than one per row. Ids are asked for in
// chunks so a whole-log export stays inside a statement's parameter limit.
func (s *Server) auditEmails(ctx context.Context, entries []audit.Entry) map[uint]string {
	out := make(map[uint]string, len(entries))
	wanted := make([]uint, 0, len(entries))
	seen := make(map[uint]bool, len(entries))
	for _, e := range entries {
		if e.UserID != nil && *e.UserID != 0 && !seen[*e.UserID] {
			seen[*e.UserID] = true
			wanted = append(wanted, *e.UserID)
		}
	}
	const chunk = 500
	for len(wanted) > 0 {
		n := min(chunk, len(wanted))
		var rows []struct {
			ID    uint
			Email string
		}
		if err := s.db.WithContext(ctx).Table(auth.UserTable()).Select("id", "email").
			Where("id IN ?", wanted[:n]).Scan(&rows).Error; err != nil {
			return out
		}
		for _, row := range rows {
			if row.Email != "" {
				out[row.ID] = row.Email
			}
		}
		wanted = wanted[n:]
	}
	return out
}

// auditUser names one account, falling back to "#id" for a deleted account (the
// log outlives the account it names).
func auditUser(emails map[uint]string, id uint) string {
	if email, ok := emails[id]; ok {
		return email
	}
	return "#" + strconv.FormatUint(uint64(id), 10)
}

// summaryOf pulls the "summary" field out of an entry's details JSON, so the
// list can show a sentence without the SPA parsing JSON per row.
func summaryOf(details string) string {
	const key = `"summary":"`
	i := strings.Index(details, key)
	if i < 0 {
		return ""
	}
	rest := details[i+len(key):]
	var out strings.Builder
	for j := 0; j < len(rest); j++ {
		switch rest[j] {
		case '\\':
			if j+1 < len(rest) {
				j++
				out.WriteByte(rest[j])
			}
		case '"':
			return out.String()
		default:
			out.WriteByte(rest[j])
		}
	}
	return out.String()
}
