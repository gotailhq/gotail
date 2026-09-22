package rbac

import (
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/gotailhq/gotail/core/auth"
)

// This file is what makes a permission a question a caller can ask directly:
//
//	var u auth.User
//	db.First(&u)
//	if permissions.PermReportView.Allows(&u) { … }
//
// Under the hood it is the enforcer the framework already keeps — the admin
// builds one at startup and reloads it whenever a group is edited, and the
// application hands that same instance to SetDefault. So a check reads the
// in-memory rule set; it never touches the database, takes no lock and
// allocates nothing:
//
//	Perm.Allows            → one atomic pointer load + one or two map lookups
//	the rules themselves   → read from the database once at startup, and again
//	                         only when somebody saves a group in the admin

// defaultEnforcer is the enforcer permission values consult. It is set once by
// the admin server (see admin.NewServer) and read on every check through an
// atomic pointer, so checks run concurrently without contending with each other
// or with a group edit.
var defaultEnforcer atomic.Pointer[Enforcer]

// SetDefault makes en the enforcer that Perm.Allows consults. The framework calls
// it when the admin server is built, so a project normally never needs to: it
// exists for tests, for a process that builds several applications, and for an
// embedding that wires the stores itself.
//
// The last call wins, and a nil enforcer is accepted (checks then fail closed).
func SetDefault(en *Enforcer) { defaultEnforcer.Store(en) }

// Default returns the enforcer SetDefault installed, or nil when there is none.
// Projects with a question the permission values cannot answer — "which groups
// grant this?", "is this account in that group?" — work with this directly.
func Default() *Enforcer { return defaultEnforcer.Load() }

// userPrefix marks a subject key as an account rather than a group.
const userPrefix = "user:"

// UserKey is the subject form of an account, "user:<id>": the key permission
// rules are stored and linked against. It is exported because a project's own
// code may hold an account id where the framework expects a subject.
func UserKey(id uint) string { return userPrefix + strconv.FormatUint(uint64(id), 10) }

// IsUserKey reports whether a subject key names an account, as UserKey builds it,
// rather than a group name.
func IsUserKey(key string) bool { return strings.HasPrefix(key, userPrefix) }

// Allows reports whether the account holds this permission.
//
// A superuser is allowed everything, exactly as the admin's own routes treat
// them (requirePerm is "superuser or holds the permission"), so the flag is
// checked first and the groups are never consulted. Everything else is decided
// by the account's group: the permission has to be granted to it in
// Settings → Groups.
//
// The account is passed in rather than looked up, because callers have their own
// reason to load it — authentication, rendering, auditing — and one query is
// enough. A nil account is allowed nothing. When no enforcer has been installed
// (SetDefault was never called), the answer is no: checks fail closed.
//
// Note what this deliberately does not ask: whether the account is active, or
// whether the caller is signed in at all. Those are authentication questions,
// answered where sessions are issued. This one is only about permissions.
func (p Perm) Allows(u *auth.User) bool {
	if u == nil {
		return false
	}
	if u.IsSuperuser {
		return true
	}
	en := Default()
	if en == nil {
		return false
	}
	return en.HasPerm(UserKey(u.ID), p)
}
