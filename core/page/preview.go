package page

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"gotail.org/internal/logs"
	"gotail.org/internal/together"
)

// PreviewLife is how long the link to a preview works after the last edit, or after it was
// given away.
const PreviewLife = 24 * time.Hour

// preview is a page as one account has it in its form, saved or not. The token is all that
// somebody needs to look at it.
type preview struct {
	Token     string    `gorm:"primaryKey;size:36"`
	PageID    uint      `gorm:"not null;uniqueIndex:idx_gotail_page_previews_account"`
	AccountID uint      `gorm:"not null;uniqueIndex:idx_gotail_page_previews_account"`
	Data      string    `gorm:"type:text;not null"`
	ChangedAt time.Time `gorm:"not null"` // in UTC, because SQLite compares it as a text
}

func (preview) TableName() string { return "gotail_page_previews" }

// KeepPreview stores p as it is for the account by, without saving the page, and returns the
// token of the link to it. The link stays the same until it ends: when the page is published
// or deleted, or PreviewLife after the last call that changed something. Then comes another
// one. share is for a link that is given away now: it gets its whole life.
func (s *Store) KeepPreview(ctx context.Context, p PageInterface, by uint, share bool) (token string, err error) {
	data, err := s.previewData(ctx, p)
	if err != nil {
		return "", err
	}
	added := uuid.NewString()
	row := preview{Token: added, PageID: p.GetBasePage().ID, AccountID: by, Data: data, ChangedAt: time.Now().UTC()}
	ended := row.ChangedAt.Add(-PreviewLife)
	changedAt := gorm.Expr("excluded.changed_at")
	if !share {
		changedAt = gorm.Expr("CASE WHEN gotail_page_previews.changed_at > ? AND gotail_page_previews.data = excluded.data THEN gotail_page_previews.changed_at ELSE excluded.changed_at END", ended)
	}
	err = s.db.WithContext(ctx).Clauses(
		clause.OnConflict{
			Columns: []clause.Column{{Name: "page_id"}, {Name: "account_id"}},
			DoUpdates: clause.Assignments(map[string]any{
				"token":      gorm.Expr("CASE WHEN gotail_page_previews.changed_at <= ? THEN excluded.token ELSE gotail_page_previews.token END", ended),
				"data":       gorm.Expr("excluded.data"),
				"changed_at": changedAt,
			}),
		},
		clause.Returning{Columns: []clause.Column{{Name: "token"}}},
	).Create(&row).Error
	if err != nil {
		return "", fmt.Errorf("page: keeping the preview of page %d: %w", row.PageID, err)
	}
	if row.Token == added {
		s.clearPreviews(ctx, ended)
	}
	return row.Token, nil
}

// UpdatePreview is KeepPreview for what an account has saved, when it has a link already.
func (s *Store) UpdatePreview(ctx context.Context, p PageInterface, by uint) error {
	data, err := s.previewData(ctx, p)
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	return s.db.WithContext(ctx).Model(&preview{}).
		Where("page_id = ? AND account_id = ? AND changed_at > ?", p.GetBasePage().ID, by, now.Add(-PreviewLife)).
		Updates(map[string]any{"data": data, "changed_at": now}).Error
}

// EndPreviews ends the links that an account has: to these pages, or without any to all.
func (s *Store) EndPreviews(ctx context.Context, by uint, pages ...uint) error {
	q := s.db.WithContext(ctx).Where("account_id = ?", by)
	if len(pages) > 0 {
		q = q.Where("page_id IN ?", pages)
	}
	return q.Delete(&preview{}).Error
}

func (s *Store) previewData(ctx context.Context, p PageInterface) (string, error) {
	content, err := contentOf(ctx, s.db.WithContext(ctx), p)
	if err != nil {
		return "", err
	}
	data, err := json.Marshal(content)
	return string(data), err
}

// clearPreviews deletes some that have ended. One by one, so that it never holds a row that a
// publishing waits for while it waits for another one itself.
func (s *Store) clearPreviews(ctx context.Context, ended time.Time) {
	db := s.db.WithContext(ctx)
	var tokens []string
	err := db.Model(&preview{}).Where("changed_at <= ?", ended).Limit(20).Pluck("token", &tokens).Error
	for _, token := range tokens {
		if err == nil {
			err = db.Where("token = ? AND changed_at <= ?", token, ended).Delete(&preview{}).Error
		}
	}
	if err != nil {
		logs.Default().Error("gotail page: clearing away previews", "error", err)
	}
}

func deletePreviews(tx *gorm.DB, ids any) error {
	return tx.Where("page_id IN (?)", ids).Delete(&preview{}).Error
}

// openPreview finds what is kept for a link, or gives ErrNotFound when it has ended.
func openPreview(db *gorm.DB, token string) (*preview, error) {
	if uuid.Validate(token) != nil {
		return nil, ErrNotFound
	}
	var found []preview
	if err := db.Where("token = ?", token).Limit(1).Find(&found).Error; err != nil {
		return nil, fmt.Errorf("page: reading a preview: %w", err)
	}
	if len(found) == 0 || time.Since(found[0].ChangedAt) >= PreviewLife {
		return nil, ErrNotFound
	}
	return &found[0], nil
}

// GetPreview loads the page that a link shows. A link that has ended, or that names another
// type than the page has, gives ErrNotFound.
func (s *Store) GetPreview(ctx context.Context, contentType, token string) (PageInterface, error) {
	db := s.db.WithContext(ctx)
	kept, err := openPreview(db, token)
	if err != nil {
		return nil, err
	}
	base, err := s.GetPage(ctx, kept.PageID)
	if err != nil {
		return nil, err
	}
	if base.ContentType != contentType {
		return nil, ErrNotFound
	}
	return withContent(ctx, db, base, kept.Data)
}

// Preview is GetPreview for a query of your own on a page type:
//
//	err := db.Scopes(page.Preview(token)).First(&story).Error
//
// It finds nothing when the link has ended, or when it is about a page of another type. What
// is loaded along with Preload is as it is saved.
func Preview(token string) func(db *gorm.DB) *gorm.DB {
	return func(db *gorm.DB) *gorm.DB {
		if err := canPreview(db); err != nil {
			_ = db.AddError(err)
			return db
		}
		kept, err := openPreview(db.Session(&gorm.Session{NewDB: true}), token)
		if errors.Is(err, ErrNotFound) {
			return db.Where("1 = 0")
		}
		if err != nil {
			_ = db.AddError(err)
			return db
		}
		id := clause.Column{Table: clause.CurrentTable, Name: "id"}
		return db.Where(clause.Eq{Column: id, Value: kept.PageID}).Set(keptContent, kept)
	}
}

// keptContent is a setting of a query: the *preview that typeReader puts into its page. The
// queries of Preload have it too.
const keptContent = "gotail:preview"

var errNoPageType = errors.New("page: Preview needs a registered page type to read into, with all its fields: First, Take or Find")

// canPreview refuses a query that would get what is saved, and not what a preview has.
func canPreview(db *gorm.DB) error {
	if db.Plugins[typeReader{}.Name()] == nil {
		return errors.New("page: Preview needs the database that gotail.New got")
	}
	stmt := &gorm.Statement{DB: db}
	model := db.Statement.Model
	if model == nil {
		model = db.Statement.Dest
	}
	if stmt.Parse(model) != nil {
		return errNoPageType
	}
	contentType, _ := pageTypeOf(stmt.Schema)
	proto, ok := LookupPageType(contentType)
	if !ok || reflect.TypeOf(proto).Elem() != stmt.Schema.ModelType {
		return errNoPageType
	}
	what, _ := db.Statement.Clauses["SELECT"].Expression.(clause.Expr)
	if _, isNumber := db.Statement.Dest.(*int64); !isNumber || !strings.HasPrefix(strings.ToLower(what.SQL), "count(") {
		into := reflect.TypeOf(db.Statement.Dest)
		for into != nil && slices.Contains([]reflect.Kind{reflect.Pointer, reflect.Slice, reflect.Array}, into.Kind()) {
			into = into.Elem()
		}
		if into != stmt.Schema.ModelType {
			return errNoPageType
		}
	}
	for _, join := range db.Statement.Joins {
		first, _, _ := strings.Cut(join.Name, ".")
		if stmt.Schema.Relationships.Relations[first] != nil {
			return fmt.Errorf("page: Joins(%[1]q) reads what belongs to the saved page: use Preload(%[1]q)", join.Name)
		}
	}
	return nil
}

// The end of a link to a preview is ?content_type=models.Story&token=….
const (
	previewType  = "content_type"
	previewToken = "token"
)

// PreviewLink puts the type and the token of a preview into an address.
func PreviewLink(to url.URL, contentType, token string) string {
	query := to.Query()
	query.Set(previewType, contentType)
	query.Set(previewToken, token)
	to.RawQuery = query.Encode()
	return to.String()
}

// PreviewAsked takes them out again. ok is false for any other address.
func PreviewAsked(from *url.URL) (contentType, token string, ok bool) {
	if from.RawQuery == "" {
		return "", "", false
	}
	query := from.Query()
	contentType, token = query.Get(previewType), query.Get(previewToken)
	return contentType, token, contentType != "" && token != ""
}

type previewing struct{} // the key of a context that belongs to a preview

type previewOf struct{ page PageInterface } // what is there

// InPreview is ctx for p, which somebody only looks at while it is edited, or for whatever goes
// with it when p is nil.
func InPreview(ctx context.Context, p PageInterface) context.Context {
	return context.WithValue(ctx, previewing{}, previewOf{p})
}

// previewAt is the page that ctx is a preview of, if that is the one at path: its template may ask
// for it again, as {{.Home.Imprint}} does on the front page.
func previewAt(ctx context.Context, path Path) PageInterface {
	if ctx == nil {
		return nil
	}
	shown, _ := ctx.Value(previewing{}).(previewOf)
	if shown.page == nil || shown.page.GetBasePage().Path != path {
		return nil
	}
	own := reflect.New(reflect.TypeOf(shown.page).Elem())
	together.Copy(own.Elem(), reflect.ValueOf(shown.page).Elem())
	p := own.Interface().(PageInterface)
	showOn(ctx, []PageInterface{p})
	return p
}

func IsPreview(ctx context.Context) bool { return ctx.Value(previewing{}) != nil }

// IsPreview is for what only real visitors should get: {{if not .IsPreview}}…{{end}}.
func (p BasePage) IsPreview() bool { return p.ctx != nil && IsPreview(p.ctx) }
