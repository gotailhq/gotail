package rbac

import (
	"context"
	"testing"

	"github.com/gotailhq/gotail/core/auth"
	"github.com/gotailhq/gotail/core/cache"
	"github.com/gotailhq/gotail/internal/testutil"
)

func TestPermissionChangeReachesAnotherInstance(t *testing.T) {
	db := testutil.NewTestDB(t, &auth.User{})
	shared := cache.NewMemory()
	ctx := context.Background()

	enA, enB := NewEnforcer(), NewEnforcer()
	a := NewStore(db, enA).UseCache(shared)
	b := NewStore(db, enB).UseCache(shared)
	for _, s := range []*Store{a, b} {
		if err := s.EnsureStorage(true); err != nil {
			t.Fatal(err)
		}
	}

	if err := a.CreateRole(Role{Name: "instance", DisplayName: "Instance"}, []Perm{PermPageCreate}); err != nil {
		t.Fatal(err)
	}
	if !enA.HasPerm("instance", PermPageCreate) {
		t.Fatal("the writing instance does not apply its own permission")
	}
	b.WatchPolicies(ctx)
	if !enB.HasPerm("instance", PermPageCreate) {
		t.Error("the other instance did not pick the permission up")
	}

	if err := a.UpdateRole("instance", Role{Name: "instance", DisplayName: "Instance"}, nil); err != nil {
		t.Fatal(err)
	}
	b.WatchPolicies(ctx)
	if enB.HasPerm("instance", PermPageCreate) {
		t.Error("the other instance kept a permission that was removed")
	}
}
