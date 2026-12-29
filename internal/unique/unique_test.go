package unique_test

import (
	"testing"

	"gotail.org/internal/testutil"
	"gotail.org/internal/unique"
)

type profile struct {
	ID      uint
	Name    string  `gorm:"uniqueIndex"`
	OwnerID *uint   `gorm:"unique"`
	Kind    string  `gorm:"uniqueIndex:idx_profiles_public,where:kind = 'public'"`
	Badge   *string `gorm:"unique"`
}

func TestCheck(t *testing.T) {
	db := testutil.NewTestDB(t, &profile{})
	owner := uint(7)
	none, gold := "", "gold"
	for _, p := range []profile{{Name: "Ada", OwnerID: &owner, Kind: "public", Badge: &gold}, {Kind: "private", Badge: &none}} {
		if err := db.Create(&p).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		row  profile
		want string
	}{
		{profile{Name: "Grace", Kind: "private"}, ""},
		{profile{ID: 1, Name: "Ada", OwnerID: &owner, Kind: "public"}, ""},
		{profile{ID: 2, Name: "Ada"}, "Name is already taken by another profile."},
		{profile{Name: "Grace", OwnerID: &owner}, "Owner ID is already taken by another profile."},
		{profile{}, "Only one profile can be without Name, and there is one already."},
		{profile{Name: "Grace", Badge: &none}, "Only one profile can be without Badge, and there is one already."},
		{profile{Name: "Grace", Badge: &gold}, "Badge is already taken by another profile."},
	} {
		got := ""
		if err := unique.Check(db, &c.row, "profile"); err != nil {
			got = err.Error()
		}
		if got != c.want {
			t.Errorf("%+v: %q, want %q", c.row, got, c.want)
		}
	}
}

func TestAStoredValueIsNamed(t *testing.T) {
	db := testutil.NewTestDB(t, &profile{})
	owner := uint(42)
	if err := db.Create(&profile{Name: "Ada", OwnerID: &owner}).Error; err != nil {
		t.Fatal(err)
	}
	err := unique.CheckStored(db, &profile{}, func(column string) any { return map[string]any{"id": int64(9), "owner_id": int64(42)}[column] }, "profile")
	if err == nil || err.Error() != "Owner ID “42” is already taken by another profile." {
		t.Error(err)
	}
}
