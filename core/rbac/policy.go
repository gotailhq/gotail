package rbac

import (
	"sync"
	"sync/atomic"
)

// permSet is an immutable snapshot of all the rules. A write replaces it as a whole.
type permSet struct {
	rolePerms map[string]map[string]bool
	userRoles map[string][]string
	userPerms map[string]map[string]bool
}

func newPermSet() *permSet {
	return &permSet{
		rolePerms: map[string]map[string]bool{},
		userRoles: map[string][]string{},
		userPerms: map[string]map[string]bool{},
	}
}

// clone copies the snapshot, so that a write does not touch the one being read.
func (p *permSet) clone() *permSet {
	out := newPermSet()
	for role, perms := range p.rolePerms {
		cp := make(map[string]bool, len(perms))
		for k := range perms {
			cp[k] = true
		}
		out.rolePerms[role] = cp
	}
	for user, roles := range p.userRoles {
		out.userRoles[user] = append([]string(nil), roles...)
	}
	for user, perms := range p.userPerms {
		cp := make(map[string]bool, len(perms))
		for k := range perms {
			cp[k] = true
		}
		out.userPerms[user] = cp
	}
	return out
}

// Enforcer answers permission questions from memory. Store.Reload loads the groups into
// it, and the admin links each account to its group.
type Enforcer struct {
	set atomic.Pointer[permSet]
	mu  sync.Mutex // serializes policy writes and reloads
}

// NewEnforcer builds an empty enforcer, which grants nothing until a Store loads it.
func NewEnforcer() *Enforcer {
	en := &Enforcer{}
	en.set.Store(newPermSet())
	return en
}

func (en *Enforcer) snapshot() *permSet {
	if s := en.set.Load(); s != nil {
		return s
	}
	return newPermSet()
}

// ReloadPolicies replaces the permissions of every role.
func (en *Enforcer) ReloadPolicies(policies map[string][]Perm) {
	en.mu.Lock()
	defer en.mu.Unlock()
	en.install(policies)
}

// install swaps in the new rule set, keeping role links and direct user grants. The
// caller must hold en.mu.
func (en *Enforcer) install(policies map[string][]Perm) {
	next := en.snapshot().clone()
	next.rolePerms = make(map[string]map[string]bool, len(policies))
	for role, perms := range policies {
		cp := make(map[string]bool, len(perms))
		for _, perm := range perms {
			if _, act := SplitPerm(perm.Key()); act == "" {
				continue
			}
			cp[perm.Key()] = true
		}
		next.rolePerms[role] = cp
	}
	en.set.Store(next)
}

// AssignRole links an account, given as its UserKey, to a role.
func (en *Enforcer) AssignRole(userID, role string) {
	if role == "" {
		return
	}
	en.mu.Lock()
	defer en.mu.Unlock()
	next := en.snapshot().clone()
	for _, existing := range next.userRoles[userID] {
		if existing == role {
			return
		}
	}
	next.userRoles[userID] = append(next.userRoles[userID], role)
	en.set.Store(next)
}

// HasPermission reports whether userID may perform act on obj.
func (en *Enforcer) HasPermission(userID, obj, act string) bool {
	perm := obj + ":" + act
	set := en.snapshot()
	if set.userPerms[userID][perm] {
		return true
	}
	for _, role := range set.userRoles[userID] {
		if set.rolePerms[role][perm] {
			return true
		}
	}
	return false
}

// HasPerm is a convenience taking a permission value like rbac.PermPageCreate.
func (en *Enforcer) HasPerm(userID string, perm Perm) bool {
	obj, act := SplitPerm(perm.Key())
	return en.HasPermission(userID, obj, act)
}

// HasRolePerm reports whether the role itself grants the permission.
func (en *Enforcer) HasRolePerm(role string, perm Perm) bool {
	return en.snapshot().rolePerms[role][perm.Key()]
}

// RolesOf returns the roles assigned to userID.
func (en *Enforcer) RolesOf(userID string) []string {
	return append([]string(nil), en.snapshot().userRoles[userID]...)
}

// AddPolicy grants a permission in memory, to a role name or a UserKey.
func (en *Enforcer) AddPolicy(sub, obj, act string) {
	en.mu.Lock()
	defer en.mu.Unlock()
	next := en.snapshot().clone()
	perm := obj + ":" + act
	if IsUserKey(sub) {
		if next.userPerms[sub] == nil {
			next.userPerms[sub] = map[string]bool{}
		}
		next.userPerms[sub][perm] = true
	} else {
		if next.rolePerms[sub] == nil {
			next.rolePerms[sub] = map[string]bool{}
		}
		next.rolePerms[sub][perm] = true
	}
	en.set.Store(next)
}

// RemoveRole unlinks a user from a role.
func (en *Enforcer) RemoveRole(userID, role string) {
	en.mu.Lock()
	defer en.mu.Unlock()
	next := en.snapshot().clone()
	kept := next.userRoles[userID][:0]
	for _, r := range next.userRoles[userID] {
		if r != role {
			kept = append(kept, r)
		}
	}
	if len(kept) == 0 {
		delete(next.userRoles, userID)
	} else {
		next.userRoles[userID] = kept
	}
	en.set.Store(next)
}

// SetRole makes role the user's only role. An empty role removes them all.
func (en *Enforcer) SetRole(userID, role string) {
	for _, existing := range en.RolesOf(userID) {
		en.RemoveRole(userID, existing)
	}
	if role == "" {
		return
	}
	en.AssignRole(userID, role)
}
