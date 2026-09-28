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
)

// Snapshot is a full serialized object stored as jsonb (portable JSON:
// SQLite in tests, Postgres jsonb in production).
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
	ID uint `gorm:"primarykey"`
	// content_type is the head of idx_revisions_object, the index an object's
	// history is read with.
	ContentType string    `gorm:"size:100;not null;index:idx_revisions_object,priority:1"` // "blog.BlogPage"
	ObjectID    uint      `gorm:"index;not null;index:idx_revisions_object,priority:2"`    // ID of the page/snippet
	Data        Snapshot  `gorm:"type:jsonb;not null"`                                     // Full serialized snapshot
	Comment     string    `gorm:"type:text"`                                               // User-provided note
	CreatedBy   uint      `gorm:"not null"`
	CreatedAt   time.Time `gorm:"index;not null;index:idx_revisions_object,priority:3,sort:desc"`
	IsPublished bool      `gorm:"default:false"` // Was this revision the live version?
	Status      string    `gorm:"size:32"`       // Status at creation time: draft | published | published + draft | unpublished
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

// SetLiveReader wires the function that reads live object data (used by
// CompareWithLive).
func (s *Store) SetLiveReader(fn LiveReader) { s.liveReader = fn }

// SetLiveWriter wires the function that writes a snapshot to the live object
// (used by RestoreRevision).
func (s *Store) SetLiveWriter(fn LiveWriter) { s.liveWriter = fn }

// CreateRevision stores a new revision for (contentType, objectID). The data
// is JSON-serialized into the snapshot.
func (s *Store) CreateRevision(ctx context.Context, contentType string, objectID uint, data interface{}, userID uint, comment string) error {
	raw, err := json.Marshal(data)
	if err != nil {
		return fmt.Errorf("versioning: serializing snapshot: %w", err)
	}
	rev := &Revision{
		ContentType: contentType,
		ObjectID:    objectID,
		Data:        Snapshot(raw),
		Comment:     comment,
		CreatedBy:   userID,
		CreatedAt:   time.Now().UTC(),
	}
	if err := s.db.WithContext(ctx).Create(rev).Error; err != nil {
		return fmt.Errorf("versioning: creating revision: %w", err)
	}
	return nil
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

// GetRevision loads a revision by ID.
func (s *Store) GetRevision(ctx context.Context, revisionID uint) (*Revision, error) {
	var rev Revision
	if err := s.db.WithContext(ctx).First(&rev, revisionID).Error; err != nil {
		return nil, err
	}
	return &rev, nil
}

// MarkPublished flags a revision as the live version.
func (s *Store) MarkPublished(ctx context.Context, revisionID uint) error {
	return s.db.WithContext(ctx).Model(&Revision{}).Where("id = ?", revisionID).
		Update("is_published", true).Error
}
