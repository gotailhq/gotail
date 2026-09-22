package admin

import (
	"context"
	"net/http"
	"strconv"
	"strings"

	"github.com/gotailhq/gotail/core/audit"
)

// This file turns admin requests into audit entries.
//
// Recording happens in one middleware wrapped around the authenticated JSON
// API, not in the handlers: every state-changing request is therefore audited
// the moment its route is registered, and a handler that forgets to log cannot
// exist. A handler that knows something worth keeping (a page title, the account
// it just deleted) adds one line — Audit(r, "…", details) — and the middleware
// picks that up when it writes the row.
//
// The action name is derived from the route, so the vocabulary is visible in
// one place: routeAction below.

// auditState is the per-request scratch space between handlers and the audit
// middleware: a handler records what it did, or marks the request as already
// recorded or skipped, and the middleware reads it once the handler has run.
// It travels as a pointer on the request context, so what a handler writes is
// what the middleware that created it sees.
type auditState struct {
	summary  string
	details  string
	recorded bool // a row was already written where the event happened
	skip     bool
}

// auditStateOf returns the audit scratch space for a request, or nil when the
// request is not being audited (the sign-in routes, say).
func auditStateOf(r *http.Request) *auditState {
	st, _ := r.Context().Value(auditStateKey).(*auditState)
	return st
}

// Audit attaches a human-readable summary (and optional extra JSON) to the
// audit row the middleware will write for the current request. Calling it is
// optional and only ever adds detail: the action, who, when and the outcome are
// recorded either way.
//
//	admin.Audit(r, "Published “Home”")
//	admin.Audit(r, "Deleted account "+u.Email, `{"email":"`+u.Email+`"}`)
func Audit(r *http.Request, summary string, details ...string) {
	if r == nil {
		return
	}
	st := auditStateOf(r)
	if st == nil {
		return
	}
	st.summary = summary
	if len(details) > 0 {
		st.details = strings.Join(details, " ")
	}
}

// skipped marks the current request as not to be audited (used by sign-in and
// sign-out, which are recorded where they happen because no session-based
// middleware can see them).
func skipped(r *http.Request) {
	if st := auditStateOf(r); st != nil {
		st.skip = true
	}
}

// record writes one audit entry, ignoring failures: an audit write must never
// fail the action it describes.
//
// Every entry in the log is written here, so the audit switch (SetAuditEnabled)
// is checked in this one place.
func (s *Server) record(r *http.Request, e audit.Entry) {
	if s.audit == nil || s.auditOff {
		return
	}
	e.IPAddress = clientIP(r)
	if err := s.audit.Record(r.Context(), e); err != nil {
		s.logf("audit: %v", err)
	}
	if st := auditStateOf(r); st != nil {
		st.recorded = true
	}
}

// recordAction writes an entry where it happens, for the events no middleware
// sees: a failed sign-in (no session yet), a sign-out (the session is gone by
// the time the response is written) and a refused permission check. The status
// is passed in because inside a middleware or handler the response has not been
// written yet.
func (s *Server) recordAction(r *http.Request, userID *uint, action, objectType string, objectID *uint, status int, summary string) {
	if st := auditStateOf(r); st != nil && st.recorded {
		return
	}
	if s.audit == nil || s.auditOff {
		return
	}
	entry := audit.Entry{
		UserID:     userID,
		Action:     action,
		ObjectType: objectType,
		ObjectID:   objectID,
		Status:     status,
	}
	if summary != "" {
		entry.Details = jsonDetails(summary, "")
	}
	s.record(r, entry)
}

// jsonDetails builds the Details column: a summary plus optional extra JSON.
func jsonDetails(summary, extra string) string {
	switch {
	case summary == "":
		return extra
	case extra == "":
		return `{"summary":` + strconv.Quote(summary) + `}`
	default:
		return `{"summary":` + strconv.Quote(summary) + `,` + strings.TrimPrefix(strings.TrimSpace(extra), "{")
	}
}

// auditMiddleware records every state-changing admin request once the handler
// has finished, so the row carries the real outcome (including a refusal).
func (s *Server) auditMiddleware() middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			st := &auditState{}
			r = r.WithContext(context.WithValue(r.Context(), auditStateKey, st))
			wrapped := &statusWriter{ResponseWriter: w}

			next.ServeHTTP(wrapped, r)

			if r.Method == http.MethodGet || r.Method == http.MethodHead || r.Method == http.MethodOptions {
				return // reads are not audited
			}
			if st.skip || st.recorded {
				return // sign-in/out or an event already recorded where it happened
			}
			sess := currentSession(r)
			if sess == nil {
				return // unauthenticated: nothing to attribute
			}
			info := routeInfoFor(r)
			if info.Action == "" {
				return
			}

			id := sess.UserID
			status := wrapped.status
			if status == 0 {
				status = http.StatusOK
			}
			entry := audit.Entry{
				UserID:     &id,
				Action:     info.Action,
				ObjectType: info.ObjectType,
				ObjectID:   info.ObjectID,
				Status:     status,
			}
			if st.summary != "" || st.details != "" {
				entry.Details = jsonDetails(st.summary, st.details)
			}
			s.record(r, entry)
		})
	}
}

// routeInfo is the action and object a request maps to.
type routeInfo struct {
	Action     string
	ObjectType string
	ObjectID   *uint
}

// routeAction is the audit vocabulary: the route a request took, the action it
// is recorded as, and the kind of object it touched. It is deliberately a table
// rather than logic per handler, so the whole vocabulary can be read (and
// reviewed) in one place.
//
// The key is the route pattern with its parameter segments written as "{id}" /
// "{name}", without the method — which is what the mux matched and what
// routePattern returns. A route missing from the table still gets an entry: the
// action falls back to <first segment>.<verb> and the object id is read from the
// body when the path has none.
var routeAction = map[string]routeInfo{
	"/admin/api/pages":                                           {Action: "page.create", ObjectType: "page"},
	"/admin/api/pages/{id}":                                      {Action: "page.update", ObjectType: "page"},
	"/admin/api/pages/{id}/publish":                              {Action: "page.publish", ObjectType: "page"},
	"/admin/api/pages/{id}/unpublish":                            {Action: "page.unpublish", ObjectType: "page"},
	"/admin/api/pages/{id}/revisions/{revId}/restore":            {Action: "page.revision.restore", ObjectType: "page"},
	"/admin/api/snippets/{table}":                                {Action: "snippet.create", ObjectType: "snippet"},
	"/admin/api/snippets/{table}/{id}":                           {Action: "snippet.update", ObjectType: "snippet"},
	"/admin/api/snippets/{table}/{id}/revisions/{revId}/restore": {Action: "snippet.revision.restore", ObjectType: "snippet"},
	"/admin/api/media":                                           {Action: "media.create", ObjectType: "media"},
	"/admin/api/media/upload":                                    {Action: "media.upload", ObjectType: "media"},
	"/admin/api/media/{id}":                                      {Action: "media.update", ObjectType: "media"},
	"/admin/api/documents":                                       {Action: "document.create", ObjectType: "document"},
	"/admin/api/documents/upload":                                {Action: "document.upload", ObjectType: "document"},
	"/admin/api/documents/{id}":                                  {Action: "document.update", ObjectType: "document"},
	"/admin/api/users":                                           {Action: "user.create", ObjectType: "user"},
	"/admin/api/users/{id}":                                      {Action: "user.update", ObjectType: "user"},
	"/admin/api/users/{id}/toggle-active":                        {Action: "user.toggle_active", ObjectType: "user"},
	"/admin/api/users/{id}/toggle-superuser":                     {Action: "user.toggle_superuser", ObjectType: "user"},
	"/admin/api/roles":                                           {Action: "group.create", ObjectType: "group"},
	"/admin/api/roles/{name}":                                    {Action: "group.update", ObjectType: "group"},
	"/admin/api/settings/{table}":                                {Action: "setting.update", ObjectType: "setting"},
	"/admin/api/sites":                                           {Action: "site.create", ObjectType: "site"},
	"/admin/api/sites/{id}":                                      {Action: "site.update", ObjectType: "site"},
}

// deleteActions overrides the verb for deletions, which share a route with
// updates (DELETE /pages/{id}).
func deleteAction(info routeInfo) routeInfo {
	verb := info.Action
	if i := strings.LastIndex(verb, "."); i >= 0 {
		verb = verb[:i] + ".delete"
	}
	info.Action = verb
	return info
}

// objectBodyKeys are the request-body fields that name the object being acted
// on when the path carries no id (a create).
var objectBodyKeys = []string{"parent", "page_id", "user_id", "id"}

// routePattern is the matched route without its method: net/http stores
// "GET /admin/api/pages/{id}" in Request.Pattern, while the vocabulary above
// (and the log) wants the path alone.
func routePattern(r *http.Request) string {
	if i := strings.IndexByte(r.Pattern, ' '); i >= 0 {
		return r.Pattern[i+1:]
	}
	return r.Pattern
}

// routeInfoFor derives the audit action, object type and object id for a
// request. Parameters are read from the matched route, never from the raw path,
// so /admin/api/pages/12/revisions/3/compare cannot be mistaken for page 12.
func routeInfoFor(r *http.Request) routeInfo {
	full := routePattern(r)
	info, known := routeAction[full]
	if !known {
		info = deriveAction(full, r.Method)
	}
	if r.Method == http.MethodDelete {
		info = deleteAction(info)
	}

	// The object id is the id segment that belongs to the object itself: the
	// first {id} before any sub-resource ({revId}, a literal like "revisions").
	if info.ObjectType != "" {
		if id, ok := firstEntityID(r); ok {
			info.ObjectID = &id
		} else if id := bodyEntityID(r); id != 0 {
			info.ObjectID = &id
		}
	}
	return info
}

// deriveAction is the fallback for a route that is not in the table: it keeps
// coverage complete when a route is added, at the cost of a coarser name.
func deriveAction(fullPath, method string) routeInfo {
	verb := "create"
	switch method {
	case http.MethodPut, http.MethodPatch:
		verb = "update"
	case http.MethodDelete:
		verb = "delete"
	}
	segments := strings.Split(strings.TrimPrefix(fullPath, "/admin/api/"), "/")
	if len(segments) == 0 || segments[0] == "" {
		return routeInfo{}
	}
	object := segments[0]
	action := object + "." + verb
	// A literal sub-resource names the action: /pages/{id}/revisions → page.revisions.
	params := 0
	for _, seg := range segments[1:] {
		if strings.HasPrefix(seg, "{") {
			params++
			continue
		}
		action = object + "." + seg
	}
	if params > 1 && len(segments) > 1 {
		action = object + "." + verb
	}
	return routeInfo{Action: action, ObjectType: object}
}

// firstEntityID returns the value of the "{id}" path parameter. Only the id of
// the object itself is used: for /pages/{id}/revisions/{revId} the revision id
// must not be mistaken for the page id, and the parameter names differ, so
// asking for "id" resolves to the object's own.
func firstEntityID(r *http.Request) (uint, bool) {
	v := r.PathValue("id")
	if v == "" {
		return 0, false
	}
	n, err := strconv.ParseUint(v, 10, 64)
	if err != nil || n == 0 {
		return 0, false
	}
	return uint(n), true
}

// bodyEntityID reads the object id from a create's body (its parent document,
// for instance), when the route has no id of its own.
func bodyEntityID(r *http.Request) uint {
	for _, key := range objectBodyKeys {
		v := r.PostFormValue(key)
		if v == "" {
			continue
		}
		if n, err := strconv.ParseUint(v, 10, 64); err == nil && n > 0 {
			return uint(n)
		}
	}
	return 0
}

// userIDPtr returns a pointer to id, for the optional actor/target columns.
func userIDPtr(id uint) *uint { return &id }

// sessionUserID is the signed-in account for the current request, or nil.
func sessionUserID(r *http.Request) *uint {
	if sess := currentSession(r); sess != nil {
		return userIDPtr(sess.UserID)
	}
	return nil
}
