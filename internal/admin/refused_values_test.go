package admin_test

import (
	"bytes"
	"fmt"
	"log"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"

	"gotail.org/core/auth"
	"gotail.org/core/media"
	"gotail.org/core/page"
	"gotail.org/core/richtext"
	"gotail.org/core/snippet"
)

type book struct {
	gorm.Model
	ISBN   string             `json:"isbn" label:"ISBN" gorm:"uniqueIndex"`
	Code   *string            `json:"code" gorm:"unique"`
	Shelf  string             `json:"shelf" gorm:"uniqueIndex:idx_test_books_place"`
	Place  int                `json:"place" gorm:"uniqueIndex:idx_test_books_place"`
	Alias  *string            `json:"alias" gorm:"uniqueIndex:,where:deleted_at IS NULL"`
	Motto  *string            `json:"motto" gorm:"uniqueIndex:,expression:lower(motto)"`
	Price  float64            `json:"price" gorm:"type:decimal(8,2)"`
	Weight float32            `json:"weight" gorm:"precision:4;scale:1"`
	Year   int                `json:"year" gorm:"type:smallint"`
	Seats  uint               `json:"seats" gorm:"size:16"`
	Sold   int                `json:"sold" gorm:"type:integer not null"`
	Extra  *string            `json:"extra" gorm:"type:jsonb"`
	Grade  *int               `json:"grade" gorm:"not null;default:1;check:grade > 0"`
	Blurb  *string            `json:"blurb" gorm:"type:text;size:20"`
	Notice *string            `json:"notice" gorm:"type:text default '';size:20"`
	Review *richtext.RichText `json:"review" gorm:"type:text;size:20"`
}

func (book) TableName() string                { return "test_books" }
func (book) DisplayName() string              { return "Books" }
func (book) ListFields() []string             { return []string{"ISBN"} }
func (book) SearchFields() []string           { return nil }
func (book) EditFields() []snippet.FieldGroup { return nil }
func (book) Meta() snippet.SnippetMeta        { return snippet.SnippetMeta{} }
func (book) Defaults() map[string]any         { return nil }

type productPage struct {
	page.BasePage
	SKU *string `json:"sku" label:"SKU" gorm:"uniqueIndex"`
}

func (productPage) ContentType() string          { return "test.ProductPage" }
func (productPage) AllowedParentTypes() []string { return nil }
func (productPage) AllowedChildTypes() []string  { return nil }
func (productPage) TemplatePath() string         { return "" }

type order struct {
	ID         uint
	CustomerID uint
	Customer   auth.User
	PhotoID    uint
	Photo      media.Image
	AuthorID   uint
	Author     author
}

func TestRefusedValuesNameTheirField(t *testing.T) {
	env := newEnv(t)
	send := func(method, path string, changes ...string) (int, string, []any) {
		n := len(changes)
		values := map[string]string{"isbn": fmt.Sprint(method, path, changes), "shelf": fmt.Sprint(changes), "place": "1", "grade": "1"}
		for i := 0; i < n; i += 2 {
			values[changes[i]] = changes[i+1]
		}
		w, out := doJSON(t, env, method, "/admin/api/snippets/test_books"+path, env.admin, values)
		fields, _ := out["fields"].([]any)
		return w.Code, fmt.Sprint(out["error"]), fields
	}
	if code, text, _ := send("POST", "", "isbn", "111", "code", "a", "shelf", "north", "alias", "Red", "motto", "Read"); code != http.StatusCreated {
		t.Fatalf("the first book: %d %s", code, text)
	}
	for range 2 {
		if code, text, _ := send("PUT", "/1", "isbn", "111", "code", "a", "shelf", "north", "alias", "Red", "motto", "Read"); code != http.StatusOK {
			t.Fatalf("saving the same book again: %d %s", code, text)
		}
	}
	if code, text, _ := send("POST", "", "isbn", "gone", "code", "b", "alias", "Blue"); code != http.StatusCreated {
		t.Fatal(code, text)
	}
	if err := env.db.Delete(&book{}, 2).Error; err != nil { // the model has a DeletedAt
		t.Fatal(err)
	}

	for _, c := range []struct {
		field, value string
		status       int
		says         string
	}{
		{"isbn", "111", 409, "ISBN is already taken by another entry."},
		{"isbn", "gone", 409, "ISBN is already taken by a deleted entry."},
		{"code", "a", 409, "Code is already taken by another entry."},
		{"code", "", 201, ""},
		{"shelf", "north", 409, "The combination of Shelf and Place is already taken by another entry."},
		{"alias", "Red", 409, "Alias is already taken by another entry."},
		{"alias", "Blue", 201, ""},
		{"alias", "", 201, ""},
		{"price", "999999.99", 201, ""},
		{"price", "1000000", 400, "Price must be at most 999999.99."},
		{"price", "-1000000", 400, "Price must be at least -999999.99."},
		{"price", "9.999", 400, "Price must be rounded to 0.01."},
		{"price", "0.1", 201, ""},
		{"weight", "999.9", 201, ""},
		{"weight", "1000", 400, "Weight must be at most 999.9."},
		{"year", "-32768", 201, ""},
		{"year", "40000", 400, "Year must be at most 32767."},
		{"seats", "65535", 201, ""},
		{"seats", "65536", 400, "Seats must be at most 65535."},
		{"sold", "3000000000", 400, "Sold must be at most 2147483647."},
		{"extra", `{"a":1}`, 201, ""},
		{"extra", "", 201, ""},
		{"extra", "a: 1", 400, "Extra must be JSON."},
		{"grade", "", 400, "Grade is required."},
		{"blurb", "Twenty letters, öäü.", 201, ""},
		{"blurb", "Twenty-one letters...", 400, "Blurb must be at most 20 characters."},
		{"notice", "Twenty-one letters...", 400, "Notice must be at most 20 characters."},
		{"review", "<p><strong>Good</strong></p>", 201, ""},
	} {
		code, text, fields := send("POST", "", c.field, c.value)
		if code != c.status || c.says != "" && (text != c.says || !slices.Equal(fields, []any{c.field})) {
			t.Errorf("%s %q: %d %s %v, want %d %s", c.field, c.value, code, text, fields, c.status, c.says)
		}
	}
	if code, text, _ := send("POST", "", "motto", "READ"); code != http.StatusConflict || text != "One of these values is already taken." {
		t.Errorf("a value that only the database knows to be taken: %d %s", code, text)
	}
	if code, text, _ := send("POST", "", "grade", "0"); code != http.StatusBadRequest || text != "One of these values is not allowed." {
		t.Errorf("a value against a rule of the database: %d %s", code, text)
	}
}

func TestTakenValueOfAPage(t *testing.T) {
	env := newEnv(t)
	home := homePageID(t, env)
	var paths []string
	for _, slug := range []string{"one", "two"} {
		w, out := doJSON(t, env, "POST", "/admin/api/pages", env.admin, map[string]string{"parent": fmt.Sprint(home), "content_type": "test.ProductPage", "title": slug, "slug": slug})
		if w.Code != http.StatusCreated {
			t.Fatal(w.Code, w.Body)
		}
		paths = append(paths, fmt.Sprintf("/admin/api/pages/%v", out["id"]))
	}
	for i, path := range paths {
		if w := doRaw(t, env, "POST", path+"/publish", env.admin); w.Code != http.StatusOK {
			t.Fatal(w.Code, w.Body)
		}
		if w, _ := doJSON(t, env, "PUT", path, env.admin, map[string]string{"sku": "A1"}); w.Code != http.StatusOK {
			t.Fatalf("draft %d, while no page has the SKU: %d %s", i, w.Code, w.Body)
		}
	}
	if w := doRaw(t, env, "POST", paths[0]+"/publish", env.admin); w.Code != http.StatusOK {
		t.Fatal(w.Code, w.Body)
	}
	const says = "SKU is already taken by another page."
	for name, try := range map[string]func() (int, map[string]any){
		"publishing": func() (int, map[string]any) {
			w, out := doJSON(t, env, "POST", paths[1]+"/publish", env.admin, map[string]string{})
			return w.Code, out
		},
		"saving a draft": func() (int, map[string]any) {
			w, out := doJSON(t, env, "PUT", paths[1], env.admin, map[string]string{"sku": "A1", "title": "New"})
			return w.Code, out
		},
	} {
		if code, out := try(); code != http.StatusConflict || out["error"] != says || !slices.Equal(out["fields"].([]any), []any{"sku"}) {
			t.Errorf("%s: %d %v", name, code, out)
		}
	}
}

func TestTakenEmailStaysOutOfTheLog(t *testing.T) {
	env := newEnv(t)
	var out bytes.Buffer
	env.db.Config.Logger = logger.New(log.New(&out, "", 0), logger.Config{LogLevel: logger.Error})
	w, answer := doJSON(t, env, "POST", "/admin/api/users", env.admin, map[string]string{"email": "Editor@test.dev", "password": "a long password"})
	if w.Code != http.StatusConflict || answer["error"] != "Email is already taken by another account." {
		t.Errorf("%d %v", w.Code, answer)
	}
	if out.Len() > 0 {
		t.Errorf("the log says %s", &out)
	}
}

func TestDeletingWhatIsStillInUse(t *testing.T) {
	env := newEnv(t)
	if env.db.Dialector.Name() != "postgres" {
		t.Skip("SQLite does not check foreign keys unless it is told to")
	}
	if err := env.db.AutoMigrate(&order{}); err != nil {
		t.Fatal(err)
	}
	editor := account(t, env, "editor@test.dev").ID
	photo, ada := media.Image{Title: "Photo", File: "a.png"}, author{Name: "Ada"}
	env.db.Create(&photo)
	env.db.Create(&ada)
	if err := env.db.Omit(clause.Associations).Create(&order{CustomerID: editor, PhotoID: photo.ID, AuthorID: ada.ID}).Error; err != nil {
		t.Fatal(err)
	}
	w, out := doJSON(t, env, "DELETE", fmt.Sprintf("/admin/api/users/%d", editor), env.admin, nil)
	if w.Code != http.StatusConflict || !strings.Contains(fmt.Sprint(out["error"]), "still uses this") {
		t.Errorf("deleting the account: %d %v", w.Code, out["error"])
	}
	// An image stays in its table until it is gone for good, and so does an entry with a DeletedAt.
	for path, title := range map[string]string{fmt.Sprintf("media/%d", photo.ID): "Photo", fmt.Sprintf("snippets/test_authors/%d", ada.ID): "Ada"} {
		entry := throwAway(t, env, env.admin, path)
		w, out := doJSON(t, env, "DELETE", entry, env.admin, nil)
		if w.Code != http.StatusConflict || out["error"] != "“"+title+"” stays in the trash bin, because something else still uses it." {
			t.Errorf("%s: %d %v", title, w.Code, out)
		}
	}
}

// The admin moves the keyboard to the field, and a screen reader hears the reason there.
func TestARefusalNamesItsField(t *testing.T) {
	env := newEnv(t)
	path := fmt.Sprintf("/admin/api/pages/%d", homePageID(t, env))
	for _, c := range []struct {
		method, path string
		body         map[string]string
		says         string
		fields       []any
	}{
		{"PUT", path, map[string]string{"title": " ", "slug": "home"}, "Title is required.", []any{"title"}},
		{"PUT", path, map[string]string{"title": "Home", "slug": ""}, "Slug is required.", []any{"slug"}},
		{"PUT", path, map[string]string{"title": "", "slug": ""}, "Title and slug are required.", []any{"title", "slug"}},
		{"POST", "/admin/api/users", map[string]string{"email": "nobody", "password": "long-enough"}, "Enter an email address such as ada@example.com.", []any{"email"}},
		{"POST", "/admin/api/users", map[string]string{"email": "new@example.com", "password": "short"}, "The password must have at least 8 characters.", []any{"password"}},
		{"POST", "/admin/api/sites", map[string]string{"hostname": "https://example.com"}, "Hostname must be a name such as example.com, without https:// or a path.", []any{"hostname"}},
		{"POST", "/admin/api/sites", map[string]string{"hostname": "example.com"}, "Root page is required.", []any{"root_page"}},
		{"POST", "/admin/api/redirects", map[string]string{"site": "1", "old_path": "/", "url": "/new"}, "The old path has to be below the front page, such as /about-us.", []any{"old_path"}},
		{"POST", "/admin/api/redirects", map[string]string{"site": "1", "old_path": "/old"}, "Choose the page or enter the URL to send visitors to.", []any{"page"}},
	} {
		if _, out := doJSON(t, env, c.method, c.path, env.admin, c.body); out["error"] != c.says || !reflect.DeepEqual(out["fields"], c.fields) {
			t.Errorf("%s %v: %v %v, want %s %v", c.path, c.body, out["error"], out["fields"], c.says, c.fields)
		}
	}
}
