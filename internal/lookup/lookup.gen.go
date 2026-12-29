// Package lookup has the queries GORM has no method for. Its log looks past files named .gen.go.
package lookup

import (
	"math"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"gotail.org/internal/cleancommit"
)

// First is GORM's First, except that a missing row is not logged as an error.
func First(q *gorm.DB, dest any, conds ...any) error {
	for _, cond := range conds {
		if id, ok := cond.(uint); ok && uint64(id) > math.MaxInt64 {
			return gorm.ErrRecordNotFound // PostgreSQL has no such number
		}
	}
	found := q.Limit(1).Order(clause.OrderByColumn{Column: clause.PrimaryColumn}).Find(dest, conds...)
	if found.Error == nil && found.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return found.Error
}

// Save is GORM's Save, except that it does not insert a row again that somebody has deleted.
func Save(db *gorm.DB, item any) error {
	saved := db.Select("*").Save(item) // without Select it does
	if saved.Error == nil && saved.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return cleancommit.ErrorOf(saved)
}
