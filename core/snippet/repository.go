package snippet

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

// ListOptions controls pagination, sorting, and filtering for Repository.List.
type ListOptions struct {
	Page     int
	PageSize int
	SortBy   string
	SortDir  string // "asc" or "desc"
	Filters  map[string]string
}

// DefaultPageSize is used when ListOptions.PageSize is zero.
const DefaultPageSize = 20

// Repository is a generic CRUD repository for a registered snippet model.
// T must be the concrete model type (not a pointer).
type Repository[T any] struct {
	db *gorm.DB
}

// NewRepository builds a repository over db for model type T.
func NewRepository[T any](db *gorm.DB) *Repository[T] {
	return &Repository[T]{db: db}
}

// dbColumn resolves the GORM column name for a struct field: the gorm
// "column:" tag wins, otherwise the default NamingStrategy applies.
func dbColumn(f reflect.StructField) (string, bool) {
	for _, part := range strings.Split(f.Tag.Get("gorm"), ";") {
		part = strings.TrimSpace(part)
		if strings.HasPrefix(part, "column:") {
			name := strings.TrimSpace(strings.TrimPrefix(part, "column:"))
			return name, name != ""
		}
	}
	naming := schema.NamingStrategy{}
	return naming.ColumnName("", f.Name), true
}

// columnNames returns the GORM column names of T's exported fields (for
// validating sort/filter/search input and building safe SQL identifiers).
func columnNames[T any]() map[string]bool {
	var zero T
	t := reflect.TypeOf(zero)
	names := map[string]bool{}
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if f.PkgPath != "" {
			continue // unexported
		}
		if col, ok := dbColumn(f); ok {
			names[col] = true
		}
	}
	return names
}

// Create inserts a new snippet row.
func (r *Repository[T]) Create(ctx context.Context, item *T) error {
	if item == nil {
		return errors.New("snippet: cannot create nil item")
	}
	return r.db.WithContext(ctx).Create(item).Error
}

// GetByID loads one snippet by primary key.
func (r *Repository[T]) GetByID(ctx context.Context, id uint) (*T, error) {
	var item T
	if err := r.db.WithContext(ctx).First(&item, id).Error; err != nil {
		return nil, err
	}
	return &item, nil
}

// List returns one page of snippets plus the total matching count.
func (r *Repository[T]) List(ctx context.Context, opts ListOptions) ([]T, int64, error) {
	page := opts.Page
	if page < 1 {
		page = 1
	}
	size := opts.PageSize
	if size <= 0 {
		size = DefaultPageSize
	}

	var zero T
	q := r.db.WithContext(ctx).Model(&zero)

	for name, value := range opts.Filters {
		if !columnNames[T]()[name] {
			return nil, 0, fmt.Errorf("snippet: unknown filter field %q", name)
		}
		q = q.Where(name + " = ?", value)
	}

	if opts.SortBy != "" {
		if !columnNames[T]()[opts.SortBy] {
			return nil, 0, fmt.Errorf("snippet: unknown sort field %q", opts.SortBy)
		}
		dir := strings.ToLower(opts.SortDir)
		if dir == "desc" {
			q = q.Order(opts.SortBy + " DESC")
		} else {
			q = q.Order(opts.SortBy + " ASC")
		}
	}

	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	var items []T
	err := q.Offset((page - 1) * size).Limit(size).Find(&items).Error
	if err != nil {
		return nil, 0, err
	}
	return items, total, nil
}

// Update persists changes to an existing snippet row.
func (r *Repository[T]) Update(ctx context.Context, item *T) error {
	if item == nil {
		return errors.New("snippet: cannot update nil item")
	}
	return r.db.WithContext(ctx).Save(item).Error
}

// Delete removes a snippet row by primary key.
func (r *Repository[T]) Delete(ctx context.Context, id uint) error {
	var item T
	return r.db.WithContext(ctx).Delete(&item, id).Error
}

// Search returns snippets whose search fields contain the query (case-insensitive
// LIKE match on any of the given fields). An empty query yields no results.
func (r *Repository[T]) Search(ctx context.Context, query string, fields []string) ([]T, error) {
	query = strings.TrimSpace(query)
	if query == "" || len(fields) == 0 {
		return nil, nil
	}

	var zero T
	q := r.db.WithContext(ctx).Model(&zero)
	for i, name := range fields {
		if !columnNames[T]()[name] {
			return nil, fmt.Errorf("snippet: unknown search field %q", name)
		}
		if i == 0 {
			q = q.Where(name + " LIKE ?", "%"+query+"%")
		} else {
			q = q.Or(name + " LIKE ?", "%"+query+"%")
		}
	}

	var items []T
	if err := q.Find(&items).Error; err != nil {
		return nil, err
	}
	return items, nil
}
