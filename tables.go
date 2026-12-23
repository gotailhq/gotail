package gotail

import (
	"fmt"

	"github.com/gotailhq/gotail/core/auth"
	"github.com/gotailhq/gotail/core/media"
	"github.com/gotailhq/gotail/core/page"
	"github.com/gotailhq/gotail/core/setting"
	"github.com/gotailhq/gotail/core/snippet"
)

func ownTables() []string {
	return []string{
		"audit_log", "content_index", "pages", "pages_drafts", "page_reviews", "redirects", "renditions", "revisions", "role_permissions",
		"role_seed_state", "roles", "sessions", "sites", media.ImageTable(), media.DocumentTable(), auth.UserTable(),
	}
}

// checkTables refuses a table that two kinds of content would share.
func checkTables() error {
	owners := map[string]string{}
	for _, table := range ownTables() {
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
