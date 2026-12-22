package admin

import (
	"context"
	"net/http"
	"strconv"
	"strings"

	"github.com/gotailhq/gotail/core/audit"
)

// One middleware records every state-changing request with a session, so no handler can
// forget to. A handler may add a summary with Audit; the action comes from the route.

// auditState carries what a handler says about its request to the audit middleware.
type auditState struct {
	summary  string
	details  string
	recorded bool // a row was already written where the event happened
	skip     bool
}

// auditStateOf returns the request's audit state, or nil when it is not being audited.
func auditStateOf(r *http.Request) *auditState {
	st, _ := r.Context().Value(auditStateKey).(*auditState)
	return st
}

// Audit adds a summary, and optionally extra JSON, to the request's audit entry. The
// action, the account and the outcome are recorded either way.
//
//	admin.Audit(r, "Deleted the author", `{"name":"Anna"}`)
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

// skipped marks a request as recorded by its handler, so the middleware adds no entry.
func skipped(r *http.Request) {
	if st := auditStateOf(r); st != nil {
		st.skip = true
	}
}

// record writes one audit entry. A failure is only logged: it must never fail the action.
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

// recordAction writes an entry on the spot, unless the request already has one. The
// status is passed in because the response has not been written yet.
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
			if st.skip || st.recorded {
				return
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

// routeAction maps a route pattern, without its method, to its audit action and object
// type. deriveAction names the routes that are missing here.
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

// deleteAction gives a deletion its own verb, since it shares a route with the update.
func deleteAction(info routeInfo) routeInfo {
	verb := info.Action
	if i := strings.LastIndex(verb, "."); i >= 0 {
		verb = verb[:i] + ".delete"
	}
	info.Action = verb
	return info
}

// objectBodyKeys are the form fields that may name the object when the path has no id.
var objectBodyKeys = []string{"parent", "page_id", "user_id", "id"}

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
		info = deriveAction(full, r.Method)
	}
	if r.Method == http.MethodDelete {
		info = deleteAction(info)
	}

	if info.ObjectType != "" {
		if id, ok := firstEntityID(r); ok {
			info.ObjectID = &id
		} else if id := bodyEntityID(r); id != 0 {
			info.ObjectID = &id
		}
	}
	return info
}

// deriveAction names a route that is not in routeAction.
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
	// A literal sub-resource names the action: /pages/{id}/revisions is pages.revisions.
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

// firstEntityID returns the {id} path parameter. A revision's own id is {revId}.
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

// bodyEntityID reads the object id from a form body. It does not look into a JSON body.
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

func userIDPtr(id uint) *uint { return &id }

// sessionUserID is the signed-in account for the current request, or nil.
func sessionUserID(r *http.Request) *uint {
	if sess := currentSession(r); sess != nil {
		return userIDPtr(sess.UserID)
	}
	return nil
}
