package rbac

import (
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/gotailhq/gotail/core/auth"
)

// defaultEnforcer is the enforcer that Perm.Allows consults.
var defaultEnforcer atomic.Pointer[Enforcer]

// SetDefault makes en the enforcer that Perm.Allows consults. The admin server calls it
// when it is built, so with several apps in one process the last one wins.
func SetDefault(en *Enforcer) { defaultEnforcer.Store(en) }

// Default returns the enforcer SetDefault installed, or nil when there is none.
func Default() *Enforcer { return defaultEnforcer.Load() }

// userPrefix marks a subject key as an account rather than a group.
const userPrefix = "user:"

// UserKey is the key that rules use for an account, "user:<id>".
func UserKey(id uint) string { return userPrefix + strconv.FormatUint(uint64(id), 10) }

// IsUserKey reports whether a key names an account rather than a group.
func IsUserKey(key string) bool { return strings.HasPrefix(key, userPrefix) }

// Allows reports whether the account holds this permission. A superuser always does; with
// no enforcer set, nobody else does. It does not check that the account is active or
// signed in.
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
