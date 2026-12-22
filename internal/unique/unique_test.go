package unique_test

import (
	"testing"

	"github.com/gotailhq/gotail/internal/testutil"
	"github.com/gotailhq/gotail/internal/unique"
)

type profile struct {
	ID      uint
	Name    string `gorm:"uniqueIndex"`
	OwnerID *uint  `gorm:"unique"`
	Kind    string `gorm:"uniqueIndex:idx_profiles_public,where:kind = 'public'"`
}

func TestCheck(t *testing.T) {
	db := testutil.NewTestDB(t, &profile{})
	owner := uint(7)
	for _, p := range []profile{{Name: "Ada", OwnerID: &owner, Kind: "public"}, {Kind: "private"}} {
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
