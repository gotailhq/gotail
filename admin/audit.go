package admin

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/gotailhq/gotail/core/audit"
)

// One middleware records every state-changing request with a session, so no handler can
// forget to. A handler may add a summary with Audit; the action comes from the route.

// auditState carries what a handler says about its request to the audit middleware.
type auditState struct {
	kind, name string // the object, such as "page" and its title
	objectID   uint
	summary    string
	details    map[string]any
	recorded   bool // a row was already written where the event happened
}

// auditStateOf returns the request's audit state, or nil when it is not being audited.
func auditStateOf(r *http.Request) *auditState {
	st, _ := r.Context().Value(auditStateKey).(*auditState)
	return st
}

// Audit adds a summary, and optionally names and values, to the request's audit entry. The
// action, the account and the outcome are recorded either way.
//
//	admin.Audit(r, "Sent the report", "to", "anna@example.com")
func Audit(r *http.Request, summary string, details ...any) {
	if r == nil {
		return
	}
	st := auditStateOf(r)
	if st == nil {
		return
	}
	st.summary, st.details = summary, map[string]any{}
	for i := 0; i+1 < len(details); i += 2 {
		st.details[fmt.Sprint(details[i])] = details[i+1]
	}
}

// auditObject names the object of a request for its audit entry, as it was before. kind is
// what a person would call it. An id of 0 leaves the one in the route.
func auditObject(r *http.Request, kind string, id uint, name string) {
	if st := auditStateOf(r); st != nil && st.kind == "" {
		st.kind, st.objectID, st.name = kind, id, name
	}
}

var auditVerbs = map[string]string{
	"create": "Created", "update": "Changed", "delete": "Deleted", "upload": "Uploaded",
	"publish": "Published", "unpublish": "Unpublished", "move": "Moved",
	"submit": "Asked for a review of", "withdraw": "Withdrew the review of", "approve": "Approved", "reject": "Sent back",
	"restore": "Restored an earlier version of",
}

// auditSummary words an action on an object, such as "Published page “Home”".
func auditSummary(action, kind, name string, failed bool) string {
	verb, object := action[strings.LastIndex(action, ".")+1:], kind
	if name != "" {
		object += " “" + name + "”"
	}
	if failed {
		return "Could not " + verb + " " + object
	}
	return auditVerbs[verb] + " " + object
}

// record writes one audit entry. A failure is only logged: it must never fail the action.
func (s *Server) record(r *http.Request, e audit.Entry) {
	if s.audit == nil || s.auditOff {
		return
	}
	e.IPAddress = clientIP(r)
	if err := s.audit.Record(context.WithoutCancel(r.Context()), e); err != nil {
		s.logf("audit: %v", err)
	}
	if st := auditStateOf(r); st != nil {
		st.recorded = true
	}
}

// recordAction writes an entry on the spot, unless the request already has one.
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
	entry.Details = audit.Details(summary, nil)
	s.record(r, entry)
}

// auditMiddleware records state-changing requests once the handler has finished, so that
// the entry has the real outcome.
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
			if st.recorded {
				return
			}
			sess := currentSession(r)
			if sess == nil {
				return // unauthenticated: nothing to attribute
			}
			info := routeInfoFor(r)
			if st.objectID != 0 {
				info.ObjectID = &st.objectID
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
			if st.summary == "" && st.name != "" {
				st.summary = auditSummary(info.Action, st.kind, st.name, status >= 400)
			}
			entry.Details = audit.Details(st.summary, st.details)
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

// routeAction maps a route pattern, without its method, to its audit action and object
// type. Extension routes are named after the extension.
var routeAction = map[string]routeInfo{
	"/admin/api/pages":                                           {Action: "page.create", ObjectType: "page"},
	"/admin/api/pages/bulk":                                      {Action: "page.bulk", ObjectType: "page"},
	"/admin/api/pages/{id}":                                      {Action: "page.update", ObjectType: "page"},
	"/admin/api/pages/{id}/publish":                              {Action: "page.publish", ObjectType: "page"},
	"/admin/api/pages/{id}/unpublish":                            {Action: "page.unpublish", ObjectType: "page"},
	"/admin/api/pages/{id}/submit":                               {Action: "page.submit", ObjectType: "page"},
	"/admin/api/pages/{id}/withdraw":                             {Action: "page.withdraw", ObjectType: "page"},
	"/admin/api/pages/{id}/approve":                              {Action: "page.approve", ObjectType: "page"},
	"/admin/api/pages/{id}/send-back":                            {Action: "page.reject", ObjectType: "page"},
	"/admin/api/pages/{id}/revisions/{revId}/restore":            {Action: "page.revision.restore", ObjectType: "page"},
	"/admin/api/snippets/{table}":                                {Action: "snippet.create", ObjectType: "snippet"},
	"/admin/api/snippets/{table}/{id}":                           {Action: "snippet.update", ObjectType: "snippet"},
	"/admin/api/snippets/{table}/{id}/revisions/{revId}/restore": {Action: "snippet.revision.restore", ObjectType: "snippet"},
	"/admin/api/media/upload":                                    {Action: "media.upload", ObjectType: "media"},
	"/admin/api/media/{id}":                                      {Action: "media.update", ObjectType: "media"},
	"/admin/api/documents/upload":                                {Action: "document.upload", ObjectType: "document"},
	"/admin/api/documents/{id}":                                  {Action: "document.update", ObjectType: "document"},
	"/admin/api/users":                                           {Action: "user.create", ObjectType: "user"},
	"/admin/api/users/{id}":                                      {Action: "user.update", ObjectType: "user"},
	"/admin/api/roles":                                           {Action: "group.create", ObjectType: "group"},
	"/admin/api/roles/{name}":                                    {Action: "group.update", ObjectType: "group"},
	"/admin/api/settings/{table}":                                {Action: "setting.update", ObjectType: "setting"},
	"/admin/api/sites":                                           {Action: "site.create", ObjectType: "site"},
	"/admin/api/sites/{id}":                                      {Action: "site.update", ObjectType: "site"},
	"/admin/api/redirects":                                       {Action: "redirect.create", ObjectType: "redirect"},
	"/admin/api/redirects/{id}":                                  {Action: "redirect.update", ObjectType: "redirect"},
}

// deleteAction gives a deletion its own verb, since it shares a route with the update.
func deleteAction(info routeInfo) routeInfo {
	verb := info.Action
	if i := strings.LastIndex(verb, "."); i >= 0 {
		verb = verb[:i] + ".delete"
	}
	info.Action = verb
	return info
}

// routePattern is the matched route without its method.
func routePattern(r *http.Request) string {
	if i := strings.IndexByte(r.Pattern, ' '); i >= 0 {
		return r.Pattern[i+1:]
	}
	return r.Pattern
}

// routeInfoFor derives the audit action, object type and object id of a request.
func routeInfoFor(r *http.Request) routeInfo {
	full := routePattern(r)
	info, known := routeAction[full]
	if !known {
		info = extensionInfo(full, r.Method)
	}
	if r.Method == http.MethodDelete {
		info = deleteAction(info)
	}

	if id, ok := pathID(r, "id"); ok {
		info.ObjectID = &id
	}
	return info
}

// extensionInfo names a request to an extension, such as "ext.charts.create".
func extensionInfo(pattern, method string) routeInfo {
	name, _, _ := strings.Cut(strings.TrimPrefix(pattern, "/admin/api/ext/"), "/")
	verb := "create"
	if method == http.MethodPut || method == http.MethodPatch {
		verb = "update"
	}
	return routeInfo{Action: "ext." + name + "." + verb, ObjectType: name}
}

func userIDPtr(id uint) *uint { return &id }

// sessionUserID is the signed-in account for the current request, or nil.
func sessionUserID(r *http.Request) *uint {
	if sess := currentSession(r); sess != nil {
		return userIDPtr(sess.UserID)
	}
	return nil
}
