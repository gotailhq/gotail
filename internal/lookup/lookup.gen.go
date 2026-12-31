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

// Page fills out with one screen of q, and says how many rows there are in all. A limit of 0 means every row, and nobody has to count then.
func Page(q *gorm.DB, limit, offset int, out any) (total int, err error) {
	if limit == 0 {
		found := q.Find(out)
		return int(found.RowsAffected), found.Error
	}
	var all int64
	if err := q.Session(&gorm.Session{}).Count(&all).Error; err != nil {
		return 0, err
	}
	return int(all), q.Limit(limit).Offset(offset).Find(out).Error
}

// Save is GORM's Save, except that it does not insert a row again that somebody has deleted.
func Save(db *gorm.DB, item any) error {
	saved := db.Select("*").Save(item) // without Select it does
	if saved.Error == nil && saved.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return cleancommit.ErrorOf(saved)
}
