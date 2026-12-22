package rbac

import (
	"sync/atomic"

	"github.com/gotailhq/gotail/core/auth"
)

// defaultEnforcer is the enforcer that Perm.Allows consults.
var defaultEnforcer atomic.Pointer[Enforcer]

// SetDefault makes en the enforcer that Perm.Allows consults. The admin server calls it
// when it is built, so with several apps in one process the last one wins.
func SetDefault(en *Enforcer) { defaultEnforcer.Store(en) }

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
	en := defaultEnforcer.Load()
	if en == nil {
		return false
	}
	if en.refresh != nil {
		en.refresh()
	}
	return en.HasPerm(u.Role, p)
}
