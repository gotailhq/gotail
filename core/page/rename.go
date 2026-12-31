package page

import (
	"encoding/json"
	"fmt"

	"gorm.io/gorm"

	"gotail.org/internal/migrate"
	"gotail.org/internal/rename"
)

// changeStored changes the fields of a page type in drafts, previews and old versions.
func changeStored(db *gorm.DB, contentType string, c migrate.Changes) error {
	ofType := db.Unscoped().Model(&BasePage{}).Select("id").Where("content_type = ?", contentType) // also those in the trash bin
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
	return rename.InVersions(db, contentType, c)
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
