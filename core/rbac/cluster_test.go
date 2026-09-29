package rbac

import (
	"context"
	"testing"

	"github.com/gotailhq/gotail/core/auth"
	"github.com/gotailhq/gotail/core/cache"
	"github.com/gotailhq/gotail/internal/testutil"
)

// TestPermissionChangeReachesAnotherInstance: two enforcers on one database with
// one shared cache. A permission written through one is enforced by the other
// after WatchPolicies, and so is its removal.
func TestPermissionChangeReachesAnotherInstance(t *testing.T) {
	db := testutil.NewTestDB(t, &auth.User{})
	shared := cache.NewMemory()
	ctx := context.Background()
	user := UserKey(1)

	enA, enB := NewEnforcer(), NewEnforcer()
	a := NewStore(db, enA).UseCache(shared)
	b := NewStore(db, enB).UseCache(shared)
	for _, s := range []*Store{a, b} {
		if err := s.EnsureStorage(); err != nil {
			t.Fatal(err)
		}
	}
	enA.AssignRole(user, "instance")
	enB.AssignRole(user, "instance")

	if err := a.CreateRole(Role{Name: "instance", DisplayName: "Instance"}, []Perm{PermPageCreate}); err != nil {
		t.Fatal(err)
	}
	if !enA.HasPerm(user, PermPageCreate) {
		t.Fatal("the writing instance does not apply its own permission")
	}
	b.WatchPolicies(ctx)
	if !enB.HasPerm(user, PermPageCreate) {
		t.Error("the other instance did not pick the permission up")
	}

	if err := a.UpdateRole("instance", Role{Name: "instance", DisplayName: "Instance"}, nil); err != nil {
		t.Fatal(err)
	}
	b.WatchPolicies(ctx)
	if enB.HasPerm(user, PermPageCreate) {
		t.Error("the other instance kept a permission that was removed")
	}
}
