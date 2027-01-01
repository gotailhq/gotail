package tests

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"testing"

	"gorm.io/gorm"

	"gotail.org"
	"gotail.org/core/media"
	"gotail.org/core/rbac"
	"gotail.org/core/search"
	"gotail.org/internal/testutil"
)

// queriesOf returns how many statements fn sends to the database.
func queriesOf(t *testing.T, db *gorm.DB, fn func() error) (n int) {
	t.Helper()
	isOver := false
	count := func(*gorm.DB) {
		if !isOver {
			n++
		}
	}
	name, on := fmt.Sprintf("tests:%p", &isOver), db.Callback()
	_ = on.Query().After("*").Register(name, count)
	_ = on.Row().After("*").Register(name, count)
	_ = on.Raw().After("*").Register(name, count)
	_ = on.Create().After("*").Register(name, count)
	_ = on.Update().After("*").Register(name, count)
	_ = on.Delete().After("*").Register(name, count)
	ok(t, fn())
	isOver = true
	return n
}

// What takes one statement, or one for each row in hand, does not take more of them with every row.
func TestStatementsDoNotGrowWithTheRows(t *testing.T) {
	db := shop(t, gotail.Config{}).DB()
	var file bytes.Buffer
	ok(t, png.Encode(&file, image.NewGray(image.Rect(0, 0, 4, 3))))
	wares := make([]ware, 40)
	for i := range 40 {
		wares[i].Name = fmt.Sprint("Ware ", i)
		testutil.Stored(t, db, media.Image{Title: fmt.Sprint("Picture ", i), Upload: bytes.NewReader(file.Bytes())})
	}
	ok(t, db.Create(&wares).Error)
	for i := range 20 {
		ok(t, db.Create(&rbac.Role{Name: fmt.Sprint("press", i), DisplayName: fmt.Sprint("Press ", i), Permissions: []rbac.Perm{rbac.PermPageView}}).Error)
	}
	for what, check := range map[string]struct {
		most int
		do   func() error
	}{
		"a text for 40 pictures": {20, func() error { return db.Model(&media.Image{}).Where("1 = 1").Update("alt_text", "The quay").Error }},
		"40 saves of snippets in a transaction": {50, func() error {
			return db.Transaction(func(tx *gorm.DB) error {
				for i := range wares {
					wares[i].Name = fmt.Sprint("Rope ", i)
					if err := tx.Save(&wares[i]).Error; err != nil {
						return err
					}
				}
				return nil
			})
		}},
		"the list of 20 groups": {2, func() error { _, err := rbac.NewStore(db, nil).Roles(); return err }},
	} {
		if n := queriesOf(t, db, check.do); n > check.most {
			t.Errorf("%s: %d statements, want at most %d", what, n, check.most)
		}
	}
	var pictures []media.Image
	var found []ware
	ok(t, db.Scopes(search.For("quay")).Find(&pictures).Error)
	ok(t, db.Scopes(search.For("rope")).Find(&found).Error)
	if len(pictures) != 40 || len(found) != 40 {
		t.Errorf("the search finds %d pictures and %d wares, want 40 of both", len(pictures), len(found))
	}
	roles, err := rbac.NewStore(db, nil).Roles()
	ok(t, err)
	for _, r := range roles {
		var one rbac.Role
		if ok(t, db.First(&one, "name = ?", r.Name).Error); fmt.Sprint(one.Permissions) != fmt.Sprint(r.Permissions) {
			t.Errorf("%s may %v in the list, and %v alone", r.Name, r.Permissions, one.Permissions)
		}
	}
}

// A step back to a savepoint takes some of the changes back, and the search has to know the others.
func TestTheSearchKnowsWhatATransactionHasKept(t *testing.T) {
	db := shop(t, gotail.Config{}).DB()
	ok(t, db.Transaction(func(tx *gorm.DB) error {
		_ = tx.Transaction(func(tx *gorm.DB) error {
			ok(t, tx.Create(&ware{Name: "Anchor lost"}).Error)
			return gorm.ErrInvalidData
		})
		ok(t, tx.Create(&ware{Name: "Anchor kept"}).Error)
		w := ware{Name: "Anchor gone"}
		ok(t, tx.Create(&w).Error)
		return tx.Delete(&w).Error
	}))
	var found []ware
	if ok(t, db.Scopes(search.For("anchor")).Find(&found).Error); len(found) != 1 || found[0].Name != "Anchor kept" {
		t.Errorf("the search finds %+v", found)
	}
}
