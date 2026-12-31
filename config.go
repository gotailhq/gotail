package gotail

import (
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"net/url"
	"strings"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"gotail.org/core/auth"
	"gotail.org/core/cache"
	"gotail.org/core/media"
	"gotail.org/core/richtext"
	"gotail.org/core/search"
)

// Config configures a GoTail application.
type Config struct {
	// DB is the database the app runs on. Unset is SQLite at gotail.db.
	DB *gorm.DB
	// SiteName is the human-readable site name shown in the admin chrome.
	SiteName string
	// AdminName and AdminLogo take the place of GoTail's name and picture in the admin. The
	// logo is a URL like "/static/logo.svg", seen on dark and on light backgrounds.
	AdminName string
	AdminLogo string
	// SecretKey is required: a long random string, such as `gotail secret` prints.
	// It ties each session to its account's password, so changing it ends every session.
	SecretKey string
	// MediaDir is where uploaded files go when Storage is unset; defaults to "media".
	MediaDir string
	// Storage stores uploaded files and builds their public URLs. Unset uses MediaDir.
	Storage media.StorageBackend
	// Search answers the admin's search. Unset uses search.NewSimpleBackend.
	Search search.SearchBackend
	// Cache is shared by the app's instances. Unset uses the memory of this process.
	Cache cache.Cache
	// RichText is the editor for rich text. Unset uses richtext.TiptapBackend.
	RichText richtext.Backend
	// AdminScripts and AdminStyles are URLs that every admin page loads.
	AdminScripts []string
	AdminStyles  []string
	// MaxUploadSize is the largest upload in bytes. 0 means 32 MiB, negative means no
	// limit. An image is read into memory, so one request can use that much of it.
	MaxUploadSize int64
	// LoginRateLimitMax is how many failed sign-ins in a row an account is allowed before
	// it must wait. 0 means 5.
	LoginRateLimitMax int
	// DisableLoginRateLimit turns that wait off, for a deployment that stops password
	// guessing in front of the app.
	DisableLoginRateLimit bool
	// StaticDir is the directory served at /static/; defaults to "static".
	StaticDir string
	// Embed holds the project's templates and its StaticDir, packed into the program with
	// go:embed. A folder that is on the disk as well when the program starts goes first, so that an edit shows at once.
	Embed fs.FS
	// TemplateFuncs are functions for every template: {{upper .Title}}.
	TemplateFuncs template.FuncMap
	// Custom is for things of your own, such as a mail client. A Request has them.
	Custom any
	// BaseURL is the site's public base URL, such as "https://example.com".
	BaseURL string
	// PreviewURL is where your own front end shows a page while it is edited: a path of the
	// site, such as "/preview", or a whole address if the front end has one of its own. It is
	// for page types without a template: GoTail shows the others itself. See Request.Preview.
	PreviewURL string
	// AuditRetentionDays is how long the audit log is kept. 0 means
	// DefaultAuditRetentionDays, negative keeps every entry.
	AuditRetentionDays int
	// DisableAudit turns the audit log off. Stored entries are kept.
	DisableAudit bool
	// TrashRetentionDays is how long the trash bin keeps what was deleted, and the library a file that somebody has replaced. 0 means
	// DefaultTrashRetentionDays, negative keeps it until somebody empties the trash bin.
	TrashRetentionDays int
	// DisableTrash deletes everything right away and for good. What is in the
	// trash bin already goes when its time is over.
	DisableTrash bool
	// DisableRedirects turns redirects off. Stored redirects are kept.
	DisableRedirects bool
	// RevisionMaxPerObject is how many revisions a page or snippet keeps, besides the one that
	// is online, and at least 2. 0 means DefaultRevisionMaxPerObject, negative keeps every revision.
	RevisionMaxPerObject int
	// Debug prints a line for every request and keeps informational log messages.
	Debug bool
	// Logger gets everything that GoTail logs, and its own level decides what is kept. Unset
	// uses slog.Default, for warnings and errors only unless Debug is on. The packages in core
	// share one logger in the whole process: that of the app made last.
	Logger *slog.Logger
	// DisableUpdateCheck stops the program from asking once a day whether there is a newer
	// GoTail. With the check, superusers see on their dashboard when there is one.
	DisableUpdateCheck bool
	// AuthUserModel is the project's own account model: a struct that embeds auth.User and
	// adds fields. The accounts that are there stay, and get them too.
	AuthUserModel auth.UserModel
	// ImageModel is the project's own image model: a struct that embeds media.Image and
	// adds fields.
	ImageModel media.ImageModel
	// DocumentModel is the same for documents, embedding media.Document.
	DocumentModel media.DocumentModel
}

// DefaultAuditRetentionDays is used when Config.AuditRetentionDays is 0.
const DefaultAuditRetentionDays = 7

// DefaultTrashRetentionDays is used when Config.TrashRetentionDays is 0.
const DefaultTrashRetentionDays = 30

// DefaultRevisionMaxPerObject is used when Config.RevisionMaxPerObject is 0.
const DefaultRevisionMaxPerObject = 50

// Config is the configuration, with the defaults filled in and without the SecretKey.
func (a *App) Config() Config {
	cfg := a.cfg
	cfg.SecretKey = ""
	return cfg
}

func (c Config) database() (*gorm.DB, error) {
	if c.DB != nil {
		return c.DB, nil
	}
	return gorm.Open(sqlite.Open("gotail.db"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
}

// checkBaseURL leaves out what is behind the host, because a site is always at the top of it.
func (c *Config) checkBaseURL() error {
	if c.BaseURL == "" {
		return nil
	}
	at, err := url.Parse(c.BaseURL)
	if !isWhole(at, err) {
		return fmt.Errorf("gotail: Config.BaseURL is %q; it has to be an address such as https://example.com", c.BaseURL)
	}
	if strings.Trim(at.Path, "/") != "" || at.RawQuery != "" || at.Fragment != "" {
		c.BaseURL = at.Scheme + "://" + at.Host
	}
	return nil
}

func isWhole(address *url.URL, err error) bool {
	return err == nil && address.Host != "" && (address.Scheme == "http" || address.Scheme == "https")
}

// previewAt reads PreviewURL: a whole address, or a path of the site. nil means none.
func (c Config) previewAt() (*url.URL, error) {
	if c.PreviewURL == "" {
		return nil, nil
	}
	at, err := url.Parse(c.PreviewURL)
	if !isWhole(at, err) && (err != nil || at.Scheme != "" || at.Host != "" || !strings.HasPrefix(at.Path, "/")) {
		return nil, fmt.Errorf("gotail: Config.PreviewURL is %q; it has to be an address such as "+
			"https://example.com/preview, or a path such as /preview", c.PreviewURL)
	}
	return at, nil
}

// SecretKeyMinLength is the key length below which New logs a warning.
const SecretKeyMinLength = 32

const secretKeyHint = "do not invent one, `gotail secret` or `openssl rand -base64 48` prints it"

func checkSecretKey(key string) error {
	if strings.TrimSpace(key) == "" {
		return errors.New("gotail: Config.SecretKey is required and is empty; " + secretKeyHint)
	}
	return nil
}

// warnSecretKey only warns: refusing a short key would stop a project already using one.
func (a *App) warnSecretKey(key string) {
	if len(key) >= SecretKeyMinLength {
		return
	}
	a.logger.Warn("gotail: Config.SecretKey is shorter than it should be",
		"length", len(key), "minimum", SecretKeyMinLength,
		"hint", secretKeyHint)
}
