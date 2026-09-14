package setting

import (
	"context"
	"errors"
	"reflect"

	"gorm.io/gorm"
)

// Store is the typed accessor for one registered setting type. The row is a
// singleton: there is at most one, and Save creates it on first use.
type Store[T any] struct {
	db *gorm.DB
}

// NewStore builds a store over db for model type T (the concrete struct, not
// a pointer).
func NewStore[T any](db *gorm.DB) *Store[T] {
	return &Store[T]{db: db}
}

// Get loads the singleton row. It returns gorm.ErrRecordNotFound when no row
// exists yet — settings are created on first save, not at registration time.
func (s *Store[T]) Get(ctx context.Context) (*T, error) {
	var item T
	if err := s.db.WithContext(ctx).First(&item).Error; err != nil {
		return nil, err
	}
	return &item, nil
}

// Save persists the singleton: it creates the row when none exists yet,
// otherwise updates the existing row in place, preserving its primary key and
// timestamps.
func (s *Store[T]) Save(ctx context.Context, item *T) error {
	if item == nil {
		return errors.New("setting: cannot save nil item")
	}
	var existing T
	err := s.db.WithContext(ctx).First(&existing).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return s.db.WithContext(ctx).Create(item).Error
	}
	if err != nil {
		return err
	}
	CopyEditable(reflect.ValueOf(&existing).Elem(), reflect.ValueOf(item).Elem())
	return s.db.WithContext(ctx).Save(&existing).Error
}

// CopyEditable copies every exported, non-bookkeeping field from src to dst.
// Bookkeeping fields (primary key and timestamps) belong to the existing row;
// the admin settings API reuses it when updating a singleton in place.
var bookkeeping = map[string]bool{"ID": true, "CreatedAt": true, "UpdatedAt": true, "DeletedAt": true}

func CopyEditable(dst, src reflect.Value) {
	for i := 0; i < dst.NumField(); i++ {
		f := dst.Type().Field(i)
		if !f.IsExported() || bookkeeping[f.Name] {
			continue
		}
		dst.Field(i).Set(src.Field(i))
	}
}
