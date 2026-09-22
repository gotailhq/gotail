package rbac

import (
	"sync"
	"sync/atomic"
)

// permSet is an immutable snapshot of the whole policy set: the permissions
// granted to each role, the roles linked to each user, and the permissions
// granted to a user directly. It is what permission checks read, so a
// permission change never leaves a request looking at a half-updated rule set.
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

// clone copies the snapshot so a write can mutate it without affecting
// requests already in flight.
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

// Enforcer answers permission questions for the admin. Its rules come from the
// database (see Store): Store.Reload replaces them all at once, and the admin
// mirrors each account's stored role in on creation, edit, sign-in and startup.
//
// The rules live in one immutable snapshot that a write swaps atomically, so a
// check either sees the whole old rule set or the whole new one. Callers use
// Perm.Allows or HasPerm; both end up in the map lookups below.
type Enforcer struct {
	set atomic.Pointer[permSet]
	mu  sync.Mutex // serializes policy writes and reloads
}

// NewEnforcer builds an empty enforcer: every permission comes from the stored
// groups, so no rule exists until the policies are loaded (Store.EnsureStorage /
// Store.Reload).
func NewEnforcer() (*Enforcer, error) {
	en := &Enforcer{}
	en.set.Store(newPermSet())
	return en, nil
}

// snapshot returns the current policy set.
func (en *Enforcer) snapshot() *permSet {
	if s := en.set.Load(); s != nil {
		return s
	}
	return newPermSet()
}

// ReloadPolicies replaces every policy with the given role → permissions map.
// The new rule set becomes visible atomically, so no request sees a partially
// applied change.
func (en *Enforcer) ReloadPolicies(policies map[string][]Perm) {
	en.mu.Lock()
	defer en.mu.Unlock()
	en.install(policies)
}

// install swaps in the new rule set. Role links and direct user grants are kept;
// it must be called with en.mu held.
func (en *Enforcer) install(policies map[string][]Perm) {
	next := en.snapshot().clone()
	next.rolePerms = make(map[string]map[string]bool, len(policies))
	for role, perms := range policies {
		cp := make(map[string]bool, len(perms))
		for _, perm := range perms {
			// A key without an action is not a usable permission: the (obj, act)
			// split has nothing to grant.
			if _, act := SplitPerm(perm.Key()); act == "" {
				continue
			}
			cp[perm.Key()] = true
		}
		next.rolePerms[role] = cp
	}
	en.set.Store(next)
}

// AssignRole links a user id to a role. Linking a role the user already holds
// changes nothing.
func (en *Enforcer) AssignRole(userID, role string) error {
	if role == "" {
		return nil
	}
	en.mu.Lock()
	defer en.mu.Unlock()
	next := en.snapshot().clone()
	for _, existing := range next.userRoles[userID] {
		if existing == role {
			return nil
		}
	}
	next.userRoles[userID] = append(next.userRoles[userID], role)
	en.set.Store(next)
	return nil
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

// HasRolePerm reports whether the role itself grants the permission (used by
// the groups API to report what a group may do).
func (en *Enforcer) HasRolePerm(role string, perm Perm) bool {
	return en.snapshot().rolePerms[role][perm.Key()]
}

// RolesOf returns the roles assigned to userID.
func (en *Enforcer) RolesOf(userID string) []string {
	return append([]string(nil), en.snapshot().userRoles[userID]...)
}

// AddPolicy grants a permission to a subject directly — a role name or a user
// id, without a role link.
func (en *Enforcer) AddPolicy(sub, obj, act string) error {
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
	return nil
}

// RemoveRole unlinks a user from a role.
func (en *Enforcer) RemoveRole(userID, role string) error {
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
	return nil
}

// SetRole makes role the user's only role, clearing anything assigned before.
// An empty role revokes every role the user holds.
func (en *Enforcer) SetRole(userID, role string) error {
	for _, existing := range en.RolesOf(userID) {
		if err := en.RemoveRole(userID, existing); err != nil {
			return err
		}
	}
	if role == "" {
		return nil
	}
	return en.AssignRole(userID, role)
}
