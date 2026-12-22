// Package lookup reads a row that may not exist.
package lookup

import (
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// First is GORM's First, except that a missing row is not logged as an error.
func First(q *gorm.DB, dest any, conds ...any) error {
	found := q.Limit(1).Order(clause.OrderByColumn{Column: clause.PrimaryColumn}).Find(dest, conds...)
	if found.Error == nil && found.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return found.Error
}
