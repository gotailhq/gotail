package admin

import (
	"cmp"
	"context"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"

	"gotail.org/core/audit"
	"gotail.org/internal/httpstatus"
)

// One middleware records every state-changing request with a session, so no handler can
// forget to. A handler may add a summary with Audit; the action comes from the route.

// auditState carries what a handler says about its request to the audit middleware.
type auditState struct {
	kind, name string // the object, such as "page" and its title
	objectID   uint
	summary    string
	also       string // what the action has done besides, at the end of the summary
	details    map[string]any
	objectType string // instead of the one of the route
	recorded   bool   // a row was already written where the event happened
}

// auditStateOf returns the request's audit state, or nil when it is not being audited.
func auditStateOf(r *http.Request) *auditState {
	st, _ := r.Context().Value(auditStateKey).(*auditState)
	return st
}

// Audit is gotail.Audit.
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

func auditAlso(ctx context.Context, what string) {
	if st, _ := ctx.Value(auditStateKey).(*auditState); st != nil {
		st.also = what
	}
}

var auditVerbs = map[string]string{
	"create": "Created", "duplicate": "Duplicated", "update": "Changed", "delete": "Deleted", "upload": "Uploaded",
	"publish": "Published", "unpublish": "Unpublished", "move": "Moved",
	"schedule": "Scheduled", "unschedule": "Cancelled the schedule of",
	"submit": "Asked for a review of", "withdraw": "Withdrew the review of", "approve": "Approved", "reject": "Sent back",
	"restore": "Restored an earlier version of", "reorder": "Reordered", "discard": "Discarded the draft of",
	"trash_bin.restore": "Restored from the trash bin:", "trash_bin.delete": "Deleted for good:",
	"replace": "Replaced the file of", "media.file.restore": "Brought back an earlier file of", "document.file.restore": "Brought back an earlier file of",
}

// auditSummary words an action on an object, such as "Published page “Home”".
func auditSummary(action, kind, name string, failed bool) string {
	verb, object := action[strings.LastIndex(action, ".")+1:], kind
	if name != "" {
		object += " “" + name + "”"
	}
	if failed {
		switch { // or it would sound as if the object itself were gone, or in the trash bin
		case verb == "discard":
			verb = "discard the draft of"
		case verb == "replace":
			verb = "replace the file of"
		case strings.HasSuffix(action, ".file.restore"):
			verb = "bring back an earlier file of"
		}
		return "Could not " + verb + " " + object
	}
	return cmp.Or(auditVerbs[action], auditVerbs[verb]) + " " + object
}

// record writes one audit entry. A failure is only logged: it must never fail the action.
func (s *Server) record(r *http.Request, e audit.Entry) {
	if s.DisableAudit {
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
func (s *Server) recordAction(r *http.Request, action, objectType string, status int, summary string) {
	if st := auditStateOf(r); st != nil && st.recorded {
		return
	}
	s.record(r, audit.Entry{
		UserID: sessionUserID(r), Action: action, ObjectType: objectType, Status: status, Details: audit.Details(summary, nil),
	})
}

// audited records a request that may change something once next has finished, so that the
// entry has the real outcome.
func (s *Server) audited(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		st := &auditState{}
		r = r.WithContext(context.WithValue(r.Context(), auditStateKey, st))
		wrapped := &httpstatus.Recorder{ResponseWriter: w}
		action, objectType := actionOf(r) // now, because a router in an extension writes its own pattern into r

		defer removeFiles(r) // of an extension
		next.ServeHTTP(wrapped, r)

		if r.Method == http.MethodGet || r.Method == http.MethodHead || r.Method == http.MethodOptions || st.recorded {
			return
		}
		status := wrapped.Status()
		if st.summary == "" && st.name != "" {
			st.summary = auditSummary(action, st.kind, st.name, status >= 400) + st.also
		}
		entry := audit.Entry{
			UserID: sessionUserID(r), Action: action, ObjectType: cmp.Or(st.objectType, objectType), Status: status, Details: audit.Details(st.summary, st.details),
		}
		if id := cmp.Or(st.objectID, parseID(r.PathValue("id"))); id != 0 {
			entry.ObjectID = &id
		}
		s.record(r, entry)
	})
}

// routeActions maps a route, without its method, to what it does with which type of object.
// A deletion shares a route with the update.
var routeActions = map[string]string{
	"/admin/api/pages":                                           "page.create",
	"/admin/api/pages/bulk":                                      "page.bulk",
	"/admin/api/pages/{id}":                                      "page.update",
	"/admin/api/pages/{id}/duplicate":                            "page.duplicate",
	"/admin/api/pages/{id}/publish":                              "page.publish",
	"/admin/api/pages/{id}/unpublish":                            "page.unpublish",
	"/admin/api/pages/{id}/position":                             "page.reorder",
	"/admin/api/pages/{id}/discard":                              "page.discard",
	"/admin/api/pages/{id}/schedule":                             "page.schedule",
	"/admin/api/pages/{id}/unschedule":                           "page.unschedule",
	"/admin/api/pages/{id}/submit":                               "page.submit",
	"/admin/api/pages/{id}/withdraw":                             "page.withdraw",
	"/admin/api/pages/{id}/approve":                              "page.approve",
	"/admin/api/pages/{id}/send-back":                            "page.reject",
	"/admin/api/pages/{id}/revisions/{revId}/restore":            "page.revision.restore",
	"/admin/api/snippets/{table}":                                "snippet.create",
	"/admin/api/snippets/{table}/{id}":                           "snippet.update",
	"/admin/api/snippets/{table}/{id}/revisions/{revId}/restore": "snippet.revision.restore",
	"/admin/api/media/upload":                                    "media.upload",
	"/admin/api/media/{id}":                                      "media.update",
	"/admin/api/media/{id}/file":                                 "media.file.replace",
	"/admin/api/media/{id}/former/{former}/use":                  "media.file.restore",
	"/admin/api/documents/upload":                                "document.upload",
	"/admin/api/documents/{id}":                                  "document.update",
	"/admin/api/documents/{id}/file":                             "document.file.replace",
	"/admin/api/documents/{id}/former/{former}/use":              "document.file.restore",
	"/admin/api/users":                                           "user.create",
	"/admin/api/users/{id}":                                      "user.update",
	"/admin/api/roles":                                           "group.create",
	"/admin/api/roles/{name}":                                    "group.update",
	"/admin/api/settings/{table}":                                "setting.update",
	"/admin/api/sites":                                           "site.create",
	"/admin/api/sites/{id}":                                      "site.update",
	"/admin/api/trash/empty":                                     "trash_bin.empty",
	"/admin/api/trash/{id}":                                      "trash_bin.delete",
	"/admin/api/trash/{id}/restore":                              "trash_bin.restore",
	"/admin/api/redirects":                                       "redirect.create",
	"/admin/api/redirects/{id}":                                  "redirect.update",
}

// actionOf names a request for the audit log, and the type of object that it is about. One
// to an extension is called "ext.charts.create".
func actionOf(r *http.Request) (action, objectType string) {
	pattern := routePattern(r)
	if known, ok := routeActions[pattern]; ok {
		action = known
		objectType, _, _ = strings.Cut(known, ".")
	} else {
		objectType, _, _ = strings.Cut(strings.TrimPrefix(pattern, "/admin/api/ext/"), "/")
		action = "ext." + objectType + ".create"
		if r.Method == http.MethodPut || r.Method == http.MethodPatch {
			action = "ext." + objectType + ".update"
		}
	}
	if r.Method == http.MethodDelete {
		action = action[:strings.LastIndex(action, ".")] + ".delete"
	}
	return action, objectType
}

// routePattern is the matched route without its method.
func routePattern(r *http.Request) string {
	if i := strings.IndexByte(r.Pattern, ' '); i >= 0 {
		return r.Pattern[i+1:]
	}
	return r.Pattern
}

// sessionUserID is the signed-in account for the current request, or nil.
func sessionUserID(r *http.Request) *uint {
	if sess := currentSession(r); sess != nil {
		return &sess.UserID
	}
	return nil
}

// requestCtxKey keys the values the admin keeps on a request context.
type requestCtxKey int

const auditStateKey requestCtxKey = iota

// clientIP is where a request came from, for the audit log. Anybody can write an X-Forwarded-For,
// so it only counts from this computer and from a private network, such as Docker's, where a proxy
// may be, and there only the last address, which the proxy has added. Without a proxy, somebody
// in that network can still write what they like.
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	if near, err := netip.ParseAddr(host); err == nil && (near.IsLoopback() || near.IsPrivate()) {
		forwarded := strings.Join(r.Header.Values("X-Forwarded-For"), ",")
		last := strings.TrimSpace(forwarded[strings.LastIndexByte(forwarded, ',')+1:])
		if visitor, err := netip.ParseAddr(last); err == nil {
			return visitor.Unmap().WithZone("").String()
		}
	}
	return host
}
