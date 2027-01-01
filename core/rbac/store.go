package rbac

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"gotail.org/core/auth"
	"gotail.org/core/cache"
	"gotail.org/internal/instead"
	"gotail.org/internal/logs"
	"gotail.org/internal/lookup"
)

// Store reads the groups for the enforcer and for the admin.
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
		s.know()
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
			if made := instead.Own(tx).Clauses(clause.OnConflict{DoNothing: true}).Create(row); made.Error != nil || made.RowsAffected == 0 {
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
	var perms []RolePermission
	err := errors.Join(
		s.db.Session(&gorm.Session{SkipHooks: true}).Order("name").Find(&roles).Error, // or each would ask for its permissions
		s.db.Order("permission").Find(&perms).Error,
	)
	for i := range roles {
		var keys []string
		for _, p := range perms {
			if p.RoleName == roles[i].Name {
				keys = append(keys, p.Permission)
			}
		}
		roles[i].Permissions = Perms(keys)
	}
	return roles, err
}

// Role returns one group with its permissions, or gorm.ErrRecordNotFound.
func (s *Store) Role(name string) (*Role, error) {
	var role Role
	if err := lookup.First(s.db.Where("name = ?", name), &role); err != nil {
		return nil, err
	}
	return &role, nil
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

// uniquePermissions returns the known permissions that are in perms, each once, in catalog order.
func uniquePermissions(perms []Perm) []Perm {
	return slices.DeleteFunc(AllPermissions(), func(p Perm) bool { return !slices.Contains(perms, p) })
}
