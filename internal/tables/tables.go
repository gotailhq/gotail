// Package tables knows which tables GoTail has, and which its project may not use.
package tables

import (
	"errors"
	"fmt"
	"reflect"

	"gorm.io/gorm"

	"gotail.org/core/audit"
	"gotail.org/core/auth"
	"gotail.org/core/media"
	"gotail.org/core/page"
	"gotail.org/core/redirect"
	"gotail.org/core/search"
	"gotail.org/core/setting"
	"gotail.org/core/snippet"
	"gotail.org/core/versioning"
	"gotail.org/internal/migrate"
	"gotail.org/internal/references"
	"gotail.org/internal/rename"
	"gotail.org/internal/trash"
)

// Own are the tables of GoTail itself.
func Own() []string {
	return []string{
		"gotail_audit_log", "gotail_changes", "gotail_content_index", "gotail_former_files", "gotail_pages", "gotail_page_drafts", "gotail_page_previews",
		"gotail_page_reviews", "gotail_page_schedules", "gotail_redirects", "gotail_references",
		"gotail_renditions", "gotail_revisions", "gotail_role_permissions", "gotail_role_seed_state", "gotail_roles", "gotail_sessions",
		"gotail_sites", "gotail_trash", media.ImageTable(), media.DocumentTable(), auth.UserTable(),
	}
}

// Of returns the table that a field of type t refers to, or "".
func Of(t reflect.Type) string {
	if t.Kind() != reflect.Uint {
		return ""
	}
	switch ref := reflect.Zero(t).Interface().(type) {
	case media.ImageRef:
		return media.ImageTable()
	case media.DocumentRef:
		return media.DocumentTable()
	case interface{ SnippetTable() string }:
		return ref.SnippetTable()
	case interface{ PageTypes() []string }:
		return page.BasePage{}.TableName()
	}
	return ""
}

// Lists are the lists of everything that editors can work with.
func Lists(db *gorm.DB) (all []*references.Lists, err error) {
	add := func(model any, table, owner string) {
		l, failed := references.ListsOf(db, model, table, owner)
		if err = errors.Join(err, failed); l != nil {
			all = append(all, l)
		}
	}
	for contentType, model := range page.AllExtrasModels() {
		add(model, page.ExtrasTableName(contentType), page.BasePage{}.TableName())
	}
	for _, reg := range snippet.AllSnippets() {
		add(reg.New(), "", "")
	}
	for _, reg := range setting.AllSettings() {
		add(reg.New(), "", "")
	}
	for _, model := range replaceable() {
		add(model, "", "")
	}
	return all, err
}

// Check refuses a table that two kinds of content would share.
func Check() error {
	owners := map[string]string{}
	for _, table := range Own() {
		owners[table] = "gotail itself"
	}
	for _, reg := range snippet.AllSnippets() {
		if err := claim(owners, reg.Proto.TableName(), fmt.Sprintf("the snippet %T", reg.Proto)); err != nil {
			return err
		}
	}
	for _, reg := range setting.AllSettings() {
		if err := claim(owners, reg.Proto.TableName(), fmt.Sprintf("the setting %T", reg.Proto)); err != nil {
			return err
		}
	}
	for contentType := range page.AllExtrasModels() {
		if err := claim(owners, page.ExtrasTableName(contentType), "the page type "+contentType); err != nil {
			return err
		}
	}
	return nil
}

func claim(owners map[string]string, table, owner string) error {
	if other, taken := owners[table]; taken {
		return fmt.Errorf("the table %q is used by %s and by %s: rename one of them", table, other, owner)
	}
	owners[table] = owner
	return nil
}

// Changed changes the fields of a snippet, or of whatever else has a table of its own, in its old versions.
func Changed(db *gorm.DB, c migrate.Changes) error {
	return rename.InVersions(db, search.SnippetKey(c.Table), c)
}

// Migrate brings the tables of GoTail itself up to date.
func Migrate(db *gorm.DB) error {
	if trash.IsOlder(db) {
		return errors.New("this database is from GoTail v0.1.3 or older: start your site once with v0.1.4 (go get gotail.org@v0.1.4), and then with this version")
	}
	models := []any{&versioning.Revision{}, &search.ContentIndex{}, &references.Reference{}}
	for _, m := range replaceable() {
		if !db.Migrator().HasTable(m) {
			models = append(models, m)
		}
	}
	if err := migrateAll(db, models); err != nil {
		return err
	}
	for _, tables := range []func(*gorm.DB) error{media.Migrate, page.Migrate, trash.Migrate, audit.Migrate, redirect.Migrate, auth.Migrate} {
		if err := tables(db); err != nil {
			return err
		}
	}
	return nil
}

// replaceable are the models for which a project can have its own.
func replaceable() []any {
	return []any{media.ImagePrototype(), media.DocumentPrototype(), auth.UserPrototype()}
}

// MigrateReplaceable brings their tables up to date. They belong to the other types of the project: when one of all these cannot
// change, none does, and the version of the project from before finds everything as it was.
func MigrateReplaceable(db *gorm.DB) error { return migrateAll(db, replaceable()) }

func migrateAll(db *gorm.DB, models []any) error {
	for _, m := range models {
		if err := migrate.Model(db, m, Changed); err != nil {
			return fmt.Errorf("migrating %T: %w", m, err)
		}
	}
	return nil
}
