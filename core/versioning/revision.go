// Package versioning implements content revisions with field-level diffing
// and restore.
package versioning

import (
	"context"
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"time"

	"gorm.io/gorm"

	"github.com/gotailhq/gotail/internal/lookup"
)

// Snapshot is a full serialized object, stored as JSON.
type Snapshot json.RawMessage

// Value implements driver.Valuer.
func (s Snapshot) Value() (driver.Value, error) {
	if len(s) == 0 {
		return nil, nil
	}
	return []byte(s), nil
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
	ContentType string    `gorm:"size:100;not null;index:idx_revisions_object,priority:1"` // "blog.BlogPage"
	ObjectID    uint      `gorm:"index;not null;index:idx_revisions_object,priority:2"`    // ID of the page/snippet
	Data        Snapshot  `gorm:"type:jsonb;not null"`
	Comment     string    `gorm:"type:text"` // User-provided note
	CreatedBy   uint      `gorm:"not null"`
	CreatedAt   time.Time `gorm:"index;not null;index:idx_revisions_object,priority:3,sort:desc"`
	IsPublished bool      `gorm:"default:false"` // Was this revision ever published?
	Status      string    `gorm:"size:32"`       // draft | published | published + draft | unpublished
}

// TableName pins the table name.
func (Revision) TableName() string { return "revisions" }

// LiveReader fetches the current live data for an object as a JSON map.
type LiveReader func(ctx context.Context, contentType string, objectID uint) (map[string]interface{}, error)

// LiveWriter applies a snapshot map to the live object.
type LiveWriter func(ctx context.Context, contentType string, objectID uint, data map[string]interface{}) error

// Store manages revisions for content objects.
type Store struct {
	db         *gorm.DB
	liveReader LiveReader
	liveWriter LiveWriter
}

// NewStore builds a revision store over db.
func NewStore(db *gorm.DB) *Store {
	return &Store{db: db}
}

// SetLiveReader sets the function CompareWithLive reads the live object with.
func (s *Store) SetLiveReader(fn LiveReader) { s.liveReader = fn }

// SetLiveWriter sets the function RestoreRevision writes the live object with.
func (s *Store) SetLiveWriter(fn LiveWriter) { s.liveWriter = fn }

// CreateRevision stores data as a new JSON revision of the object.
func (s *Store) CreateRevision(ctx context.Context, contentType string, objectID uint, data interface{}, userID uint, comment, status string) (*Revision, error) {
	raw, err := json.Marshal(data)
	if err != nil {
		return nil, fmt.Errorf("versioning: serializing snapshot: %w", err)
	}
	rev := &Revision{
		ContentType: contentType,
		ObjectID:    objectID,
		Data:        Snapshot(raw),
		Comment:     comment,
		CreatedBy:   userID,
		CreatedAt:   time.Now().UTC(),
		Status:      status,
	}
	if err := s.db.WithContext(ctx).Create(rev).Error; err != nil {
		return nil, fmt.Errorf("versioning: creating revision: %w", err)
	}
	return rev, nil
}

// ListRevisions returns revisions for (contentType, objectID), newest first.
func (s *Store) ListRevisions(ctx context.Context, contentType string, objectID uint) ([]Revision, error) {
	var out []Revision
	err := s.db.WithContext(ctx).
		Where("content_type = ? AND object_id = ?", contentType, objectID).
		Order("created_at DESC, id DESC").
		Find(&out).Error
	if err != nil {
		return nil, fmt.Errorf("versioning: listing revisions: %w", err)
	}
	return out, nil
}

// LatestRevision returns the newest revision, or gorm.ErrRecordNotFound.
func (s *Store) LatestRevision(ctx context.Context, contentType string, objectID uint) (*Revision, error) {
	var rev Revision
	q := s.db.WithContext(ctx).
		Where("content_type = ? AND object_id = ?", contentType, objectID).
		Order("created_at DESC, id DESC")
	if err := lookup.First(q, &rev); err != nil {
		return nil, err
	}
	return &rev, nil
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
		Updates(map[string]any{"is_published": true, "status": "published"}).Error
}
