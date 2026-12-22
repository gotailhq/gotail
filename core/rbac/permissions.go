// Package rbac implements role-based access control.
//
// A group (Role) holds permissions, each an "object:action" key. Groups live in the
// database, and checks read an in-memory copy of them (Enforcer). A project adds its own
// permissions in package variables or init, before the admin server is built:
//
//	var products = rbac.RegisterGroupsSection("products", "Products",
//	    "The product catalogue and its publishing screen.")
//
//	var PermProductPublish = products.Add("product:publish", "Publish products.")
//
// Each one appears as a checkbox in Settings → Groups, and Perm.Allows checks it.
package rbac

import (
	"fmt"
	"strings"
	"sync"
)

// Perm is a permission key, such as "report:view". Allows checks it for an account.
type Perm string

// Key is the permission as a string, the way it is stored.
func (p Perm) Key() string { return string(p) }

// String returns the key.
func (p Perm) String() string { return string(p) }

// Perms converts stored keys into permissions. Keys that are not registered are kept.
func Perms(keys []string) []Perm {
	out := make([]Perm, 0, len(keys))
	for _, k := range keys {
		out = append(out, Perm(strings.TrimSpace(k)))
	}
	return out
}

// Permission is one entry of the catalog: a checkbox in the groups editor.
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

// The sections of the admin that GoTail declares, in the order the groups editor shows
// them. A project's own sections follow.
var (
	SectionAdmin    = RegisterGroupsSection("admin", "Admin", "Whether an account may use this admin at all.")
	SectionAudit    = RegisterGroupsSection("audit", "Audit", "The history of who changed what.")
	SectionPages    = RegisterGroupsSection("pages", "Pages", "The page tree: creating, editing, publishing and deleting pages.")
	SectionSnippets = RegisterGroupsSection("snippets", "Snippets", "Reusable content managed outside the page tree.")
	SectionMedia    = RegisterGroupsSection("media", "Media", "The image and document libraries.")
	SectionUsers    = RegisterGroupsSection("users", "Users", "Accounts that can sign in to this admin.")
	SectionSettings = RegisterGroupsSection("settings", "Settings", "Project settings, groups and sites.")
)

// The permissions that GoTail declares.
var (
	// PermAdminAccess is required by every admin screen. An account without it can still
	// sign in, for a project that uses GoTail's accounts in its own code.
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

// AllPermissions lists every registered permission, in catalog order.
func AllPermissions() []Perm {
	catalog.mu.Lock()
	defer catalog.mu.Unlock()
	out := make([]Perm, len(catalog.order))
	for i, key := range catalog.order {
		out[i] = Perm(key)
	}
	return out
}

// Keys converts permissions to their stored form.
func Keys(perms []Perm) []string {
	out := make([]string, 0, len(perms))
	for _, p := range perms {
		out = append(out, p.Key())
	}
	return out
}

// Section is a heading in the groups editor, with a checkbox per permission.
type Section struct {
	Slug        string
	Label       string
	Description string
}

// Add registers a permission in the section and returns it. It panics when the label is
// empty, or when the key is taken or not in "object:action" form.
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

// Permissions returns the section's permissions, in registration order.
func (s *Section) Permissions() []Permission {
	catalog.mu.Lock()
	defer catalog.mu.Unlock()
	return s.permissionsLocked()
}

// permissionsLocked is Permissions for a caller that already holds catalog.mu.
func (s *Section) permissionsLocked() []Permission {
	out := make([]Permission, 0, len(catalog.order))
	for _, key := range catalog.order {
		if p := catalog.byKey[key]; p.SectionSlug == s.Slug {
			out = append(out, p)
		}
	}
	return out
}

// registry is the process-wide permission catalog.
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

// RegisterGroupsSection declares a section of the groups editor. slug identifies it;
// label and description are what the editor shows. It panics when the slug is taken.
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

// PermissionGroups returns every section with its permissions, in registration order.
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

// PermissionLabel is the checkbox text of a permission key, or an unknown key itself.
func PermissionLabel(key string) string {
	if p, ok := PermissionByKey(key); ok {
		return p.Label
	}
	return key
}

// PermissionGroupName is the label of a permission's section, or "" for an unknown key.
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

// IsPermission reports whether key is a registered permission.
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
