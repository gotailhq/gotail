// Package rbac implements role-based access control.
//
// A group is a named set of permissions (see roles.go) and a permission is an
// "object:action" key. The permission catalog lives in a process-wide registry:
// every section of the admin and every permission it offers is declared once,
// and the registry is what the groups editor renders, what validates a stored
// permission key, and what a project extends with its own screens:
//
//	var products = rbac.RegisterGroupsSection("products", "Products",
//	    "The product catalogue and its publishing screen.")
//
//	var (
//	    PermProductView    = products.Add("product:view", "See products.")
//	    PermProductPublish = products.Add("product:publish", "Publish products.")
//	)
//
// A registered permission appears as a checkbox in Settings → Groups with no
// frontend change, can be granted to any group, is reported by /admin/api/me,
// and can be enforced with rbac.PermProductPublish in the project's own routes
// (requirePerm-style) or through Enforcer.HasPerm.
//
// Registration happens in init()/main(), before the admin server is built; like
// the snippet and setting registries it panics on a duplicate, because a
// duplicate is a programming error rather than a runtime condition.
//
// The permission rules themselves live in the database (see roles.go and
// Store): every group has a row in `roles` and one `role_permissions` row per
// granted permission, and the in-memory rule set is rebuilt from those rows
// whenever a group changes and once at startup. The built-in groups
// (admin, editor, moderator, viewer) are seeded with their default permissions
// the first time the store is opened, and from then on they are ordinary
// editable rows.
package rbac

import (
	"fmt"
	"strings"
	"sync"
)

// Perm is a registered permission: the key itself ("report:view"), as returned
// by Section.Add. It is what a project holds as a constant and what the
// framework's own route table is written with.
//
// Because it is a value rather than a bare string, the question a caller
// actually has — "may this account do it?" — is asked on the permission itself:
//
//	var u auth.User
//	db.First(&u)
//	if permissions.PermReportView.Allows(&u) { … }
//
// See Allows for what that costs (a map lookup: the rules are already in
// memory) and core/rbac/allows.go for how the enforcer is wired in.
type Perm string

// Key is the stored form of the permission ("report:view"), which is what the
// database rows, the API and the framework's string-shaped APIs use.
func (p Perm) Key() string { return string(p) }

// String makes a Perm print as its key, so it can be logged or used in a `%s`
// without a conversion.
func (p Perm) String() string { return string(p) }

// Perms converts stored keys (from a database row or a JSON request) into
// permissions. Keys that are not registered are kept: the catalog decides what a
// key grants, not this conversion.
func Perms(keys []string) []Perm {
	out := make([]Perm, 0, len(keys))
	for _, k := range keys {
		out = append(out, Perm(strings.TrimSpace(k)))
	}
	return out
}

// Permission is one entry of the catalog: the key that is stored, the label the
// groups editor shows next to the checkbox, and the explanation shown in the
// usage hints.
type Permission struct {
	// Key is the "object:action" pair the enforcer is asked about.
	Key string
	// Label says what the permission allows, in the editor's words.
	Label string
	// Description explains it further (may be empty).
	Description string
	// SectionSlug is the section this permission belongs to.
	SectionSlug string
}

// The sections of the admin the framework itself contributes, in the order the
// groups editor renders them. A project's own sections follow them, in
// registration order.
//
// The two sections that are about the admin itself rather than about content
// lead the matrix: Admin decides whether the group may be here at all, and Audit
// records what everyone did here. Both hold a single permission, which is also
// why they sit next to each other — a one-entry section beside Pages reads like
// an afterthought.
var (
	SectionAdmin    = RegisterGroupsSection("admin", "Admin", "Whether an account may use this admin at all.")
	SectionAudit    = RegisterGroupsSection("audit", "Audit", "The history of who changed what.")
	SectionPages    = RegisterGroupsSection("pages", "Pages", "The page tree: creating, editing, publishing and deleting pages.")
	SectionSnippets = RegisterGroupsSection("snippets", "Snippets", "Reusable content managed outside the page tree.")
	SectionMedia    = RegisterGroupsSection("media", "Media", "The image and document libraries.")
	SectionUsers    = RegisterGroupsSection("users", "Users", "Accounts that can sign in to this admin.")
	SectionSettings = RegisterGroupsSection("settings", "Settings", "Project settings, groups and sites.")
)

// The framework's permissions, each declared in the section it belongs to: the
// constant and its catalog entry are the same line, exactly as a project does
// it for its own screens.
var (
	// PermAdminAccess is required by every /admin request, including the ones
	// that name no permission of their own. A group without it can still sign
	// in: a project using goTail's accounts for its own screens and APIs keeps
	// working, and the admin answers 403 everywhere.
	PermAdminAccess = SectionAdmin.Add("admin:access", "Sign in to the admin.",
		"Without it, accounts of this group can sign in to your project but may not use the admin.")

	PermAuditView = SectionAudit.Add("audit:view", "Read the audit log.")

	PermPageView      = SectionPages.Add("page:view", "See the page tree and open pages.")
	PermPageCreate    = SectionPages.Add("page:create", "Create pages and child pages.")
	PermPageEdit      = SectionPages.Add("page:edit", "Change the content of existing pages.")
	PermPagePublish   = SectionPages.Add("page:publish", "Publish a draft page or publish changes to a live page.")
	PermPageUnpublish = SectionPages.Add("page:unpublish", "Take a live page offline.")
	PermPageDelete    = SectionPages.Add("page:delete", "Delete pages.")
	PermPageMove      = SectionPages.Add("page:move", "Move pages to another place in the tree.")
	PermPageApprove   = SectionPages.Add("page:approve", "Approve content submitted for review.")
	PermPageReject    = SectionPages.Add("page:reject", "Reject content submitted for review.")

	PermSnippetView   = SectionSnippets.Add("snippet:view", "See snippets.")
	PermSnippetCreate = SectionSnippets.Add("snippet:create", "Add snippets.")
	PermSnippetEdit   = SectionSnippets.Add("snippet:edit", "Change existing snippets.")
	PermSnippetDelete = SectionSnippets.Add("snippet:delete", "Delete snippets.")

	PermMediaView   = SectionMedia.Add("media:view", "Browse the image and document libraries.")
	PermMediaUpload = SectionMedia.Add("media:upload", "Upload images and documents.")
	PermMediaEdit   = SectionMedia.Add("media:edit", "Rename files and edit their details.")
	PermMediaDelete = SectionMedia.Add("media:delete", "Delete files.")

	PermUserView   = SectionUsers.Add("user:view", "See the list of accounts.")
	PermUserManage = SectionUsers.Add("user:manage", "Create accounts and change names, roles, passwords and access.")

	PermSettingsView = SectionSettings.Add("settings:view", "Open Settings, including groups and sites.")
	PermSettingsEdit = SectionSettings.Add("settings:edit", "Change groups, sites and project settings.")
)

// AllPermissions lists every registered permission, in catalog order. It
// includes the permissions a project registered before this was called, so build
// it after registering.
func AllPermissions() []Perm {
	catalog.mu.Lock()
	defer catalog.mu.Unlock()
	out := make([]Perm, len(catalog.order))
	for i, key := range catalog.order {
		out[i] = Perm(key)
	}
	return out
}

// Keys converts permissions to their stored form, for the boundaries that speak
// strings: database rows, JSON payloads and the framework's own string-shaped
// APIs.
func Keys(perms []Perm) []string {
	out := make([]string, 0, len(perms))
	for _, p := range perms {
		out = append(out, p.Key())
	}
	return out
}

// Section is one area of the admin: a group of permissions that the groups
// editor renders as one heading with a checkbox per permission. Sections are
// ordered as they are registered, so a project's own section appears after the
// framework's.
type Section struct {
	Slug        string
	Label       string
	Description string
}

// Add registers a permission in the section and returns it, so a constant and
// its catalog entry are the same line:
//
//	var PermProductPublish = products.Add("product:publish", "Publish products.", "Puts a product live on the public site.")
//
// The returned value is the permission, which is what a project asks about
// (PermProductPublish.Allows(&u)) and what the framework's route table and
// policy APIs are written with; Perm.Key() is the stored string form. Add panics
// when the key is already registered: permission keys are global, so two
// sections claiming one key is a programming error.
func (s *Section) Add(key, label string, description ...string) Perm {
	key = strings.TrimSpace(key)
	if obj, act := SplitPerm(key); obj == "" || act == "" {
		panic(fmt.Sprintf("rbac: permission %q must be in \"object:action\" form", key))
	}
	if strings.TrimSpace(label) == "" {
		panic(fmt.Sprintf("rbac: permission %q needs a label: it is what the groups editor shows", key))
	}
	desc := strings.TrimSpace(strings.Join(description, " "))

	catalog.mu.Lock()
	defer catalog.mu.Unlock()
	if existing, ok := catalog.byKey[key]; ok {
		panic(fmt.Sprintf("rbac: permission %q is already registered in section %q", key, existing.SectionSlug))
	}
	catalog.byKey[key] = Permission{Key: key, Label: strings.TrimSpace(label), Description: desc, SectionSlug: s.Slug}
	catalog.order = append(catalog.order, key)
	return Perm(key)
}

// Permissions returns the section's permissions, in registration order. It
// takes the catalog lock, so it must not be called from code that already holds
// it: the catalog's own read paths use permissionsLocked instead.
func (s *Section) Permissions() []Permission {
	catalog.mu.Lock()
	defer catalog.mu.Unlock()
	return s.permissionsLocked()
}

// permissionsLocked is the work behind Permissions; the caller must hold
// catalog.mu.
func (s *Section) permissionsLocked() []Permission {
	out := make([]Permission, 0, len(catalog.order))
	for _, key := range catalog.order {
		if p := catalog.byKey[key]; p.SectionSlug == s.Slug {
			out = append(out, p)
		}
	}
	return out
}

// registry is the process-wide permission catalog: sections in registration
// order plus a key lookup.
type registry struct {
	mu       sync.Mutex
	sections []*Section
	bySlug   map[string]*Section
	byKey    map[string]Permission
	order    []string // permission keys, in registration order
}

var catalog = &registry{
	bySlug: map[string]*Section{},
	byKey:  map[string]Permission{},
}

// RegisterGroupsSection declares a section of the admin for the groups editor
// and returns it so permissions can be added. slug is the stable identifier the
// code groups by ("products"), label is what an editor reads ("Products"), and
// description is the one-line explanation shown under the section heading in
// Settings → Groups. It panics when the slug is already taken.
func RegisterGroupsSection(slug, label, description string) *Section {
	slug = strings.TrimSpace(slug)
	if slug == "" {
		panic("rbac: a permission section needs a slug")
	}
	if strings.TrimSpace(label) == "" {
		panic(fmt.Sprintf("rbac: permission section %q needs a label", slug))
	}

	catalog.mu.Lock()
	defer catalog.mu.Unlock()
	if _, ok := catalog.bySlug[slug]; ok {
		panic(fmt.Sprintf("rbac: permission section %q is already registered", slug))
	}
	section := &Section{Slug: slug, Label: strings.TrimSpace(label), Description: strings.TrimSpace(description)}
	catalog.sections = append(catalog.sections, section)
	catalog.bySlug[slug] = section
	return section
}

// SectionBySlug returns the registered section with that slug.
func SectionBySlug(slug string) (*Section, bool) {
	catalog.mu.Lock()
	defer catalog.mu.Unlock()
	s, ok := catalog.bySlug[slug]
	return s, ok
}

// PermissionGroups returns the catalog: every registered section with its
// permissions, in registration order. It is what the admin renders as the
// permission matrix and what the UI labels checkboxes with.
func PermissionGroups() []PermissionGroup {
	catalog.mu.Lock()
	defer catalog.mu.Unlock()
	out := make([]PermissionGroup, 0, len(catalog.sections))
	for _, s := range catalog.sections {
		out = append(out, PermissionGroup{
			Slug:        s.Slug,
			Label:       s.Label,
			Description: s.Description,
			Permissions: s.permissionsLocked(),
		})
	}
	return out
}

// PermissionGroup is one section of the admin with the permissions it offers.
type PermissionGroup struct {
	// Slug is the section's stable identifier ("pages"), Label what an editor
	// reads ("Pages"), and Description the area's one-line summary.
	Slug        string
	Label       string
	Description string
	Permissions []Permission
}

// PermissionByKey returns a permission from the catalog.
func PermissionByKey(key string) (Permission, bool) {
	catalog.mu.Lock()
	defer catalog.mu.Unlock()
	p, ok := catalog.byKey[key]
	return p, ok
}

// PermissionLabel is the checkbox text of a permission key; an unknown key
// falls back to the key itself, so a row left behind by a removed constant is
// still readable.
func PermissionLabel(key string) string {
	if p, ok := PermissionByKey(key); ok {
		return p.Label
	}
	return key
}

// PermissionGroupName is the label of the section a permission belongs to, or ""
// when the key is not registered.
func PermissionGroupName(key string) string {
	catalog.mu.Lock()
	defer catalog.mu.Unlock()
	p, ok := catalog.byKey[key]
	if !ok {
		return ""
	}
	if s, ok := catalog.bySlug[p.SectionSlug]; ok {
		return s.Label
	}
	return ""
}

// IsPermission reports whether key is a registered permission. Keys are stored
// in the database, so a row written by an older build (or by hand) that no
// longer matches a registered permission grants nothing.
func IsPermission(key string) bool {
	_, ok := PermissionByKey(key)
	return ok
}

// SplitPerm splits a permission key like "page:create" into ("page", "create").
func SplitPerm(perm string) (obj, act string) {
	i := strings.IndexByte(perm, ':')
	if i < 0 {
		return perm, ""
	}
	return perm[:i], perm[i+1:]
}
