// Package changes counts what happens to the pages, so that a program notices what another one with the same database has done.
package changes

import (
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	Site  = "site"  // what visitors see
	Pages = "pages" // everything, drafts as well
)

// SiteCount reads the count of Site along with something else.
const SiteCount = "SELECT n FROM gotail_changes WHERE name = 'site'"

// Count is how often something has changed so far.
type Count struct {
	Name string `gorm:"primaryKey"`
	N    int64  `gorm:"not null;default:0"`
}

func (Count) TableName() string { return "gotail_changes" }

// Start makes a row for each count, after the table is there.
func Start(db *gorm.DB) error {
	return db.Clauses(clause.OnConflict{DoNothing: true}).Create([]Count{{Name: Site}, {Name: Pages}}).Error
}

// Add counts a change, in its transaction. It comes after the row of the root page, which every change of the pages locks first.
func Add(tx *gorm.DB, name string) error {
	return tx.Model(&Count{}).Where("name = ?", name).UpdateColumn("n", gorm.Expr("n + 1")).Error
}

func Of(db *gorm.DB, name string) (n int64, err error) {
	return n, db.Model(&Count{}).Where("name = ?", name).Limit(1).Pluck("n", &n).Error
}
