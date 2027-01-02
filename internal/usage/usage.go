// Package usage finds what shows a stored record: the pages, snippets, settings, files and accounts that refer to it. It
// looks into the content itself, so it also knows what the code of a project has written.
package usage

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"gotail.org/core/auth"
	"gotail.org/core/media"
	"gotail.org/core/page"
	"gotail.org/core/redirect"
	"gotail.org/core/richtext"
	"gotail.org/core/setting"
	"gotail.org/core/snippet"
	"gotail.org/core/streamfield"
	"gotail.org/internal/formfield"
	"gotail.org/internal/references"
	"gotail.org/internal/together"
)

// Use is one thing that shows the record.
type Use struct {
	Kind string // "page", "image", "document", "account", "redirect", or the table of a snippet or a setting
	ID   uint
	Row  any // what was read: a *page.BasePage for a page
	// IsDraft is set when only the unpublished changes of the page have it.
	IsDraft bool
}

// wanted is what is looked for. An image and a document also have a file, whose address somebody may have typed. An image has
// copies as well, whose addresses come along when somebody copies a passage from the site.
type wanted struct {
	kind  string
	ids   []uint
	files []string
	parts []string    // of these addresses, fewer than there are files
	paths []page.Path // of pages
}

// Of returns what misses these records once they are gone. Their kind is "image", "document", "page" or the table of a
// snippet, as in streamfield.ReferringBlock. What is in the trash bin does not count, and neither do the records
// themselves and the pages below them.
func Of(ctx context.Context, db *gorm.DB, kind string, ids ...uint) ([]Use, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	db = db.WithContext(ctx)
	w := wanted{kind: kind, ids: ids}
	var err error
	var copies, former []string
	switch kind {
	case "image":
		err = errors.Join(db.Table(media.ImageTable()).Where("id IN ?", ids).Pluck("file", &w.files).Error,
			db.Model(&media.StoredRendition{}).Where("image_id IN ?", ids).Pluck("file", &copies).Error)
	case "document":
		err = db.Table(media.DocumentTable()).Where("id IN ?", ids).Pluck("file", &w.files).Error
	case "page":
		err = db.Model(&page.BasePage{}).Where("id IN ?", ids).Pluck("path", &w.paths).Error
	}
	if err == nil && len(w.files) > 0 { // the addresses that they had before lead to them as well
		err = db.Model(&media.FormerFile{}).Where("kind = ? AND object_id IN ?", kind, ids).Pluck("file", &former).Error
		w.files = append(w.files, former...)
	}
	if err != nil {
		return nil, fmt.Errorf("usage: reading %s %v: %w", kind, ids, err)
	}
	w.parts = slices.Clone(w.files)
	for _, file := range copies {
		w.files = append(w.files, file)
		if name, _, _ := strings.Cut(file, "."); !slices.Contains(w.parts, name+".") { // the size comes behind the point
			w.parts = append(w.parts, name+".")
		}
	}
	var found []Use
	for _, c := range contents() {
		uses, err := c.search(db, w)
		if err != nil {
			return nil, fmt.Errorf("usage: looking into %T: %w", c.model, err)
		}
		found = append(found, uses...)
	}
	var drafts []uint
	if err := db.Table("gotail_page_drafts").Where(w.mentionedIn(db, "data", nil)).Order("page_id").Pluck("page_id", &drafts).Error; err != nil {
		return nil, fmt.Errorf("usage: looking into the drafts: %w", err)
	}
	for _, pageID := range drafts {
		if slices.ContainsFunc(found, func(u Use) bool { return u.Kind == "page" && u.ID == pageID }) {
			continue
		}
		draft, err := page.NewStore(db).GetDraft(ctx, pageID)
		if errors.Is(err, page.ErrNotFound) || errors.Is(err, page.ErrUnknownType) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("usage: reading the draft of page %d: %w", pageID, err)
		}
		if w.isIn(draft) {
			found = append(found, Use{Kind: "page", ID: pageID, Row: draft.GetBasePage(), IsDraft: true})
		}
	}
	return slices.DeleteFunc(found, w.takesAlong), nil
}

func (w wanted) takesAlong(use Use) bool {
	if w.has(use.Kind, use.ID) {
		return true
	}
	p, ok := use.Row.(*page.BasePage)
	return ok && slices.ContainsFunc(w.paths, func(above page.Path) bool { return above.IsAncestorOf(p.Path) })
}

// content is one type of the project, whose rows may refer to something.
type content struct {
	kind  string
	model any
	id    func(row any) uint
}

func contents() []content {
	var all []content
	for _, contentType := range page.AllPageTypes() {
		proto, _ := page.LookupPageType(contentType)
		all = append(all, content{"page", proto, func(row any) uint { return row.(page.PageInterface).GetBasePage().ID }})
	}
	for _, reg := range snippet.AllSnippets() {
		all = append(all, content{reg.Proto.TableName(), reg.New(), reg.ID})
	}
	for _, reg := range setting.AllSettings() {
		all = append(all, content{reg.Proto.TableName(), reg.New(), func(any) uint { return 1 }})
	}
	return append(all,
		content{"redirect", &redirect.Redirect{}, func(row any) uint { return row.(*redirect.Redirect).ID }},
		content{"image", media.NewImage(), func(row any) uint { return row.(media.ImageModel).Base().ID }},
		content{"document", media.NewDocument(), func(row any) uint { return row.(media.DocumentModel).Base().ID }},
		content{"account", auth.NewUser(), func(row any) uint { return row.(auth.UserModel).Base().ID }},
	)
}

func (c content) search(db *gorm.DB, w wanted) (found []Use, err error) {
	exact, rough, err := c.columns(db, w)
	if err != nil {
		return nil, err
	}
	seen := map[uint]bool{}
	read := func(db *gorm.DB, where []clause.Expression, isIn func(row any) bool) error {
		if len(where) == 0 {
			return nil
		}
		rows := reflect.New(reflect.SliceOf(reflect.TypeOf(c.model)))
		return db.Where(clause.Or(where...)).FindInBatches(rows.Interface(), 200, func(*gorm.DB, int) error {
			for i := range rows.Elem().Len() {
				row := rows.Elem().Index(i).Interface()
				use := Use{Kind: c.kind, ID: c.id(row), Row: row}
				if seen[use.ID] || !isIn(row) {
					continue
				}
				seen[use.ID] = true
				if p, ok := row.(page.PageInterface); ok {
					base := *p.GetBasePage() // without the content of the page, which may be long
					use.Row = &base
				}
				found = append(found, use)
			}
			return nil
		}).Error
	}
	light := db
	if c.kind == "page" { // thousands of stories may have one author
		light = db.Select("id", "path", "slug", "title", "content_type", "live")
	}
	if err := read(light, exact, func(any) bool { return true }); err != nil {
		return nil, err
	}
	return found, read(db, rough, w.isIn)
}

// columns are the places where the records can be: as the value of a column, or somewhere in its text.
func (c content) columns(db *gorm.DB, w wanted) (exact, rough []clause.Expression, err error) {
	stmt := &gorm.Statement{DB: db}
	if err := stmt.Parse(c.model); err != nil {
		return nil, nil, err
	}
	for _, f := range stmt.Schema.Fields {
		t := f.FieldType
		if t.Kind() == reflect.Pointer {
			t = t.Elem()
		}
		mayHold := holds(t, w.kind, true)
		switch {
		case f.DBName == "":
		case mayHold && references.TargetOf(t) != "", w.kind == "image" && c.kind == "page" && f.Name == "OGImageID":
			exact = append(exact, clause.Eq{Column: f.DBName, Value: w.ids}) // one of them
		case mayHold:
			rough = append(rough, w.mentionedIn(db, f.DBName, t))
		case len(w.files) > 0 && (t.Kind() == reflect.String || f.Serializer != nil || t.Implements(stream)):
			rough = append(rough, contains(f.DBName, w.parts...))
		}
	}
	return exact, rough, nil
}

// mentionedIn finds the numbers where the JSON of blocks and the HTML of rich text have those of references:
// `"image":12`, `[4,12]`, `["4","12"]` or `src="image:12"`. t is the type of the column. The answer is rough, isIn reads the content.
func (w wanted) mentionedIn(db *gorm.DB, column string, t reflect.Type) clause.Expression {
	if db.Name() == "postgres" { // many times faster than one LIKE after the other
		ids := strings.Trim(strings.ReplaceAll(fmt.Sprint(w.ids), " ", "|"), "[]")
		number := gorm.Expr("CAST(? AS text) ~ ?", clause.Column{Name: column}, "[:,[\"] ?("+ids+")([^0-9]|$)")
		if len(w.files) == 0 {
			return number
		}
		return clause.Or(number, contains(column, w.parts...))
	}
	before := []string{":", "[", ","}
	if t == reflect.TypeFor[richtext.RichText]() {
		before = before[:1]
	} else if t == nil || formfield.IsList(t) { // a draft has the columns of its page as texts
		before = append(before, `"`)
	}
	texts := slices.Clone(w.parts)
	for _, id := range w.ids {
		for _, b := range before {
			texts = append(texts, fmt.Sprint(b, id))
		}
	}
	return contains(column, texts...)
}

func contains(column string, texts ...string) clause.Expression {
	var where []clause.Expression
	for _, text := range texts {
		where = append(where, gorm.Expr("CAST(? AS text) LIKE ?", clause.Column{Name: column}, "%"+text+"%"))
	}
	return clause.Or(where...)
}

func (w wanted) has(kind string, id uint) bool { return kind == w.kind && slices.Contains(w.ids, id) }

func (w wanted) isIn(row any) (found bool) {
	if p, ok := row.(page.PageInterface); ok {
		shared := p.GetBasePage().OGImageID
		found = shared != nil && w.has("image", *shared)
	}
	v := reflect.ValueOf(row)
	if collect := collectorOf(v.Type()); collect != nil {
		collect(v, func(kind string, id uint) { found = found || w.has(kind, id) })
	}
	if !found && len(w.files) > 0 {
		text, err := json.Marshal(row)
		found = err == nil && slices.ContainsFunc(w.files, func(file string) bool { return bytes.Contains(text, []byte(file)) })
	}
	return found
}

var collectors sync.Map // reflect.Type -> together.Collect

func collectorOf(t reflect.Type) together.Collect {
	known, ok := collectors.Load(t)
	if !ok {
		known, _ = collectors.LoadOrStore(t, together.CollectorOf(t, reference))
	}
	return known.(together.Collect)
}

var stream = reflect.TypeFor[streamfield.DescribableSchema]()

// reference knows the types that refer to something by themselves.
func reference(t reflect.Type) together.Collect {
	switch {
	case references.TargetOf(t) != "":
		return func(v reflect.Value, add func(string, uint)) { add(kindOf(references.TargetOf(t)), uint(v.Uint())) }
	case t == reflect.TypeFor[richtext.RichText]():
		return func(v reflect.Value, add func(string, uint)) { richtext.References(v.String(), add) }
	case t.Kind() != reflect.Pointer && t.Implements(stream):
		return func(v reflect.Value, add func(string, uint)) {
			s := v.Interface().(streamfield.DescribableSchema)
			if known, ok := s.(streamfield.ReferringBlock); ok {
				known.References(add)
			}
			if stored, err := json.Marshal(s); err == nil {
				editedReferences(viewOf(s), stored, add)
			}
		}
	}
	return nil
}

func viewOf(s streamfield.DescribableSchema) streamfield.BlockView {
	v := streamfield.BlockView{Kind: "stream"}
	for _, b := range s.AllowedBlocks() {
		v.Allowed = append(v.Allowed, streamfield.DescribeBlock(b))
	}
	return v
}

func viewOfField(f streamfield.BlockField) streamfield.BlockView {
	f.Block.Kind = cmp.Or(f.Block.Kind, f.Kind)
	return f.Block
}

// editedReferences reads what the editors of the admin have stored. A project's own block may use them without being a
// streamfield.ReferringBlock.
func editedReferences(v streamfield.BlockView, stored json.RawMessage, add func(kind string, id uint)) {
	switch v.Kind {
	case "image_chooser", "document_chooser", "page_chooser":
		var id uint
		if json.Unmarshal(stored, &id) == nil {
			add(strings.TrimSuffix(v.Kind, "_chooser"), id)
		}
	case "snippet_chooser":
		var ref struct {
			Table string `json:"snippet_type"`
			ID    uint   `json:"snippet_id"`
		}
		if json.Unmarshal(stored, &ref) == nil {
			add(ref.Table, ref.ID)
		} else if json.Unmarshal(stored, &ref.ID) == nil && len(v.SnippetTypes) == 1 { // in a list
			add(v.SnippetTypes[0], ref.ID)
		}
	case "list":
		var list []json.RawMessage
		if v.Kind = v.Of; json.Unmarshal(stored, &list) == nil {
			for _, one := range list {
				editedReferences(v, one, add)
			}
		}
	case "rich_text", "raw_html":
		var text string
		if json.Unmarshal(stored, &text) == nil {
			richtext.References(text, add)
		}
	case "struct":
		var values map[string]json.RawMessage
		if json.Unmarshal(stored, &values) == nil {
			for _, f := range v.Fields {
				editedReferences(viewOfField(f), values[f.Name], add)
			}
		}
	case "stream":
		var list struct {
			Items []streamfield.TypedBlock `json:"items"`
		}
		if json.Unmarshal(stored, &list) == nil {
			for _, item := range list.Items {
				if i := slices.IndexFunc(v.Allowed, func(b streamfield.BlockView) bool { return b.Type == item.Type }); i >= 0 {
					editedReferences(v.Allowed[i], item.Value, add)
				}
			}
		}
	}
}

// kindOf names a table as blocks do.
func kindOf(table string) string {
	switch table {
	case media.ImageTable():
		return "image"
	case media.DocumentTable():
		return "document"
	case page.BasePage{}.TableName():
		return "page"
	}
	return table
}

// holds reports whether a value of type t can refer to such records. What a project's own block does without an editor of
// the admin is not known, and counts if own is set.
func holds(t reflect.Type, kind string, own bool) (found bool) {
	together.CollectorOf(t, func(t reflect.Type) together.Collect {
		switch table := references.TargetOf(t); {
		case table != "":
			found = found || kindOf(table) == kind
		case t == reflect.TypeFor[richtext.RichText]():
			found = found || takes(streamfield.BlockView{Kind: "rich_text"}, kind, own)
		case t.Kind() != reflect.Pointer && t.Implements(stream):
			found = found || takes(viewOf(reflect.Zero(t).Interface().(streamfield.DescribableSchema)), kind, own)
		}
		return nil
	})
	return found
}

func takes(v streamfield.BlockView, kind string, own bool) bool {
	if v.Kind == "list" {
		v.Kind = v.Of
	}
	switch v.Kind {
	case "image_chooser", "document_chooser", "page_chooser":
		return v.Kind == kind+"_chooser"
	case "rich_text", "raw_html":
		return kind == "image" || kind == "document" || kind == "page"
	case "snippet_chooser":
		return slices.Contains(v.SnippetTypes, kind)
	case "stream":
		return slices.ContainsFunc(v.Allowed, func(b streamfield.BlockView) bool { return takes(b, kind, own) })
	case "struct":
		return slices.ContainsFunc(v.Fields, func(f streamfield.BlockField) bool { return takes(viewOfField(f), kind, own) })
	}
	return own && v.Kind == "raw_json"
}

// HasPlaceFor reports whether a field or a block of any content takes an entry of this snippet table.
func HasPlaceFor(table string) bool {
	return slices.ContainsFunc(contents(), func(c content) bool {
		t := reflect.TypeOf(c.model).Elem()
		for i := range t.NumField() {
			if t.Field(i).IsExported() && holds(t.Field(i).Type, table, false) {
				return true
			}
		}
		return false
	})
}
