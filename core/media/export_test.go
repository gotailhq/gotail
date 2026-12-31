package media

import (
	"context"
	"io"

	"gorm.io/gorm"
)

func (s *Store) DB() *gorm.DB { return s.db }

// UploadImage stores a new image with this store, also when another one has the same database.
func (s *Store) UploadImage(ctx context.Context, info Image, r io.Reader) (*Image, error) {
	info.Upload = r
	s.know()
	if err := s.db.WithContext(ctx).Create(&info).Error; err != nil {
		return nil, err
	}
	return &info, nil
}

func (s *Store) UploadDocument(ctx context.Context, info Document, r io.Reader) (*Document, error) {
	info.Upload = r
	s.know()
	if err := s.db.WithContext(ctx).Create(&info).Error; err != nil {
		return nil, err
	}
	return &info, nil
}
