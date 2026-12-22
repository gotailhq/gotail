package setting

import (
	"context"
	"errors"
	"reflect"

	"gorm.io/gorm"

	"github.com/gotailhq/gotail/internal/formfield"
	"github.com/gotailhq/gotail/internal/lookup"
)

// Store reads and writes the single row of setting type T.
type Store[T any] struct {
	db *gorm.DB
}

// NewStore builds a store for T, which must be the struct type, not a pointer.
func NewStore[T any](db *gorm.DB) *Store[T] {
	return &Store[T]{db: db}
}

// Get loads the row. It returns gorm.ErrRecordNotFound before the first save.
func (s *Store[T]) Get(ctx context.Context) (*T, error) {
	var item T
	if err := lookup.First(s.db.WithContext(ctx), &item); err != nil {
		return nil, err
	}
	return &item, nil
}

// Save creates the row, or updates the existing one and keeps its ID.
func (s *Store[T]) Save(ctx context.Context, item *T) error {
	if item == nil {
		return errors.New("setting: cannot save nil item")
	}
	var existing T
	err := lookup.First(s.db.WithContext(ctx), &existing)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return s.db.WithContext(ctx).Create(item).Error
	}
	if err != nil {
		return err
	}
	copyFields(reflect.ValueOf(&existing).Elem(), reflect.ValueOf(item).Elem())
	return s.db.WithContext(ctx).Save(&existing).Error
}

// copyFields copies every exported field except the bookkeeping ones from src to dst.
func copyFields(dst, src reflect.Value) {
	for i := 0; i < dst.NumField(); i++ {
		f := dst.Type().Field(i)
		if f.IsExported() && !formfield.Bookkeeping(f.Name) {
			dst.Field(i).Set(src.Field(i))
		}
	}
}
