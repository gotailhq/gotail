package rbac

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"gorm.io/gorm"

	"github.com/gotailhq/gotail/core/auth"
	"github.com/gotailhq/gotail/core/cache"
)

// Built-in role names. These are the groups seeded the first time the store is
// opened, with a sensible default matrix for the usual editorial split. From
// then on they are ordinary groups: their permissions can be changed, they can
// be renamed, and a project that does not need one can delete it — the name is
// never required, and deleting a group is permanent (the seeding happens once).
const (
	RoleAdmin     = "admin"
	RoleEditor    = "editor"
	RoleModerator = "moderator"
	RoleViewer    = "viewer"
)

// ErrRoleExists is returned when a group name is already taken.
var ErrRoleExists = errors.New("rbac: role already exists")

// Role is a group: a named set of permissions that accounts can be assigned
// to. It is stored in the `roles` table and edited in the admin under
// Settings → Groups, so a project can shape its own set of groups instead of
// choosing from a fixed list.
//
// The name is also the subject the enforcer links accounts to, which is why it
// is the primary key.
type Role struct {
	Name string `gorm:"primarykey;size:50" json:"name"`
	// DisplayName is the group's label in the admin; it falls back to Name.
	DisplayName string `gorm:"size:100" json:"display_name"`
	// Description is the one-line explanation shown in the groups list and next
	// to the group in every account's role picker.
	Description string `gorm:"size:255" json:"description"`
	// IsBuiltIn marks the groups that shipped as goTail's defaults. It is
	// informational — the admin labels them so an editor can tell the standard
	// groups from the project's own — and it does not restrict editing,
	// renaming or deleting them.
	IsBuiltIn   bool      `gorm:"not null;default:false" json:"is_built_in"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
	Permissions []Perm    `gorm:"-" json:"permissions"` // from role_permissions; never a column
}

// TableName pins the table name.
func (Role) TableName() string { return "roles" }

// Label is the group's display label, falling back to its name.
func (r Role) Label() string {
	if strings.TrimSpace(r.DisplayName) != "" {
		return r.DisplayName
	}
	return r.Name
}

// RolePermission grants one permission to one group. One row per (group,
// permission) pair, so the matrix the admin edits is exactly what the enforcer
// loads.
type RolePermission struct {
	RoleName   string    `gorm:"primaryKey;size:50" json:"role_name"`
	Permission string    `gorm:"primaryKey;size:100" json:"permission"`
	CreatedAt  time.Time `json:"created_at"`
}

// TableName pins the table name.
func (RolePermission) TableName() string { return "role_permissions" }

// roleSeed records that goTail has already seeded its default groups. It exists
// for one reason: seeding must happen exactly once. Without it, a project that
// deleted a default group it did not need would find it back after the next
// restart, because "insert the groups that are missing" cannot tell a first run
// from a deleted group.
//
// The table starts empty; the first EnsureStorage inserts a row per default
// group it creates and then clears them all, so a non-empty table means
// "seeding is done". A future version that adds another default group can
// insert its own marker, which is why the name is the key rather than a single
// boolean row.
type roleSeed struct {
	Name      string    `gorm:"primarykey;size:50"`
	CreatedAt time.Time `json:"created_at"`
}

// TableName pins the table name.
func (roleSeed) TableName() string { return "role_seed_state" }

// adminAccessSeed marks the one-time backfill of admin:access. Before that
// permission existed, any active account could use the admin, so the groups a
// project already had must keep working after the upgrade; the marker makes the
// grant happen once, so a group an editor later turns it off for stays off.
const adminAccessSeed = "admin-access"

// seeded reports whether goTail has already seeded its default groups.
func (s *Store) seeded() (bool, error) {
	var n int64
	if err := s.db.Model(&roleSeed{}).Count(&n).Error; err != nil {
		return false, err
	}
	return n > 0, nil
}

// markSeeded records that seeding is done, permanently.
func (s *Store) markSeeded() error {
	return s.db.Create(&roleSeed{Name: "built-in", CreatedAt: time.Now().UTC()}).Error
}

// roleNamePattern is what a group name may contain. The name is stored on every
// user row and used as a permission subject.
var roleNamePattern = regexp.MustCompile(`^[a-z][a-z0-9_-]*$`)

// MaxRoleNameLength matches the size of the roles.name column.
const MaxRoleNameLength = 50

// NormalizeRoleName lowercases and trims a group name, so "Content Editor"
// style input fails validation instead of silently becoming a second group.
func NormalizeRoleName(name string) string { return strings.ToLower(strings.TrimSpace(name)) }

// ValidateRoleName checks a normalized group name and returns a message meant
// for the admin UI (empty when the name is usable).
func ValidateRoleName(name string) string {
	switch {
	case name == "":
		return "Name is required."
	case len(name) > MaxRoleNameLength:
		return fmt.Sprintf("Name must be at most %d characters.", MaxRoleNameLength)
	case !roleNamePattern.MatchString(name):
		return "Name must start with a letter and may contain lowercase letters, digits, dashes and underscores."
	}
	return ""
}

// RoleNames returns the names of the groups goTail seeds on a fresh database,
// from least to most privileged. It describes the defaults, not a fixed set:
// each of these can be renamed, re-permissioned or deleted afterwards.
func RoleNames() []string {
	return []string{RoleViewer, RoleEditor, RoleModerator, RoleAdmin}
}

// builtInRoles describes the groups seeded into a fresh store. Every entry
// grants exactly the permissions of its corresponding default group.
func builtInRoles() []Role {
	return []Role{
		{
			Name:        RoleAdmin,
			DisplayName: "Admin",
			Description: "Full access through permissions, including users and settings.",
			IsBuiltIn:   true,
			Permissions: AllPermissions(),
		},
		{
			Name:        RoleEditor,
			DisplayName: "Editor",
			Description: "Create, edit, publish and delete content; no user or site settings.",
			IsBuiltIn:   true,
			Permissions: []Perm{
				PermAdminAccess,
				PermPageView, PermPageCreate, PermPageEdit, PermPagePublish,
				PermPageUnpublish, PermPageDelete, PermPageMove,
				PermSnippetView, PermSnippetCreate, PermSnippetEdit, PermSnippetDelete,
				PermMediaView, PermMediaUpload, PermMediaEdit, PermMediaDelete,
			},
		},
		{
			Name:        RoleModerator,
			DisplayName: "Moderator",
			Description: "Everything an editor can do, plus approving or rejecting submitted content.",
			IsBuiltIn:   true,
			Permissions: []Perm{
				PermAdminAccess,
				PermPageView, PermPageCreate, PermPageEdit, PermPagePublish,
				PermPageUnpublish, PermPageDelete, PermPageMove, PermPageApprove, PermPageReject,
				PermSnippetView, PermSnippetCreate, PermSnippetEdit, PermSnippetDelete,
				PermMediaView, PermMediaUpload, PermMediaEdit, PermMediaDelete,
			},
		},
		{
			Name:        RoleViewer,
			DisplayName: "Viewer",
			Description: "Read-only access to pages, snippets, media and settings.",
			IsBuiltIn:   true,
			Permissions: []Perm{
				PermAdminAccess,
				PermPageView, PermSnippetView, PermMediaView,
				PermUserView, PermSettingsView, PermAuditView,
			},
		},
	}
}

// Store reads and writes groups in the database. Write methods rebuild the
// enforcer's policies, so a permission change takes effect on the next
// request.
type Store struct {
	db *gorm.DB
	en *Enforcer
	// gens carries the counters of a shared cache, when the project set one.
	gens *cache.Generations
	// genMu guards policyGen, the counter stamp the installed policies were
	// read at.
	genMu     sync.Mutex
	policyGen string
}

// defaultGens carries the counters of the app cache, when one was installed.
var defaultGens atomic.Pointer[cache.Generations]

// UseDefaultCache tells the package where the counters of the app cache live.
// gotail.New calls it.
func UseDefaultCache(c cache.Cache) { defaultGens.Store(cache.NewGenerations(c)) }

// NewStore returns a group store backed by db. When en is non-nil, every write
// reloads its policies.
func NewStore(db *gorm.DB, en *Enforcer) *Store {
	s := &Store{db: db, en: en}
	if g := defaultGens.Load(); g != nil {
		s.gens = g
	}
	return s
}

// UseCache gives the store the counters of the app cache, so a policy written
// by another instance is noticed here (see WatchPolicies).
func (s *Store) UseCache(c cache.Cache) *Store {
	s.gens = cache.NewGenerations(c)
	return s
}

// WatchPolicies reloads the policies when the shared policy counter has moved
// since they were installed, so a change made by another instance reaches this
// one. One counter read, and a reload only when it moved.
func (s *Store) WatchPolicies(ctx context.Context) bool {
	stamp := s.gens.Stamp(ctx, cache.ScopePolicy)
	s.genMu.Lock()
	seen := s.policyGen
	s.genMu.Unlock()
	if stamp == seen {
		return false
	}
	if err := s.Reload(); err != nil {
		slog.Error("gotail rbac: reloading policies", "error", err)
		return false
	}
	s.markPolicyGen(ctx)
	return true
}

// BumpPolicies moves the shared policy counter on for a change the store did not
// make itself, such as an account moving to another group. Other instances
// reload when they see it (WatchPolicies).
func (s *Store) BumpPolicies(ctx context.Context) {
	if err := s.gens.Bump(ctx, cache.ScopePolicy); err != nil {
		slog.Error("gotail rbac: bumping the policy counter", "error", err)
	}
	s.markPolicyGen(ctx)
}

// policiesChanged reloads the policies after a write, bumps the shared counter
// and records the counter they were read at.
func (s *Store) policiesChanged() error {
	if err := s.Reload(); err != nil {
		return err
	}
	ctx := context.Background()
	if err := s.gens.Bump(ctx, cache.ScopePolicy); err != nil {
		slog.Error("gotail rbac: bumping the policy counter", "error", err)
	}
	s.markPolicyGen(ctx)
	return nil
}

// markPolicyGen records the counter the installed policies were read at.
func (s *Store) markPolicyGen(ctx context.Context) {
	stamp := s.gens.Stamp(ctx, cache.ScopePolicy)
	s.genMu.Lock()
	s.policyGen = stamp
	s.genMu.Unlock()
}

// DB exposes the underlying database (used by the admin for user counts).
func (s *Store) DB() *gorm.DB { return s.db }

// EnsureStorage migrates the group tables, seeds goTail's default groups the
// first time it runs, grants the permissions a later build added to the groups
// that predate them, and loads enforcer policies from the database. Seeding
// happens once per project: a default group the project deleted stays deleted.
func (s *Store) EnsureStorage() error {
	if s.db == nil {
		return errors.New("rbac: no database")
	}
	if err := s.db.AutoMigrate(&Role{}, &RolePermission{}, &roleSeed{}); err != nil {
		return fmt.Errorf("rbac: migrating roles: %w", err)
	}
	already, err := s.seeded()
	if err != nil {
		return fmt.Errorf("rbac: reading seed state: %w", err)
	}
	if !already {
		// A project that predates the seed marker already has its groups: those
		// rows are the project's own (they may even be edited copies of the
		// defaults), so nothing is inserted for it.
		adopted, err := s.adoptSeeded()
		if err != nil {
			return err
		}
		if !adopted {
			if err := s.seedBuiltIns(); err != nil {
				return err
			}
		}
		// Seeding is done for good: from here on the stored groups are the
		// project's.
		if err := s.markSeeded(); err != nil {
			return fmt.Errorf("rbac: recording seed state: %w", err)
		}
	}
	if err := s.seedAdminAccess(); err != nil {
		return err
	}
	if err := s.Reload(); err != nil {
		return err
	}
	s.markPolicyGen(context.Background())
	return nil
}

// seedAdminAccess grants admin:access to every group once, the first time a
// build that knows the permission opens the store. Before it existed the admin
// was reachable by any active account, so an upgrade must not lock a project's
// groups out of it; from then on it is an ordinary checkbox, and a group that
// had it turned off stays off (see adminAccessSeed).
func (s *Store) seedAdminAccess() error {
	var n int64
	if err := s.db.Model(&roleSeed{}).Where("name = ?", adminAccessSeed).Count(&n).Error; err != nil {
		return fmt.Errorf("rbac: reading the admin-access seed state: %w", err)
	}
	if n > 0 {
		return nil
	}
	var roles []Role
	if err := s.db.Select("name").Find(&roles).Error; err != nil {
		return fmt.Errorf("rbac: listing groups for the admin-access backfill: %w", err)
	}
	for _, role := range roles {
		var granted int64
		if err := s.db.Model(&RolePermission{}).
			Where("role_name = ? AND permission = ?", role.Name, PermAdminAccess.Key()).
			Count(&granted).Error; err != nil {
			return fmt.Errorf("rbac: reading the permissions of %q: %w", role.Name, err)
		}
		if granted > 0 {
			continue
		}
		row := RolePermission{RoleName: role.Name, Permission: PermAdminAccess.Key(), CreatedAt: time.Now().UTC()}
		if err := s.db.Create(&row).Error; err != nil {
			return fmt.Errorf("rbac: granting admin access to %q: %w", role.Name, err)
		}
	}
	return s.db.Create(&roleSeed{Name: adminAccessSeed, CreatedAt: time.Now().UTC()}).Error
}

// adoptSeeded handles the upgrade from a project whose groups table predates
// the built-in flag. A table that already holds rows has been seeded, so it
// must not be seeded again: re-inserting would fail on the primary key at best,
// and at worst resurrect a group the project deleted. It also decides the
// upgrade's risk: only the groups that still carry goTail's default matrix are
// labelled as defaults, so a renamed or re-permissioned copy is left as the
// project's own group.
func (s *Store) adoptSeeded() (bool, error) {
	var total int64
	if err := s.db.Model(&Role{}).Count(&total).Error; err != nil {
		return false, fmt.Errorf("rbac: counting roles: %w", err)
	}
	if total == 0 {
		return false, nil // a fresh database: seedBuiltIns does the work
	}
	rows, err := s.permissionsByRole()
	if err != nil {
		return false, err
	}
	for _, seed := range builtInRoles() {
		stored, ok := rows[seed.Name]
		if !ok {
			continue
		}
		// A project upgrading from a build without admin:access still carries
		// the default matrix of that build, which is the current one minus the
		// permission: it is an untouched default too, and seedAdminAccess grants
		// it the missing permission moments later.
		if !sameSet(stored, seed.Permissions) && !sameSet(stored, withoutAdminAccess(seed.Permissions)) {
			continue
		}
		if err := s.db.Model(&Role{}).Where("name = ?", seed.Name).Update("is_built_in", true).Error; err != nil {
			return false, fmt.Errorf("rbac: labelling role %q: %w", seed.Name, err)
		}
	}
	return true, nil
}

// withoutAdminAccess returns perms without the admin-access permission, which is
// the matrix a build that predates that permission seeded.
func withoutAdminAccess(perms []Perm) []Perm {
	out := make([]Perm, 0, len(perms))
	for _, p := range perms {
		if p != PermAdminAccess {
			out = append(out, p)
		}
	}
	return out
}

// sameSet reports whether two permission lists hold the same permissions.
func sameSet(a, b []Perm) bool {
	if len(a) != len(b) {
		return false
	}
	have := make(map[Perm]bool, len(a))
	for _, k := range a {
		have[k] = true
	}
	for _, k := range b {
		if !have[k] {
			return false
		}
	}
	return true
}

// seedBuiltIns inserts goTail's default groups with their default matrices.
func (s *Store) seedBuiltIns() error {
	for _, want := range builtInRoles() {
		role := want
		if err := s.db.Create(&role).Error; err != nil {
			return fmt.Errorf("rbac: seeding role %q: %w", want.Name, err)
		}
		rows := make([]RolePermission, 0, len(want.Permissions))
		for _, p := range want.Permissions {
			rows = append(rows, RolePermission{RoleName: want.Name, Permission: p.Key()})
		}
		if len(rows) > 0 {
			if err := s.db.Create(&rows).Error; err != nil {
				return fmt.Errorf("rbac: seeding permissions of %q: %w", want.Name, err)
			}
		}
	}
	return nil
}

// Reload rebuilds the enforcer's policies from the stored groups, so the
// database is the single source of truth for what a group may do.
func (s *Store) Reload() error {
	if s.en == nil {
		return nil
	}
	var rows []RolePermission
	if err := s.db.Find(&rows).Error; err != nil {
		return fmt.Errorf("rbac: loading policies: %w", err)
	}
	policies := make(map[string][]Perm)
	for _, row := range rows {
		if !IsPermission(row.Permission) {
			continue // a retired or hand-edited key grants nothing
		}
		policies[row.RoleName] = append(policies[row.RoleName], Perm(row.Permission))
	}
	s.en.ReloadPolicies(policies)
	return nil
}

// Roles returns every group, ordered by name, with its permissions attached.
func (s *Store) Roles() ([]Role, error) {
	var roles []Role
	if err := s.db.Order("name ASC").Find(&roles).Error; err != nil {
		return nil, err
	}
	perms, err := s.permissionsByRole()
	if err != nil {
		return nil, err
	}
	for i := range roles {
		roles[i].Permissions = perms[roles[i].Name]
	}
	return roles, nil
}

// Role returns one group with its permissions, or gorm.ErrRecordNotFound.
func (s *Store) Role(name string) (*Role, error) {
	var role Role
	if err := s.db.Where("name = ?", name).First(&role).Error; err != nil {
		return nil, err
	}
	perms, err := s.permissionsByRole()
	if err != nil {
		return nil, err
	}
	role.Permissions = perms[role.Name]
	return &role, nil
}

// RoleExists reports whether a group with that name exists.
func (s *Store) RoleExists(name string) (bool, error) {
	var n int64
	if err := s.db.Model(&Role{}).Where("name = ?", name).Count(&n).Error; err != nil {
		return false, err
	}
	return n > 0, nil
}

// Assignments returns the stored role of every account that has one, keyed by
// user id, so the caller can mirror them into the enforcer at startup.
func (s *Store) Assignments() (map[uint]string, error) {
	type row struct {
		ID   uint
		Role string
	}
	var rows []row
	if err := s.db.Table(auth.UserTable()).Select("id, role").Where("role IS NOT NULL AND role <> ''").Scan(&rows).Error; err != nil {
		return nil, err
	}
	out := make(map[uint]string, len(rows))
	for _, r := range rows {
		out[r.ID] = r.Role
	}
	return out, nil
}

// UserCounts returns how many accounts hold each group, keyed by group name.
func (s *Store) UserCounts() (map[string]int64, error) {
	type row struct {
		Role  string
		Total int64
	}
	var rows []row
	if err := s.db.Table(auth.UserTable()).Select("role, COUNT(*) AS total").Group("role").Scan(&rows).Error; err != nil {
		return nil, err
	}
	out := make(map[string]int64, len(rows))
	for _, r := range rows {
		if r.Role != "" {
			out[r.Role] = r.Total
		}
	}
	return out, nil
}

// CountUsers returns how many accounts hold the group.
func (s *Store) CountUsers(name string) (int64, error) {
	var n int64
	if err := s.db.Table(auth.UserTable()).Where("role = ?", name).Count(&n).Error; err != nil {
		return 0, err
	}
	return n, nil
}

// CreateRole adds a group with the given permissions.
func (s *Store) CreateRole(role Role, perms []Perm) error {
	role.Name = NormalizeRoleName(role.Name)
	if msg := ValidateRoleName(role.Name); msg != "" {
		return errors.New(msg)
	}
	exists, err := s.RoleExists(role.Name)
	if err != nil {
		return err
	}
	if exists {
		return ErrRoleExists
	}
	role.DisplayName = strings.TrimSpace(role.DisplayName)
	role.Description = strings.TrimSpace(role.Description)
	// Re-creating a name goTail seeded is the project's own group: it does not
	// inherit the default matrix and is not labelled as a default.
	role.IsBuiltIn = false
	rp := uniquePermissions(perms)
	if err := s.db.Create(&role).Error; err != nil {
		return fmt.Errorf("rbac: creating role: %w", err)
	}
	if err := s.savePermissions(s.db, role.Name, rp); err != nil {
		return err
	}
	return s.policiesChanged()
}

// UpdateRole saves a group's label, description and permissions. Within the
// same transaction it renames the group when newName differs, carrying the
// accounts that hold it over to the new name. A group goTail seeded is an
// ordinary group here: renaming it is allowed like any other.
func (s *Store) UpdateRole(name string, role Role, perms []Perm) error {
	existing, err := s.Role(name)
	if err != nil {
		return err
	}
	newName := NormalizeRoleName(role.Name)
	if msg := ValidateRoleName(newName); msg != "" {
		return errors.New(msg)
	}
	if newName != existing.Name {
		exists, err := s.RoleExists(newName)
		if err != nil {
			return err
		}
		if exists {
			return ErrRoleExists
		}
	}
	rp := uniquePermissions(perms)
	if err := s.db.Transaction(func(tx *gorm.DB) error {
		updates := map[string]any{
			"display_name": strings.TrimSpace(role.DisplayName),
			"description":  strings.TrimSpace(role.Description),
		}
		if newName != existing.Name {
			updates["name"] = newName
			if err := tx.Model(&RolePermission{}).Where("role_name = ?", existing.Name).
				Update("role_name", newName).Error; err != nil {
				return fmt.Errorf("rbac: renaming role permissions: %w", err)
			}
			// Accounts follow the rename: the role column stores the name.
			if err := tx.Table(auth.UserTable()).Where("role = ?", existing.Name).
				Update("role", newName).Error; err != nil {
				return fmt.Errorf("rbac: moving users to role %q: %w", newName, err)
			}
		}
		if err := tx.Model(&Role{}).Where("name = ?", existing.Name).Updates(updates).Error; err != nil {
			return fmt.Errorf("rbac: updating role: %w", err)
		}
		return s.savePermissions(tx, newName, rp)
	}); err != nil {
		return err
	}
	if err := s.policiesChanged(); err != nil {
		return err
	}
	if newName != existing.Name {
		// The enforcer links accounts to the old name, so a rename must re-link
		// them by hand: otherwise the group's members lose access until they sign
		// in again.
		if err := s.moveAccounts(existing.Name, newName); err != nil {
			return err
		}
	}
	return nil
}

// moveAccounts re-points the enforcer's links from the old role name to the new
// one, so a rename takes effect without another sign-in.
func (s *Store) moveAccounts(from, to string) error {
	if s.en == nil || from == to {
		return nil
	}
	type row struct {
		ID uint
	}
	var users []row
	if err := s.db.Table(auth.UserTable()).Select("id").Where("role = ?", to).Scan(&users).Error; err != nil {
		return fmt.Errorf("rbac: loading accounts of role %q: %w", to, err)
	}
	for _, u := range users {
		s.en.SetRole(UserKey(u.ID), to)
	}
	return nil
}

// DeleteRole removes a group, including one goTail seeded: a project that has no
// use for the default groups can delete them, and they do not come back (the
// seeding runs once). A group that accounts still hold cannot be deleted, so
// nobody silently loses access; the caller moves those accounts first.
func (s *Store) DeleteRole(name string) error {
	role, err := s.Role(name)
	if err != nil {
		return err
	}
	n, err := s.CountUsers(role.Name)
	if err != nil {
		return err
	}
	if n > 0 {
		return fmt.Errorf("%d account(s) still use this group. Move them to another group first.", n)
	}
	if err := s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("role_name = ?", role.Name).Delete(&RolePermission{}).Error; err != nil {
			return err
		}
		return tx.Where("name = ?", role.Name).Delete(&Role{}).Error
	}); err != nil {
		return err
	}
	return s.policiesChanged()
}

// savePermissions makes the stored permissions of a group exactly perms: rows
// no longer wanted are removed, new ones inserted. It runs inside the caller's
// transaction, so a failure leaves the group as it was.
func (s *Store) savePermissions(tx *gorm.DB, roleName string, perms []Perm) error {
	keep := map[string]bool{}
	for _, p := range perms {
		keep[p.Key()] = true
	}
	var current []RolePermission
	if err := tx.Where("role_name = ?", roleName).Find(&current).Error; err != nil {
		return err
	}
	for _, row := range current {
		if !keep[row.Permission] {
			if err := tx.Where("role_name = ? AND permission = ?", roleName, row.Permission).
				Delete(&RolePermission{}).Error; err != nil {
				return err
			}
		}
		delete(keep, row.Permission)
	}
	for _, p := range perms {
		if !keep[p.Key()] {
			continue
		}
		if err := tx.Create(&RolePermission{RoleName: roleName, Permission: p.Key()}).Error; err != nil {
			return err
		}
	}
	return nil
}

// permissionsByRole loads every granted permission grouped by group name.
func (s *Store) permissionsByRole() (map[string][]Perm, error) {
	var rows []RolePermission
	if err := s.db.Order("role_name ASC, permission ASC").Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make(map[string][]Perm)
	for _, row := range rows {
		out[row.RoleName] = append(out[row.RoleName], Perm(row.Permission))
	}
	return out, nil
}

// uniquePermissions drops duplicates and unknown keys, keeping catalog order,
// so what the admin submits is always a subset of the permission catalog.
func uniquePermissions(perms []Perm) []Perm {
	want := map[Perm]bool{}
	for _, p := range perms {
		if IsPermission(p.Key()) {
			want[p] = true
		}
	}
	out := make([]Perm, 0, len(want))
	for _, p := range AllPermissions() {
		if want[p] {
			out = append(out, p)
		}
	}
	return out
}
