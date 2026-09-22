package admin

import (
	"encoding/csv"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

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
func (s *Server) auditDisabled(c *gin.Context) bool {
	if !s.auditOff {
		return false
	}
	apiError(c, http.StatusNotFound, "The audit log is disabled.")
	return true
}

// apiAuditList returns one page of audit entries, newest first, with the total
// count so the SPA can paginate. Filters: q, action, object_type, user_id and
// failed=1.
func (s *Server) apiAuditList(c *gin.Context) {
	if s.auditDisabled(c) {
		return
	}
	if s.audit == nil {
		apiError(c, http.StatusInternalServerError, "audit log is not available")
		return
	}
	filter, ok := s.auditFilter(c)
	if !ok {
		return
	}

	entries, total, err := s.audit.List(c.Request.Context(), filter)
	if err != nil {
		apiError(c, http.StatusInternalServerError, err.Error())
		return
	}
	rows := make([]auditRow, 0, len(entries))
	for _, e := range entries {
		rows = append(rows, s.auditRowOf(c, e))
	}
	c.JSON(http.StatusOK, gin.H{
		"rows":        rows,
		"total":       total,
		"page":        filter.Page,
		"per_page":    filter.PerPage,
		"search_help": auditSearchHelp,
	})
}

// apiAuditActions lists the distinct actions recorded, for the filter dropdown.
func (s *Server) apiAuditActions(c *gin.Context) {
	if s.auditDisabled(c) {
		return
	}
	if s.audit == nil {
		apiError(c, http.StatusInternalServerError, "audit log is not available")
		return
	}
	actions, err := s.audit.Actions(c.Request.Context())
	if err != nil {
		apiError(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, gin.H{"actions": actions})
}

// apiAuditExport streams the selected entries as a CSV file. The same filters as
// the list apply, so "everything" is what the screen is currently showing; with
// no filters that is the whole log.
//
// It streams: rows are read and written one at a time, so exporting a large log
// does not load it into memory. Nothing is written to the response until the
// entries are fetched, so a failure still answers with JSON.
func (s *Server) apiAuditExport(c *gin.Context) {
	if s.auditDisabled(c) {
		return
	}
	if s.audit == nil {
		apiError(c, http.StatusInternalServerError, "audit log is not available")
		return
	}
	filter, ok := s.auditFilter(c)
	if !ok {
		return
	}
	filter.Page, filter.PerPage = 0, 0 // everything that matches

	entries, total, err := s.audit.List(c.Request.Context(), filter)
	if err != nil {
		apiError(c, http.StatusInternalServerError, err.Error())
		return
	}
	s.recordAction(c, sessionUserID(c), "audit.export", "audit", nil, http.StatusOK,
		fmt.Sprintf("Exported %d audit entries", total))

	c.Header("Content-Type", "text/csv; charset=utf-8")
	c.Header("Content-Disposition", `attachment; filename="`+auditFileName()+`"`)
	c.Header("Cache-Control", "no-store")

	w := csv.NewWriter(c.Writer)
	if err := w.Write(csvHeader); err != nil {
		s.logf("audit export: writing header: %v", err)
		return
	}
	for _, e := range entries {
		if err := w.Write(s.csvRow(c, e)); err != nil {
			s.logf("audit export: writing row: %v", err)
			return
		}
	}
	w.Flush()
	if err := w.Error(); err != nil {
		s.logf("audit export: %v", err)
	}
}

// csvHeader is the exported column order. It mirrors the screen, plus the fields
// the screen only shows as sub-text (object id, status).
var csvHeader = []string{"created_at", "user", "action", "object_type", "object_id", "summary", "details", "status", "result", "ip_address"}

// csvRow renders one entry as CSV fields.
func (s *Server) csvRow(c *gin.Context, e audit.Entry) []string {
	user := ""
	if e.UserID != nil {
		user = s.emailOf(c, *e.UserID)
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
func (s *Server) auditFilter(c *gin.Context) (audit.Filter, bool) {
	paging := parseListPaging(c)
	filter := audit.Filter{
		Query:      paging.Query,
		Action:     strings.TrimSpace(c.Query("action")),
		ObjectType: strings.TrimSpace(c.Query("object_type")),
		FailedOnly: c.Query("failed") == "1",
		Page:       paging.Page,
		PerPage:    paging.PerPage,
	}
	if id := c.Query("user_id"); id != "" {
		if n, err := strconv.Atoi(id); err == nil && n > 0 {
			filter.UserID = uint(n)
		}
	}

	// from is inclusive, to is inclusive of the whole day it names.
	if raw := strings.TrimSpace(c.Query("from")); raw != "" {
		from, err := parseAuditTime(raw, false)
		if err != nil {
			apiError(c, http.StatusBadRequest, "Invalid from date: use 2026-09-18 or a full timestamp.")
			return filter, false
		}
		filter.From = from
	}
	if raw := strings.TrimSpace(c.Query("to")); raw != "" {
		to, err := parseAuditTime(raw, true)
		if err != nil {
			apiError(c, http.StatusBadRequest, "Invalid to date: use 2026-09-18 or a full timestamp.")
			return filter, false
		}
		filter.To = to
	}
	if !filter.From.IsZero() && !filter.To.IsZero() && !filter.From.Before(filter.To) {
		apiError(c, http.StatusBadRequest, "The start of the range must be before its end.")
		return filter, false
	}
	// "What did Anna do?" is one of the first questions an audit log is asked, so
	// the searched text is matched against the acting account's email as well.
	// The accounts are resolved here because the audit store deliberately knows
	// nothing about them.
	if filter.Query != "" {
		filter.ActorsByWord = s.actorsByWord(c, filter.Query)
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
func (s *Server) actorsByWord(c *gin.Context, query string) map[string][]uint {
	out := make(map[string][]uint)
	for _, word := range audit.QueryWords(query) {
		if ids := s.actorIDsMatching(c, word); len(ids) > 0 {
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
func (s *Server) actorIDsMatching(c *gin.Context, word string) []uint {
	var ids []uint
	err := s.db.WithContext(c.Request.Context()).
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
func (s *Server) auditRowOf(c *gin.Context, e audit.Entry) auditRow {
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
		row.User = s.emailOf(c, *e.UserID)
	}
	if e.ObjectID != nil {
		row.ObjectID = *e.ObjectID
	}
	row.Summary = summaryOf(e.Details)
	return row
}

// emailOf resolves an account id to its email, falling back to "#id" when the
// account has been deleted (the log outlives the account it names).
func (s *Server) emailOf(c *gin.Context, id uint) string {
	var row struct{ Email string }
	if err := s.db.WithContext(c.Request.Context()).Table(auth.UserTable()).Select("email").Where("id = ?", id).Scan(&row).Error; err != nil || row.Email == "" {
		return "#" + strconv.FormatUint(uint64(id), 10)
	}
	return row.Email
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
