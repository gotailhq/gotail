package page

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"gorm.io/gorm"

	"gotail.org/internal/migrate"
	"gotail.org/internal/rename"
	"gotail.org/internal/trash"
)

// changeStored changes the fields of a page type in drafts, previews, old versions and the trash bin.
func changeStored(db *gorm.DB, contentType string, c migrate.Changes) error {
	ofType := db.Model(&BasePage{}).Select("id").Where("content_type = ?", contentType)
	for _, table := range []struct{ name, key string }{{(pageDraft{}).TableName(), "page_id"}, {(preview{}).TableName(), "token"}} {
		var rows []struct{ Key, Data string }
		found := db.Table(table.name).Select("CAST("+table.key+" AS text) AS key", "data").Where("page_id IN (?)", ofType)
		if err := found.Where(rename.MayHave(db, "data", c)).Find(&rows).Error; err != nil {
			return err
		}
		for _, row := range rows {
			data, err := changeInContent(row.Data, c)
			if err != nil {
				return fmt.Errorf("page: changing fields in %s, %s: %w", table.name, row.Key, err)
			}
			if err := db.Table(table.name).Where("CAST("+table.key+" AS text) = ?", row.Key).UpdateColumn("data", data).Error; err != nil {
				return err
			}
		}
	}
	return rename.Stored(db, contentType, c, func(e *trash.Entry) error {
		at := slices.IndexFunc(e.Data, func(t trash.Table) bool { return t.Name == (pageDraft{}).TableName() })
		if at < 0 {
			return nil
		}
		pages := e.Data[0] // they come first, see takeSection
		if e.Kind == trash.Rest {
			section, err := trash.Find(db, e.ObjectID)
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil // an older version has deleted it for good, and does not know the rest
			}
			if err != nil {
				return err
			}
			pages = section.Data[0]
		}
		types := map[uint]string{}
		for i := range pages.Rows {
			types[pages.ID(i, "id")] = pages.Text(i, "content_type")
		}
		drafts := e.Data[at]
		for i := range drafts.Rows {
			if types[drafts.ID(i, "page_id")] != contentType {
				continue
			}
			data, err := changeInContent(drafts.Text(i, "data"), c)
			if err != nil {
				return err
			}
			if err := drafts.Set(i, "data", data); err != nil {
				return err
			}
		}
		return nil
	})
}

func changeInContent(data string, c migrate.Changes) (string, error) {
	var content pageContent
	if err := json.Unmarshal([]byte(data), &content); err != nil {
		return "", err
	}
	rename.Columns(content.Fields, c)
	now, err := json.Marshal(content)
	return string(now), err
}
