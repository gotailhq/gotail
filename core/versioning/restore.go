package versioning

import (
	"context"
	"fmt"
)

// RestoreRevision writes the revision's content back with the LiveWriter.
func (s *Store) RestoreRevision(ctx context.Context, revisionID uint) error {
	if s.liveWriter == nil {
		return fmt.Errorf("versioning: no live writer configured")
	}
	rev, err := s.GetRevision(ctx, revisionID)
	if err != nil {
		return err
	}
	data, err := decodeSnapshot(rev.Data)
	if err != nil {
		return err
	}
	if err := s.liveWriter(ctx, rev.ContentType, rev.ObjectID, data); err != nil {
		return fmt.Errorf("versioning: restoring revision %d: %w", revisionID, err)
	}
	return nil
}
