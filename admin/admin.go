// Package admin implements the admin interface: a JSON API under /admin/api/*
// consumed by the React SPA (frontend/, compiled to frontend/dist and embedded
// into the binary by the root package). Authentication is session-cookie based
// and enforced on the API routes; the HTML shell of the SPA itself is served
// without auth so client-side routing can show the login screen.
package admin

import (
	"github.com/gin-gonic/gin"

	"gorm.io/gorm"

	"gotail/core/auth"
	"gotail/core/i18n"
	"gotail/core/media"
	"gotail/core/page"
	"gotail/core/rbac"
	"gotail/core/versioning"
)

// Server is the admin application.
type Server struct {
	db         *gorm.DB
	engine     *gin.Engine
	sessions   *auth.Store
	enforcer   *rbac.Enforcer
	pages      *page.Store
	mediaStore *media.Store
	catalog    *i18n.MessageCatalog
	revisions  *versioning.Store
	siteName   string
}

// NewServer builds the admin server on its own Gin engine. The caller is
// responsible for creating the stores (typically via gotail.New).
func NewServer(db *gorm.DB, sessions *auth.Store, enforcer *rbac.Enforcer, pages *page.Store, mediaStore *media.Store, catalog *i18n.MessageCatalog, siteName string) *Server {
	gin.SetMode(gin.ReleaseMode)
	s := &Server{
		db:         db,
		engine:     gin.New(),
		sessions:   sessions,
		enforcer:   enforcer,
		pages:      pages,
		mediaStore: mediaStore,
		catalog:    catalog,
		revisions:  versioning.NewStore(db),
		siteName:   siteName,
	}
	s.revisions.SetLiveReader(s.pageLiveReader)
	s.revisions.SetLiveWriter(s.pageRestoreWriter)
	s.registerRoutes(s.engine)
	return s
}

// Engine exposes the underlying Gin engine (for gotail.App wiring).
func (s *Server) Engine() *gin.Engine { return s.engine }

// Mount registers the admin JSON API routes on an external engine (used by
// gotail.App to serve /admin/api/* alongside the public site). The route
// table itself lives in api.go.
func (s *Server) Mount(engine *gin.Engine) { s.registerRoutes(engine) }
