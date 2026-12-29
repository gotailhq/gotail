package rbac

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"gotail.org/core/auth"
	"gotail.org/core/cache"
	"gotail.org/internal/logs"
	"gotail.org/internal/lookup"
	"gotail.org/internal/refusal"
	"gotail.org/internal/rowlock"
)

// Store reads and writes groups. A write also updates the enforcer, so that it takes
// effect on the next request.
type Store struct {
	db *gorm.DB
	en *Enforcer
	// gens carries the counters of a shared cache, when one is set.
	gens *cache.Generations
	// genMu guards policyGen, the counter the installed policies were read at, and when.
	genMu      sync.Mutex
	policyGen  string
	policyRead time.Time
}

// defaultGens carries the counters of the app cache, when one was installed.
var defaultGens atomic.Pointer[cache.Generations]

// UseDefaultCache sets the cache that tells new Stores about policy changes.
func UseDefaultCache(c cache.Cache) { defaultGens.Store(cache.NewGenerations(c)) }

// NewStore returns a group store on db. en may be nil.
func NewStore(db *gorm.DB, en *Enforcer) *Store {
	s := &Store{db: db, en: en, gens: defaultGens.Load()}
	if en != nil {
		en.refresh = func() { s.WatchPolicies(context.Background()) }
	}
	return s
}

// UseCache shares policy changes with other instances through c.
func (s *Store) UseCache(c cache.Cache) *Store {
	s.gens = cache.NewGenerations(c)
	return s
}

var maxPolicyAge = 5 * time.Second

// WatchPolicies reloads the policies when another instance may have changed them.
func (s *Store) WatchPolicies(ctx context.Context) {
	// Read before the reload, so that a change made during it is seen the next time.
	stamp := s.gens.Stamp(ctx, cache.ScopePolicy)
	s.genMu.Lock()
	defer s.genMu.Unlock()
	if stamp == s.policyGen && time.Since(s.policyRead) < maxPolicyAge {
		return
	}
	if err := s.Reload(); err != nil {
		logs.Default().Error("gotail rbac: reloading policies", "error", err)
		return
	}
	s.policyGen, s.policyRead = stamp, time.Now()
}

// policiesChanged reloads the policies after a write and tells other instances.
func (s *Store) policiesChanged() error {
	if err := s.Reload(); err != nil {
		return err
	}
	if err := s.gens.Bump(context.Background(), cache.ScopePolicy); err != nil {
		logs.Default().Error("gotail rbac: bumping the policy counter", "error", err)
	}
	return nil
}

// EnsureStorage migrates the group tables, seeds the default groups on the first run and
// loads the policies. Moderators are for a project with pages.
func (s *Store) EnsureStorage(pages bool) error {
	if s.db == nil {
		return errors.New("rbac: no database")
	}
	if err := s.db.AutoMigrate(&Role{}, &RolePermission{}, &roleSeed{}); err != nil {
		return fmt.Errorf("rbac: migrating roles: %w", err)
	}
	for _, role := range builtInRoles(pages) {
		if err := s.seed(role); err != nil {
			return fmt.Errorf("rbac: seeding role %q: %w", role.Name, err)
		}
	}
	return s.Reload()
}

// roleSeed marks a one-time step as done, so that a restart does not undo what a project
// has changed since.
type roleSeed struct {
	Name      string    `gorm:"primarykey"`
	CreatedAt time.Time `json:"created_at"`
}

func (roleSeed) TableName() string { return "gotail_role_seed_state" }

func (s *Store) seed(role Role) error {
	return s.db.Transaction(func(tx *gorm.DB) error {
		for _, row := range []any{&roleSeed{Name: role.Name}, &role} {
			if made := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(row); made.Error != nil || made.RowsAffected == 0 {
				return made.Error
			}
		}
		return savePermissions(tx, role.Name, role.Permissions)
	})
}

// Reload rebuilds the enforcer's policies from the stored groups.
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
	s.en.load(policies)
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
	if err := lookup.First(s.db.Where("name = ?", name), &role); err != nil {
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

// UserCounts returns how many accounts hold each group, keyed by group name.
func (s *Store) UserCounts() (map[string]int64, error) {
	type row struct {
		Role  string
		Total int64
	}
	var rows []row
	if err := s.db.Model(auth.NewUser()).Select("role, COUNT(*) AS total").Group("role").Scan(&rows).Error; err != nil {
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
	if err := s.db.Model(auth.NewUser()).Where("role = ?", name).Count(&n).Error; err != nil {
		return 0, err
	}
	return n, nil
}

// CreateRole adds a group with the given permissions.
func (s *Store) CreateRole(role Role, perms []Perm) error {
	role.Name = NormalizeRoleName(role.Name)
	if msg := ValidateRoleName(role.Name); msg != "" {
		return refusal.On("name", "%s", msg)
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
	// Reusing the name of a deleted default group does not make this one a default.
	role.IsBuiltIn = false
	rp := uniquePermissions(perms)
	if err := s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&role).Error; err != nil {
			return fmt.Errorf("rbac: creating role: %w", err)
		}
		return savePermissions(tx, role.Name, rp)
	}); err != nil {
		return err
	}
	return s.policiesChanged()
}

// UpdateRole saves a group's label, description and permissions. A different role.Name
// renames the group, and its accounts move along.
func (s *Store) UpdateRole(name string, role Role, perms []Perm) error {
	existing, err := s.Role(name)
	if err != nil {
		return err
	}
	newName := NormalizeRoleName(role.Name)
	if msg := ValidateRoleName(newName); msg != "" {
		return refusal.On("name", "%s", msg)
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
		}
		// The group comes first: whoever saves it at the same moment waits here.
		saved := tx.Model(&Role{}).Where("name = ?", existing.Name).Updates(updates)
		if saved.Error == nil && saved.RowsAffected == 0 {
			saved.Error = gorm.ErrRecordNotFound // it was renamed or deleted in the meantime
		}
		if saved.Error != nil {
			return fmt.Errorf("rbac: updating role: %w", saved.Error)
		}
		if newName != existing.Name {
			if err := tx.Model(&RolePermission{}).Where("role_name = ?", existing.Name).
				Update("role_name", newName).Error; err != nil {
				return fmt.Errorf("rbac: renaming role permissions: %w", err)
			}
			// Accounts follow the rename: the role column stores the name. They are locked in the
			// order in which saving one locks them, or the two could wait for each other.
			members := tx.Table(auth.UserTable()).Where("role = ?", existing.Name).Session(&gorm.Session{})
			var ids []uint
			err := members.Clauses(clause.Locking{Strength: "NO KEY UPDATE"}).Order("id").Pluck("id", &ids).Error
			if err == nil {
				err = members.Update("role", newName).Error
			}
			if err != nil {
				return fmt.Errorf("rbac: moving users to role %q: %w", newName, err)
			}
		}
		return savePermissions(tx, newName, rp)
	}); err != nil {
		return err
	}
	return s.policiesChanged()
}

// DeleteRole removes a group. A group that accounts still hold cannot be deleted.
func (s *Store) DeleteRole(name string) error {
	// The group comes first, as in UpdateRole. An account that gets it at the same moment locks it as well.
	group := func(tx *gorm.DB) *gorm.DB { return tx.Model(&Role{}).Where("name = ?", name) }
	if err := rowlock.Transaction(s.db, group, "name", func(tx *gorm.DB) error {
		n, err := (&Store{db: tx}).CountUsers(name)
		if err != nil {
			return err
		}
		if n > 0 {
			return refusal.New("%d account(s) still use this group. Move them to another group first.", n)
		}
		gone := tx.Where("name = ?", name).Delete(&Role{})
		if gone.Error == nil && gone.RowsAffected == 0 {
			return gorm.ErrRecordNotFound
		}
		return errors.Join(gone.Error, tx.Where("role_name = ?", name).Delete(&RolePermission{}).Error)
	}); err != nil {
		return err
	}
	return s.policiesChanged()
}

// savePermissions makes the stored permissions of a group exactly perms.
func savePermissions(tx *gorm.DB, roleName string, perms []Perm) error {
	if err := tx.Where("role_name = ?", roleName).Delete(&RolePermission{}).Error; err != nil || len(perms) == 0 {
		return err
	}
	rows := make([]RolePermission, len(perms))
	for i, p := range perms {
		rows[i] = RolePermission{RoleName: roleName, Permission: p.Key()}
	}
	return tx.Create(&rows).Error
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

// uniquePermissions returns the known permissions that are in perms, each once, in catalog order.
func uniquePermissions(perms []Perm) []Perm {
	return slices.DeleteFunc(AllPermissions(), func(p Perm) bool { return !slices.Contains(perms, p) })
}
