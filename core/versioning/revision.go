// Package versioning implements content revisions with field-level diffing
// and restore.
package versioning

import (
	"cmp"
	"context"
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/schema"

	"gotail.org/internal/lookup"
)

// Snapshot is a full serialized object, stored as JSON.
type Snapshot json.RawMessage

// Value implements driver.Valuer.
func (s Snapshot) Value() (driver.Value, error) {
	if len(s) == 0 {
		return nil, nil
	}
	return string(s), nil
}

// Scan implements sql.Scanner.
func (s *Snapshot) Scan(v any) error {
	switch x := v.(type) {
	case nil:
		*s = nil
	case []byte:
		b := make([]byte, len(x))
		copy(b, x)
		*s = Snapshot(b)
	case string:
		*s = Snapshot([]byte(x))
	default:
		return fmt.Errorf("versioning: cannot scan %T into Snapshot", v)
	}
	return nil
}

// Revision is the version history record.
type Revision struct {
	ID          uint      `gorm:"primarykey"`
	ContentType string    `gorm:"not null;index:idx_gotail_revisions_object,priority:1"`       // "blog.BlogPage"
	ObjectID    uint      `gorm:"index;not null;index:idx_gotail_revisions_object,priority:2"` // ID of the page/snippet
	Data        Snapshot  `gorm:"type:jsonb;not null"`
	Comment     string    `gorm:"type:text"` // User-provided note
	CreatedBy   uint      `gorm:"not null"`
	CreatedAt   time.Time `gorm:"index;not null;index:idx_gotail_revisions_object,priority:3,sort:desc"`
	Status      string    // draft | published | published + draft | unpublished
	// Columns has the column of each field that Data calls something else, such as {"content": "body"}. A field that gets
	// another name later finds its old content by it.
	Columns Snapshot `gorm:"type:jsonb"`
}

// ColumnOf returns the column of the field that Data has under this name. naming is how the database calls the others.
func (r Revision) ColumnOf(name string, naming schema.Namer) string {
	var columns map[string]string
	if len(r.Columns) > 0 {
		_ = json.Unmarshal(r.Columns, &columns)
	}
	return cmp.Or(columns[name], naming.ColumnName("", name))
}

// TableName pins the table name.
func (Revision) TableName() string { return "gotail_revisions" }

// Store manages revisions for content objects.
type Store struct{ db *gorm.DB }

// NewStore builds a revision store over db.
func NewStore(db *gorm.DB) *Store {
	return &Store{db: db}
}

// CreateRevision stores data as a new JSON revision of the object.
func (s *Store) CreateRevision(ctx context.Context, contentType string, objectID uint, data interface{}, userID uint, comment, status string) (*Revision, error) {
	raw, err := json.Marshal(data)
	if err != nil {
		return nil, fmt.Errorf("versioning: serializing snapshot: %w", err)
	}
	// Somebody may have set the clock back. A version is never older than the one before it, or it would not be the newest.
	at := time.Now().UTC()
	var before []time.Time
	if err := s.of(ctx, contentType, objectID).Where("created_at > ?", at).Order("created_at DESC").Limit(1).Pluck("created_at", &before).Error; err != nil {
		return nil, fmt.Errorf("versioning: looking for the newest revision: %w", err)
	}
	if len(before) > 0 {
		at = before[0]
	}
	rev := &Revision{
		ContentType: contentType,
		ObjectID:    objectID,
		Data:        Snapshot(raw),
		Comment:     comment,
		CreatedBy:   userID,
		CreatedAt:   at,
		Status:      status,
	}
	if err := s.db.WithContext(ctx).Create(rev).Error; err != nil {
		return nil, fmt.Errorf("versioning: creating revision: %w", err)
	}
	return rev, nil
}

func (s *Store) of(ctx context.Context, contentType string, objectID uint) *gorm.DB {
	return s.db.WithContext(ctx).Model(&Revision{}).Where("content_type = ? AND object_id = ?", contentType, objectID)
}

// ListRevisions returns the revisions of an object without their Data, newest first, and
// how many there are. A limit of 0 returns them all.
func (s *Store) ListRevisions(ctx context.Context, contentType string, objectID uint, limit, offset int) ([]Revision, int, error) {
	var total int64
	if err := s.of(ctx, contentType, objectID).Count(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("versioning: counting revisions: %w", err)
	}
	q := s.of(ctx, contentType, objectID).Omit("data").Order("created_at DESC, id DESC").Offset(offset)
	if limit > 0 {
		q = q.Limit(limit)
	}
	var out []Revision
	if err := q.Find(&out).Error; err != nil {
		return nil, 0, fmt.Errorf("versioning: listing revisions: %w", err)
	}
	return out, int(total), nil
}

// LatestRevision returns the newest revision, or gorm.ErrRecordNotFound.
func (s *Store) LatestRevision(ctx context.Context, contentType string, objectID uint) (*Revision, error) {
	var rev Revision
	if err := lookup.First(s.of(ctx, contentType, objectID).Order("created_at DESC, id DESC"), &rev); err != nil {
		return nil, err
	}
	return &rev, nil
}

// LatestPublished returns the id of the newest published revision, or 0.
func (s *Store) LatestPublished(ctx context.Context, contentType string, objectID uint) (uint, error) {
	var ids []uint
	err := s.of(ctx, contentType, objectID).Where("status = ?", "published").Order("created_at DESC, id DESC").Limit(1).Pluck("id", &ids).Error
	if err != nil || len(ids) == 0 {
		return 0, err
	}
	return ids[0], nil
}

// RevisionBefore returns the revision that rev replaced, or gorm.ErrRecordNotFound.
func (s *Store) RevisionBefore(ctx context.Context, rev *Revision) (*Revision, error) {
	var found Revision
	q := s.of(ctx, rev.ContentType, rev.ObjectID).
		Where("created_at < ? OR created_at = ? AND id < ?", rev.CreatedAt, rev.CreatedAt, rev.ID).
		Order("created_at DESC, id DESC")
	if err := lookup.First(q, &found); err != nil {
		return nil, err
	}
	return &found, nil
}

// GetRevision loads a revision by ID.
func (s *Store) GetRevision(ctx context.Context, revisionID uint) (*Revision, error) {
	var rev Revision
	if err := lookup.First(s.db.WithContext(ctx), &rev, revisionID); err != nil {
		return nil, err
	}
	return &rev, nil
}

// MarkPublished marks a revision as published.
func (s *Store) MarkPublished(ctx context.Context, revisionID uint) error {
	return s.db.WithContext(ctx).Model(&Revision{}).Where("id = ?", revisionID).
		Update("status", "published").Error
}
