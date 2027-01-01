package page

import (
	"context"
	"errors"
	"slices"
	"time"

	"gorm.io/gorm"

	"gotail.org/core/hooks"
	"gotail.org/internal/instead"
	"gotail.org/internal/lookup"
	"gotail.org/internal/refusal"
	"gotail.org/internal/sectionctx"
	"gotail.org/internal/trash"
)

// EnsureAbstractRoot returns the abstract root page, creating it if needed.
func (s *Store) EnsureAbstractRoot(ctx context.Context) (*BasePage, error) {
	var p BasePage
	err := lookup.First(s.db.WithContext(ctx).Where("path = ?", RootPath), &p)
	if err == nil {
		return &p, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	p = BasePage{
		Path:        RootPath,
		Depth:       0,
		Title:       "Root",
		Slug:        "root",
		ContentType: RootPageContentType,
		SortOrder:   0,
		Live:        true, // the root is always published
	}
	if err := instead.Own(s.db.WithContext(ctx)).Create(&p).Error; err != nil {
		return nil, err
	}
	return &p, nil
}

// CreatePage inserts p under parent, as its last child and as a draft.
func (s *Store) CreatePage(ctx context.Context, parent *BasePage, p PageInterface) error {
	if err := s.create(ctx, parent, p); err != nil {
		return err
	}
	s.stampURL(ctx, p.GetBasePage())
	s.fire(s.hookContext(ctx), hooks.HookAfterSave, p)
	return nil
}

func (s *Store) create(ctx context.Context, parent *BasePage, p PageInterface) error {
	if !fits(p, parent.ContentType) {
		return refusePlace(p.ContentType(), parent)
	}

	base := p.GetBasePage()
	base.Path = parent.Path.ChildPath(base.Slug)
	base.Depth = parent.Depth + 1
	base.ContentType = p.ContentType()
	base.NumChild, base.LatestRevisionID, base.HasUnpublishedChanges = 0, nil, false
	base.Live, base.PublishedAt, base.FirstPublishedAt, base.LastPublishedAt = false, nil, nil, nil // p may be a copy of a page that is online

	// The hook may fill in the title or the slug, so both are checked after it.
	if err := s.beforeSave(ctx, p); err != nil {
		return err
	}
	if err := validateBase(base); err != nil {
		return err
	}
	return s.change(ctx, func(tx *gorm.DB) error {
		above, err := readPage(tx, parent.ID)
		if err != nil {
			return err
		}
		base.Path, base.Depth, base.ParentID = above.Path.ChildPath(base.Slug), above.Depth+1, above.ID
		if err := checkPathFree(tx, base.Path, 0); err != nil {
			return err
		}
		if base.SortOrder, err = nextSortOrder(tx, above.Path); err != nil {
			return err
		}
		if err := instead.Own(tx).Create(base).Error; err != nil {
			return err
		}
		if err := saveExtras(ctx, tx, p, true); err != nil {
			return err
		}
		if err := countChild(tx, above.Path, 1); err != nil {
			return err
		}
		return s.callAlso(ctx, tx, base.ID)
	})
}

// fits reports whether a page of type child may be right below one of type parent. It may be
// below an unknown type.
func fits(child PageInterface, parent string) bool {
	allows := func(types []string, contentType string) bool {
		return len(types) == 0 || slices.Contains(types, contentType)
	}
	above, ok := LookupPageType(parent)
	return (!ok || allows(above.AllowedChildTypes(), child.ContentType())) && allows(child.AllowedParentTypes(), parent)
}

func refusePlace(contentType string, parent *BasePage) error {
	if IsRoot(parent) {
		return refusal.New("A page of the type “%s” cannot be at the top level.", TypeLabel(contentType))
	}
	return refusal.New("A page of the type “%s” cannot be placed under “%s”.", TypeLabel(contentType), parent.Title)
}

func nextSortOrder(tx *gorm.DB, parent Path) (int, error) {
	var last int
	err := childrenWhere(tx.Model(&BasePage{}), parent).Select("COALESCE(MAX(sort_order), -1)").Scan(&last).Error
	return last + 1, err
}

func countChild(tx *gorm.DB, parent Path, change int) error {
	return rowsOfPages(tx).Where("path = ?", string(parent)).
		UpdateColumn("numchild", gorm.Expr("numchild + ?", change)).Error
}

// checkDraftFits refuses a move that would keep the draft of p from being published.
func checkDraftFits(tx *gorm.DB, p, dest *BasePage) error {
	var draft pageDraft
	if err := tx.Where("page_id = ?", p.ID).Limit(1).Find(&draft).Error; err != nil || draft.Slug == "" || draft.Slug == p.Slug {
		return err
	}
	err := checkPathFree(tx, dest.Path.ChildPath(draft.Slug), p.ID)
	if errors.Is(err, ErrSlugTaken) {
		return refusal.New("The draft of “%s” has the slug “%s”, which is taken there.", p.Title, draft.Slug)
	}
	return err
}

// MovePage moves p and its descendants under newParent, as its last child.
func (s *Store) MovePage(ctx context.Context, p *BasePage, newParent *BasePage) error {
	if IsRoot(p) {
		return refusal.New("The root page cannot be moved.")
	}
	if p.ID == newParent.ID {
		return refusal.New("A page cannot be moved under itself.")
	}
	moved, err := MaterializePage(ctx, s.db, p)
	child := moved
	if err != nil {
		child = &OrphanPage{BasePage: *p}
	}
	if !fits(child, newParent.ContentType) {
		return refusePlace(p.ContentType, newParent)
	}

	oldURL, urlOf := "", s.urls(ctx)
	err = s.change(ctx, func(tx *gorm.DB) error {
		stored, err := readPage(tx, p.ID)
		if err != nil {
			return err
		}
		oldURL = urlOf(*stored)
		dest, err := readPage(tx, newParent.ID)
		if err != nil {
			return err
		}
		if stored.Path.IsAncestorOf(dest.Path) {
			return refusal.New("“%s” cannot be moved under “%s”, which is one of its own pages.", stored.Title, dest.Title)
		}
		path := dest.Path.ChildPath(stored.Path.Slug()) // p.Slug may be a draft's
		if path != stored.Path {
			if err := checkPathFree(tx, path, stored.ID); err != nil {
				return err
			}
			if err := checkDraftFits(tx, stored, dest); err != nil {
				return err
			}
		}
		last, err := nextSortOrder(tx, dest.Path)
		if err != nil {
			return err
		}
		if err := instead.Own(tx).Model(stored).UpdateColumns(map[string]any{"sort_order": last, "parent_id": dest.ID}).Error; err != nil {
			return err
		}
		if err := countChild(tx, parentPathOf(stored.Path), -1); err != nil {
			return err
		}
		if err := countChild(tx, dest.Path, 1); err != nil {
			return err
		}
		// Descendants keep their parents, so their types need no check.
		return visitorsSee(tx, rewriteSubtreePaths(tx, stored.Path, path, dest.Depth+1-stored.Depth))
	})
	if err != nil {
		return err
	}

	s.siteChanged(ctx)
	stored, err := s.GetPage(ctx, p.ID)
	if err != nil {
		return err
	}
	p.Path, p.Depth, p.ParentID, p.SortOrder = stored.Path, stored.Depth, stored.ParentID, stored.SortOrder
	if moved != nil {
		*moved.GetBasePage() = *stored
		s.reportMove(ctx, moved, oldURL)
	}
	return nil
}

// rewriteSubtreePaths replaces oldPrefix with newPrefix in the whole subtree and shifts
// the depths by depthDelta.
func rewriteSubtreePaths(tx *gorm.DB, oldPrefix, newPrefix Path, depthDelta int) error {
	from := len(oldPrefix) + 1 // substr counts from 1, so this is just past the prefix
	return subtreeWhere(rowsOfPages(tx), oldPrefix, true).Updates(map[string]any{
		"path":  gorm.Expr("? || substr(path, ?)", newPrefix, from),
		"depth": gorm.Expr("depth + ?", depthDelta),
	}).Error
}

// ReorderPage gives p the place newIndex among the pages with the same parent. The first is 0,
// and a number that is too large means the last. If behind is one of the others, p gets the place
// right behind that page instead.
func (s *Store) ReorderPage(ctx context.Context, p *BasePage, newIndex int, behind ...uint) error {
	err := s.change(ctx, func(tx *gorm.DB) error {
		stored, err := readPage(tx, p.ID)
		if err != nil {
			return err
		}
		others := childrenWhere(tx.Model(&BasePage{}), parentPathOf(stored.Path)).Where("id <> ?", p.ID).
			Select("id, ROW_NUMBER() OVER (ORDER BY sort_order, id) - 1 AS place")
		var count int
		if err := tx.Raw("SELECT COUNT(*) FROM (?) AS others", others).Scan(&count).Error; err != nil {
			return err
		}
		newIndex = min(max(newIndex, 0), count)
		if len(behind) > 0 {
			if err := tx.Raw("SELECT place + 1 FROM (?) AS others WHERE id IN ?", others, behind).Scan(&newIndex).Error; err != nil {
				return err
			}
		}
		// Numbered by the database, because a statement holds a limited number of values.
		err = tx.Exec(`UPDATE gotail_pages SET sort_order = place + CASE WHEN place >= ? THEN 1 ELSE 0 END
			FROM (?) AS others WHERE others.id = gotail_pages.id`, newIndex, others).Error
		if err != nil {
			return err
		}
		return visitorsSee(tx, instead.Own(tx).Model(stored).UpdateColumn("sort_order", newIndex).Error)
	})
	if err != nil {
		return err
	}
	p.SortOrder = newIndex
	s.siteChanged(ctx)
	return nil
}

// DeletePage puts the page and everything below it into the trash bin, or deletes it right away when
// Config.DisableTrash is set. Without cascade it refuses a page that has children.
func (s *Store) DeletePage(ctx context.Context, p *BasePage, cascade bool) error {
	var deleted []PageInterface // for the after_delete hooks
	var at gorm.DeletedAt
	err := s.change(ctx, func(tx *gorm.DB) error {
		stored, err := readPage(tx, p.ID)
		if err != nil {
			return err
		}
		if IsRoot(stored) {
			return refusal.New("The root page cannot be deleted.")
		}
		var pages []BasePage
		if err := subtreeWhere(tx, stored.Path, true).Order("path").Find(&pages).Error; err != nil {
			return err
		}
		if len(pages) > 1 && !cascade {
			return refusal.New("“%s” has pages below it. Delete those first, or take them along: db.Select(\"Children\").Delete(&page).", stored.Title)
		}
		// Thousands of whole pages take a lot of memory, and on most sites nobody listens to more than their titles.
		isWhole := func(p PageInterface) bool { return hooks.Wants(hooks.HookAfterDelete, p) }
		if deleted, err = materialize(ctx, tx, pages, isWhole); err != nil {
			return err
		}
		section := subtreeWhere(tx.Model(&BasePage{}).Select("id"), stored.Path, true)
		var sites []Site
		if err := tx.Where("root_page_id IN (?)", section).Limit(1).Find(&sites).Error; err != nil {
			return err
		}
		if len(sites) > 0 {
			return refusal.New("The site %s starts at this page or at one below it. Give the site another root page first.", sites[0].Hostname)
		}
		var above BasePage
		if err := lookup.First(tx.Where("path = ?", string(parentPathOf(stored.Path))), &above); err != nil {
			return err
		}
		if err := countChild(tx, above.Path, -1); err != nil {
			return err
		}
		if !s.hasTrash {
			return visitorsSee(tx, deleteForGood(ctx, tx, pages))
		}
		now := time.Now()
		entry := &trash.Entry{
			Kind: trash.Page, ObjectID: stored.ID, Title: stored.Title, Type: stored.ContentType, Below: len(pages) - 1, ParentID: above.ID,
			Live: slices.ContainsFunc(pages, func(p BasePage) bool { return p.Live }), DeletedAt: now.UTC(),
		}
		if err := errors.Join(trash.Put(ctx, tx, entry), deletePreviews(tx, section)); err != nil {
			return err
		}
		at = gorm.DeletedAt{Time: now, Valid: true}
		return visitorsSee(tx, relocate(tx, stored.Path, asidePath(stored.ID), at))
	})
	if err != nil {
		return err
	}

	p.DeletedAt = at
	s.siteChanged(ctx)
	ctx = sectionctx.With(s.hookContext(ctx), basesOf(deleted))
	for _, full := range deleted { // all of them before the first signal, because the search takes the whole step at once
		full.GetBasePage().DeletedAt = at
		s.stampURL(ctx, full.GetBasePage())
	}
	for _, full := range deleted {
		s.fire(ctx, hooks.HookAfterDelete, full)
	}
	return nil
}
