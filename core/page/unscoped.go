package page

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/schema"

	"gotail.org/internal/instead"
	"gotail.org/internal/trash"
)

// What follows is for db.Unscoped(), which sees the pages in the trash bin as well.

const deletedAt = "deleted_at"

func errInTrash(p *BasePage) error {
	return fmt.Errorf("page: “%s” is in the trash bin: set deleted_at to nil to bring it back", p.Title)
}

var errNoType = errors.New("page: GORM needs the type of a page to delete it or to bring it back, such as db.Delete(&models.Story{}, 12). For a page.BasePage there is DeletePage of app.Pages()")

// isHalf reports whether the project deletes a BasePage or brings it back, such as one that a signal gets. Nothing that belongs to the
// page would follow. GoTail itself changes the path along with deleted_at.
func (of part) isHalf(stmt *gorm.Statement) bool {
	if stmt.Schema == nil || stmt.Schema.ModelType != reflect.TypeFor[BasePage]() {
		return false
	}
	values, _ := stmt.Dest.(map[string]any)
	_, isSet := values[deletedAt]
	_, isNamed := values["DeletedAt"]
	_, isMoved := values["path"]
	return of == deletes || of == updates && (isSet || isNamed) && !isMoved
}

// bringsBack reports whether a statement empties deleted_at.
func bringsBack(stmt *gorm.Statement, f *schema.Field, v any) bool {
	return f.DBName == deletedAt && stmt.Unscoped && instead.IsNothing(v)
}

// restoreRows is for Update("deleted_at", nil), maybe with a new parent_id. It leaves in values what else the pages get.
func (s *Store) restoreRows(stmt *gorm.Statement, ids []uint, values map[*schema.Field]any) error {
	deleted, parent := stmt.Schema.LookUpField(deletedAt), stmt.Schema.LookUpField("parent_id")
	if _, isBack := values[deleted]; !isBack {
		return nil
	}
	delete(values, deleted)
	var under *BasePage
	if to, isMoved := values[parent]; isMoved {
		into := reflect.New(stmt.Schema.ModelType)
		err := parent.Set(stmt.Context, into.Elem(), to)
		if err == nil {
			under, err = s.above(stmt.Context, into.Interface().(PageInterface).GetBasePage().ParentID)
		}
		if err != nil {
			return err
		}
	}

	waiting := map[uint]uint{} // with the page above
	n := 0
	for some := range slices.Chunk(ids, 1000) {
		var trashed []BasePage
		if err := s.db.Unscoped().Select("id", "parent_id", "path", "slug", "numchild").Where("id IN ? AND deleted_at IS NOT NULL", some).Find(&trashed).Error; err != nil {
			return err
		}
		n += len(trashed)
		if under == nil {
			var err error
			if trashed, err = s.restoreTogether(stmt.Context, trashed); err != nil {
				return err
			}
		}
		for _, p := range trashed {
			waiting[p.ID] = p.ParentID
		}
	}
	if n == len(ids) {
		delete(values, parent) // they come back there
	}
	var bring func(id uint) error
	bring = func(id uint) error {
		above, isWaiting := waiting[id]
		if !isWaiting {
			return nil
		}
		delete(waiting, id)
		if under == nil {
			if err := bring(above); err != nil {
				return err
			}
		}
		_, back, err := s.restore(stmt.Context, s.db, id, under, true)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil // it is back already, with its section
		}
		if err != nil {
			return err
		}
		s.siteChanged(stmt.Context)
		return s.reportRestored(stmt.Context, back)
	}
	for _, id := range ids {
		if err := bring(id); err != nil {
			return err
		}
	}
	return nil
}

// restoreTogether does with a few statements what restore does for each page, for those that only need their old place again: the page
// above is there, nobody has their address, and they have no pages below them, no draft and no plan. It returns the others.
func (s *Store) restoreTogether(ctx context.Context, trashed []BasePage) (others []BasePage, err error) {
	if len(trashed) < 2 {
		return trashed, nil
	}
	ids, above := make([]uint, len(trashed)), make([]uint, len(trashed))
	for i, p := range trashed {
		ids[i], above[i] = p.ID, p.ParentID
	}
	var parents []BasePage
	if err := s.db.Select("id", "path").Where("id IN ?", above).Find(&parents).Error; err != nil {
		return nil, err
	}
	places := map[uint]Path{}
	for _, p := range parents {
		places[p.ID] = p.Path
	}
	paths, slugs := make([]Path, len(trashed)), make([]string, len(trashed))
	for i, p := range trashed {
		paths[i], slugs[i] = places[p.ParentID].ChildPath(p.Slug), p.Slug
	}
	var taken []Path
	var busy []uint     // with something about them that needs a closer look
	var wanted []string // by drafts
	planned, drafted := s.db.Model(&Schedule{}).Select("page_id").Where("page_id IN ?", ids), s.db.Model(&pageDraft{}).Select("page_id").Where("page_id IN ?", ids)
	if err := errors.Join(
		s.db.Model(&BasePage{}).Where("path IN ?", paths).Pluck("path", &taken).Error,
		s.db.Raw("? UNION ALL ?", planned, drafted).Scan(&busy).Error,
		s.db.Model(&pageDraft{}).Where("slug IN ?", slugs).Pluck("slug", &wanted).Error,
	); err != nil {
		return nil, err
	}
	isTaken := map[Path]bool{}
	for _, path := range taken {
		isTaken[path] = true
	}
	back, below := []uint{}, map[uint]int{}
	for i, p := range trashed {
		path := paths[i]
		if places[p.ParentID] == "" || isTaken[path] || p.NumChild > 0 || p.Path != asidePath(p.ID) || slices.Contains(busy, p.ID) || slices.Contains(wanted, p.Slug) || slices.Contains(ownNames, p.Slug) {
			others = append(others, p)
			continue
		}
		isTaken[path], back = true, append(back, p.ID)
		below[p.ParentID]++
	}
	if len(back) == 0 {
		return others, nil
	}
	restored := func() *gorm.DB { return s.db.Model(&BasePage{}).Where("id IN ?", back) }
	parent := func(what string) clause.Expr {
		return gorm.Expr("(SELECT " + what + " FROM gotail_pages above WHERE above.id = gotail_pages.parent_id)")
	}
	err = errors.Join(
		restored().Unscoped().UpdateColumns(map[string]any{"path": gorm.Expr("? || '.' || slug", parent("above.path")), "depth": parent("above.depth + 1"), deletedAt: nil}).Error,
		s.db.Where("kind = ? AND object_id IN ?", trash.Page, back).Delete(&trash.Entry{}).Error,
	)
	for id, n := range below {
		err = errors.Join(err, countChild(s.db, places[id], n))
	}
	if err != nil {
		return nil, err
	}
	if err := visitorsSee(s.db, fillDates(s.db, restored)); err != nil {
		return nil, err
	}
	s.siteChanged(ctx)
	return others, s.reportRestored(ctx, back)
}

// bringBack is for Save with a page from the trash bin whose DeletedAt is empty now.
func (s *Store) bringBack(ctx context.Context, p PageInterface) error {
	base := p.GetBasePage()
	var was []BasePage
	if err := s.db.Unscoped().Where("id = ? AND deleted_at IS NOT NULL", base.ID).Find(&was).Error; err != nil || len(was) == 0 {
		return err
	}
	if base.DeletedAt.Valid {
		return errInTrash(base)
	}
	var under *BasePage
	if base.ParentID != was[0].ParentID {
		above, err := s.above(ctx, base.ParentID)
		if err != nil {
			return err
		}
		under = above
	}
	_, back, err := s.restore(ctx, s.db, base.ID, under, true)
	if err != nil {
		return err
	}
	s.isBack = true
	s.siteChanged(ctx)
	if err := s.reportRestored(ctx, back[1:]); err != nil { // Save reports the page itself
		return err
	}
	now, err := readPage(s.db, base.ID)
	if err != nil {
		return err
	}
	if base.Slug == was[0].Slug {
		base.Slug = now.Slug // another page may have the old one
	}
	if sameTime(base.PublishedAt, was[0].PublishedAt) {
		base.PublishedAt = now.PublishedAt // its time may be over
	}
	base.Path = now.Path
	return nil
}

// deleteTrashed deletes those of the pages for good that are in the trash bin, with what went there with them, and returns the others.
func (s *Store) deleteTrashed(ctx context.Context, pages []PageInterface) (others []PageInterface, err error) {
	var gone []BasePage
	var alone []uint // with an entry of their own, and nothing below them
	for _, p := range pages {
		base := p.GetBasePage()
		if !base.DeletedAt.Valid {
			others = append(others, p)
			continue
		}
		if base.NumChild == 0 && base.Path == asidePath(base.ID) {
			gone, alone = append(gone, *base), append(alone, base.ID)
			continue
		}
		section, err := sectionOf(s.db, base.Path)
		if err == nil && len(section) > 0 {
			err = errors.Join(leaveTrash(s.db, base), deleteForGood(ctx, s.db, section))
		}
		if err != nil {
			return nil, err
		}
	}
	for some := range slices.Chunk(alone, 1000) {
		if err := s.db.Where("kind = ? AND object_id IN ?", trash.Page, some).Delete(&trash.Entry{}).Error; err != nil {
			return nil, err
		}
	}
	return others, deleteForGood(ctx, s.db, gone)
}
