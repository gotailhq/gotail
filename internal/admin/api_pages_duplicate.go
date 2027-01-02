package admin

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"gorm.io/gorm"

	"gotail.org/core/page"
	"gotail.org/internal/formfield"
	"gotail.org/internal/slugs"
	"gotail.org/internal/unique"
)

func (s *Server) apiPageDuplicate(w http.ResponseWriter, r *http.Request) {
	_, obj, ok := s.loadPage(w, r)
	if !ok {
		return
	}
	if err := s.asSeen(r, obj)(obj); err != nil { // the copy would have something that nobody has seen
		s.saveError(w, r, err)
		return
	}
	made, err := s.duplicate(r.Context(), obj)
	if err != nil {
		s.saveError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, H{"id": made.ID, "title": made.Title})
}

// duplicate makes a copy of p. Somebody else may do so at the same moment, and be the first to have its name.
func (s *Server) duplicate(ctx context.Context, p page.PageInterface) (made *page.BasePage, err error) {
	for range 5 {
		if made, err = s.copyOf(ctx, p); !errors.Is(err, page.ErrSlugTaken) {
			break
		}
	}
	return made, err
}

// copyOf makes a draft right behind the page p, as if somebody had created a page of this type and had typed in again what the form of
// p shows. Only the canonical address stays empty: with that of p, search engines would never show the copy.
func (s *Server) copyOf(ctx context.Context, p page.PageInterface) (*page.BasePage, error) {
	was := p.GetBasePage()
	made, err := page.NewPageInstance(was.ContentType)
	if err != nil {
		return nil, err
	}
	base := made.GetBasePage()
	base.SEOFields = was.SEOFields
	base.CanonicalURL = ""
	if base.Title, base.Slug, err = s.nameOfCopy(ctx, was); err != nil {
		return nil, err
	}
	parent, err := s.Pages.GetPage(ctx, was.ParentID)
	if err != nil {
		return nil, err
	}
	fields, err := s.fieldsOfCopy(p)
	if err != nil {
		return nil, err
	}
	is := map[string]reflect.Value{}
	from, to := reflect.ValueOf(p).Elem(), reflect.ValueOf(made).Elem()
	for _, f := range fields {
		is[f.Name] = from.FieldByIndex(f.Index)
		if v := reflect.Indirect(is[f.Name]); v.IsValid() {
			if s, ok := v.Addr().Interface().(interface{ KeepKnown() }); ok {
				s.KeepKnown() // nobody sees the other blocks
			}
		}
		to.FieldByIndex(f.Index).Set(is[f.Name])
	}
	err = s.Pages.Also(func(tx *gorm.DB, stored page.PageInterface) error {
		if err := asInOriginal(ctx, tx, stored, fields, is); err != nil {
			return err
		}
		for _, f := range fields { // for the signals
			to.FieldByIndex(f.Index).Set(reflect.ValueOf(stored).Elem().FieldByIndex(f.Index))
		}
		if err := page.NewStore(tx).ReorderPage(ctx, stored.GetBasePage(), math.MaxInt, was.ID); err != nil {
			return err
		}
		return s.recordPageRevision(ctx, tx, stored, "Copied from “"+was.Title+"”")
	}).CreatePage(ctx, parent, made)
	return base, err
}

// fieldsOfCopy are the project's own fields that the form of p shows and the keys of its relations, but none that has to be unique.
func (s *Server) fieldsOfCopy(p page.PageInterface) ([]reflect.StructField, error) {
	alone := map[string]bool{}
	if own := page.AllExtrasModels()[p.ContentType()]; own != nil {
		var err error
		if alone, err = unique.Fields(s.DB, own); err != nil {
			return nil, err
		}
	}
	shown := map[string]bool{}
	for _, f := range pageFormFields(p) {
		shown[f.Name] = true
	}
	t := reflect.TypeOf(p).Elem()
	fields := slices.DeleteFunc(formfield.Of(t), func(f reflect.StructField) bool { return !shown[formfield.Name(f)] })
	fields = append(fields, formfield.HiddenKeys(t)...)
	return slices.DeleteFunc(fields, func(f reflect.StructField) bool { return alone[f.Name] }), nil
}

// asInOriginal writes what a new row does not take over: an empty value has become the default of its column, and a field may be
// one that GORM writes only in a row that is there already.
func asInOriginal(ctx context.Context, tx *gorm.DB, stored page.PageInterface, fields []reflect.StructField, is map[string]reflect.Value) error {
	row := page.AllExtrasModels()[stored.ContentType()]
	if row == nil {
		return nil
	}
	stmt := &gorm.Statement{DB: tx}
	if err := stmt.Parse(row); err != nil {
		return err
	}
	var columns []string
	for _, f := range fields {
		now, col := reflect.ValueOf(stored).Elem().FieldByIndex(f.Index), stmt.Schema.LookUpField(f.Name)
		isEmpty := is[f.Name].IsZero()
		if col == nil || now.IsZero() == isEmpty || !(isEmpty && col.HasDefaultValue || !isEmpty && !col.Creatable) { // or a signal has changed it
			continue
		}
		if err := col.Set(ctx, reflect.ValueOf(row).Elem(), is[f.Name].Interface()); err != nil {
			return err
		}
		now.Set(is[f.Name])
		columns = append(columns, col.DBName)
	}
	if len(columns) == 0 {
		return nil
	}
	return tx.Table(page.ExtrasTableName(stored.ContentType())).Where("base_id = ?", stored.GetBasePage().ID).Select(columns).UpdateColumns(row).Error
}

var (
	copyInTitle = regexp.MustCompile(`^(.+) \(copy(?: \d+)?\)$`)
	copyInSlug  = regexp.MustCompile(`-copy(-\d+)?$`)
)

// nameOfCopy is “X (copy)” for a page X, or “X (copy 2)” and so on, and the slug of that title. No other page beside it has that one, and
// no draft of one either.
func (s *Server) nameOfCopy(ctx context.Context, p *page.BasePage) (title, slug string, err error) {
	title = copyInTitle.ReplaceAllString(p.Title, "$1")
	stem := slugs.OfTitle(title)
	if stem == "" { // of a title in Chinese
		stem = copyInSlug.ReplaceAllString(p.Slug, "")
	}
	stem = strings.TrimRight(stem[:min(len(stem), 240)], "-") // a slug has 255 at most
	beside := func() *gorm.DB {
		return s.DB.WithContext(ctx).Model(&page.BasePage{}).Where("parent_id = ?", p.ParentID)
	}
	var taken, inDrafts []string
	err = errors.Join(
		beside().Where("slug LIKE ?", stem+"-copy%").Pluck("slug", &taken).Error,
		s.DB.WithContext(ctx).Table("gotail_page_drafts").Where("slug LIKE ? AND page_id IN (?)", stem+"-copy%", beside().Select("id")).Pluck("slug", &inDrafts).Error,
	)
	end := "copy"
	for n := 2; slices.Contains(taken, stem+"-"+slugs.Of(end)) || slices.Contains(inDrafts, stem+"-"+slugs.Of(end)); n++ {
		end = fmt.Sprint("copy ", n)
	}
	return title + " (" + end + ")", stem + "-" + slugs.Of(end), err
}
