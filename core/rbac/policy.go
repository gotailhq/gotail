package rbac

import (
	"sync/atomic"
)

// Enforcer answers from memory which permissions a group holds. Store.Reload fills it.
type Enforcer struct {
	// roles is replaced as a whole and never changed.
	roles atomic.Pointer[map[string]map[Perm]bool]
	// refresh picks up the changes of other instances. NewStore sets it.
	refresh func()
}

// NewEnforcer builds an empty enforcer, which grants nothing until a Store loads it.
func NewEnforcer() *Enforcer { return &Enforcer{} }

// load replaces the permissions of every group.
func (en *Enforcer) load(policies map[string][]Perm) {
	next := make(map[string]map[Perm]bool, len(policies))
	for role, perms := range policies {
		next[role] = make(map[Perm]bool, len(perms))
		for _, p := range perms {
			next[role][p] = true
		}
	}
	en.roles.Store(&next)
}

// HasPerm reports whether a group holds a permission.
func (en *Enforcer) HasPerm(role string, perm Perm) bool {
	roles := en.roles.Load()
	return roles != nil && (*roles)[role][perm]
}
