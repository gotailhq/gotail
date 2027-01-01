package rbac

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/schema"

	"gotail.org/core/auth"
	"gotail.org/core/cache"
	"gotail.org/internal/instead"
	"gotail.org/internal/logs"
	"gotail.org/internal/refusal"
	"gotail.org/internal/rowlock"
)

func init() { auth.GroupTable = Role{}.TableName() }

// roleHook does for a group what Path does for a page, see internal/instead.
type roleHook struct{}

func (roleHook) CreateClauses(*schema.Field) []clause.Interface { return groups.Creates() }
func (roleHook) UpdateClauses(*schema.Field) []clause.Interface { return groups.Updates() }
func (roleHook) DeleteClauses(*schema.Field) []clause.Interface { return groups.Deletes() }

var groups = instead.Rows[*Role]{
	In: alone, Add: addRole, Change: changeRole, Remove: removeRole, Besides: takePermissions, Field: "permissions",
}

// alone lets one statement at a time change groups or accounts. Package auth locks the same rows.
func alone(db *gorm.DB, fn func(tx *gorm.DB) error) error {
	all := func(tx *gorm.DB) *gorm.DB { return tx.Model(&Role{}).Where("1 = 1").Order("name") }
	return rowlock.Transaction(db, all, "name", fn)
}

// AfterFind is for GORM: it reads the permissions.
func (r *Role) AfterFind(tx *gorm.DB) error {
	if r.Name == "" { // left out of a Select
		return nil
	}
	var keys []string
	err := tx.Model(&RolePermission{}).Where("role_name = ?", r.Name).Order("permission").Pluck("permission", &keys).Error
	r.Permissions = Perms(keys)
	return err
}

// takePermissions is for Save and Updates.
func takePermissions(dest any, isAll bool, r *Role) (isGiven bool, err error) {
	switch given := dest.(type) {
	case *Role:
		if isGiven = isAll || given.Permissions != nil; isGiven {
			r.Permissions = given.Permissions
		}
	case map[string]any:
		for name, value := range given {
			if !strings.EqualFold(name, "permissions") {
				continue
			}
			perms, ok := value.([]Perm)
			if !ok {
				return false, fmt.Errorf("rbac: the permissions of a group are a []rbac.Perm, and not a %T", value)
			}
			r.Permissions, isGiven = perms, true
		}
	}
	return isGiven, nil
}

// tidy brings a group into the form that is stored, or says what is wrong with it.
func (r *Role) tidy() error {
	r.Name, r.DisplayName, r.Description = NormalizeRoleName(r.Name), strings.TrimSpace(r.DisplayName), strings.TrimSpace(r.Description)
	if problem := ValidateRoleName(r.Name); problem != "" {
		return refusal.On("name", "%s", problem)
	}
	for _, p := range r.Permissions {
		if !IsPermission(p.Key()) {
			return refusal.On("permissions", "There is no permission “%s”.", p)
		}
	}
	r.Permissions = uniquePermissions(r.Permissions)
	return nil
}

func isTaken(tx *gorm.DB, name string) error {
	var n int64
	if err := tx.Model(&Role{}).Where("name = ?", name).Count(&n).Error; err != nil {
		return err
	}
	if n > 0 {
		return ErrRoleExists
	}
	return nil
}

func addRole(tx *gorm.DB, end *instead.End, r *Role) error {
	if err := r.tidy(); err != nil {
		return err
	}
	if err := isTaken(tx, r.Name); err != nil {
		return err
	}
	r.IsBuiltIn = false // also with the name of a default group that was deleted
	if err := errors.Join(tx.Create(r).Error, savePermissions(tx, r.Name, r.Permissions)); err != nil {
		return fmt.Errorf("rbac: creating a group: %w", err)
	}
	policiesAreOld(tx, end)
	return nil
}

func changeRole(tx *gorm.DB, end *instead.End, r, before *Role) error {
	if err := r.tidy(); err != nil {
		return err
	}
	values := map[string]any{"display_name": r.DisplayName, "description": r.Description}
	if r.Name != before.Name {
		if err := isTaken(tx, r.Name); err != nil {
			return err
		}
		values["name"] = r.Name
	}
	err := tx.Model(&Role{}).Where("name = ?", before.Name).Updates(values).Error
	if err == nil && r.Name != before.Name {
		// The accounts know the name. They are locked in the order in which saving one locks them, or the two could wait for each other.
		members := tx.Table(auth.UserTable()).Where("role = ?", before.Name).Session(&gorm.Session{})
		var ids []uint
		err = members.Clauses(clause.Locking{Strength: "NO KEY UPDATE"}).Order("id").Pluck("id", &ids).Error
		if err == nil {
			err = errors.Join(members.Update("role", r.Name).Error, tx.Where("role_name = ?", before.Name).Delete(&RolePermission{}).Error)
		}
	}
	if err == nil {
		err = savePermissions(tx, r.Name, r.Permissions)
	}
	if err != nil {
		return fmt.Errorf("rbac: changing a group: %w", err)
	}
	policiesAreOld(tx, end)
	return nil
}

func removeRole(tx *gorm.DB, end *instead.End, r *Role) error {
	var members int64
	if err := tx.Model(auth.NewUser()).Where("role = ?", r.Name).Count(&members).Error; err != nil {
		return err
	}
	if members > 0 {
		return refusal.New("%d account(s) still use this group. Move them to another group first.", members)
	}
	if err := errors.Join(tx.Delete(r).Error, tx.Where("role_name = ?", r.Name).Delete(&RolePermission{}).Error); err != nil {
		return fmt.Errorf("rbac: deleting a group: %w", err)
	}
	policiesAreOld(tx, end)
	return nil
}

// known tells which store of groups belongs to a handle.
type known struct{ store atomic.Pointer[Store] }

func (*known) Name() string              { return "gotail:groups" }
func (*known) Initialize(*gorm.DB) error { return nil }

func (s *Store) know() {
	k, ok := s.db.Plugins[(*known)(nil).Name()].(*known)
	if !ok {
		k = &known{}
		_ = s.db.Use(k)
	}
	k.store.Store(s)
}

// policiesAreOld lets a changed group count when the statement is over, here and in other programs that share the cache. In a transaction
// of the project nobody else can see it yet, so the next request looks again.
func policiesAreOld(tx *gorm.DB, end *instead.End) {
	k, ok := tx.Plugins[(*known)(nil).Name()].(*known)
	if !ok {
		return // a program without the admin
	}
	s := k.store.Load()
	end.Stored(func() {
		if end.In != nil {
			s.genMu.Lock()
			s.policyRead = time.Time{}
			s.genMu.Unlock()
		} else if err := s.Reload(); err != nil {
			logs.Default().Error("gotail rbac: reloading policies", "error", err)
		}
		if err := s.gens.Bump(context.Background(), cache.ScopePolicy); err != nil {
			logs.Default().Error("gotail rbac: bumping the policy counter", "error", err)
		}
	})
}
