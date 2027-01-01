package rbac

import (
	"context"
	"testing"

	"gotail.org/core/auth"
	"gotail.org/core/cache"
	"gotail.org/internal/testutil"
)

func TestPermissionChangeReachesAnotherInstance(t *testing.T) {
	db := testutil.NewTestDB(t, &auth.User{})
	shared := cache.NewMemory()
	ctx := context.Background()

	enA, enB := NewEnforcer(), NewEnforcer()
	b := NewStore(db, enB).UseCache(shared)
	a := NewStore(db, enA).UseCache(shared) // the last one belongs to the handle
	for _, s := range []*Store{a, b} {
		if err := s.EnsureStorage(true); err != nil {
			t.Fatal(err)
		}
	}

	if err := db.Create(&Role{Name: "instance", DisplayName: "Instance", Permissions: []Perm{PermPageCreate}}).Error; err != nil {
		t.Fatal(err)
	}
	if !enA.HasPerm("instance", PermPageCreate) {
		t.Fatal("the writing instance does not apply its own permission")
	}
	b.WatchPolicies(ctx)
	if !enB.HasPerm("instance", PermPageCreate) {
		t.Error("the other instance did not pick the permission up")
	}

	if err := db.Save(&Role{Name: "instance", DisplayName: "Instance"}).Error; err != nil {
		t.Fatal(err)
	}
	b.WatchPolicies(ctx)
	if enB.HasPerm("instance", PermPageCreate) {
		t.Error("the other instance kept a permission that was removed")
	}
}
