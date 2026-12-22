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

// auditRow is one entry in the Audit log list. User is empty when nobody was signed in.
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

// auditDisabled answers 404 when the audit log is off, and reports whether it did.
func (s *Server) auditDisabled(w http.ResponseWriter, r *http.Request) bool {
	if !s.auditOff {
		return false
	}
	apiError(w, http.StatusNotFound, "The audit log is disabled.")
	return true
}

// apiAuditList returns one page of audit entries, newest first. Filters: q, action,
// object_type, user_id, failed=1, from and to.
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

// apiAuditExport sends the entries matching the list's filters as a CSV file.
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

// csvHeader has to match the order of csvRow.
var csvHeader = []string{"created_at", "user", "action", "object_type", "object_id", "summary", "details", "status", "result", "ip_address"}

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

func auditFileName() string {
	return "audit-log-" + time.Now().UTC().Format("2006-01-02") + ".csv"
}

// auditFilter reads the filters of the list and the export. A bad date is refused,
// because ignoring it would return more than was asked for.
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
	// The audit store knows nothing about accounts, so who acted is resolved here.
	if filter.Query != "" {
		filter.ActorsByWord = s.actorsByWord(r, filter.Query)
	}
	return filter, true
}

// actorsByWord maps each word of the search to the accounts whose email contains it, so
// that "anna publish" finds what Anna published.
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

// auditSearchHelp says what the search box looks at, for the UI.
const auditSearchHelp = "action, object, details, address or who did it"

var auditDateLayouts = []string{time.RFC3339, "2006-01-02"}

// parseAuditTime reads a date bound in UTC. A plain date as the upper bound means the
// start of the next day, so that the day itself is included.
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

// auditEmails returns the emails of the accounts that acted, by id. It asks in chunks to
// stay inside a statement's parameter limit.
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

// auditUser names an account by its email, or as "#id" once it has been deleted.
func auditUser(emails map[uint]string, id uint) string {
	if email, ok := emails[id]; ok {
		return email
	}
	return "#" + strconv.FormatUint(uint64(id), 10)
}

// summaryOf pulls the "summary" field out of an entry's details JSON.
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
