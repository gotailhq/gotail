package together

import (
	"time"

	"gorm.io/gorm"
)

func SetFresh(db *gorm.DB, d time.Duration) {
	l := db.Plugins[pluginName].(*Lists)
	l.mu.Lock()
	defer l.mu.Unlock()
	l.fresh = d
}
