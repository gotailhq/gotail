package admin

import (
	"net/http"
	"slices"
	"strings"

	"github.com/gotailhq/gotail/core/page"
	"github.com/gotailhq/gotail/core/rbac"
)

type roleRow struct {
	Name        string `json:"name"`
	DisplayName string `json:"display_name"`
	// Label is the name shown in the admin (DisplayName, falling back to Name).
	Label       string `json:"label"`
	Description string `json:"description"`
	IsBuiltIn   bool   `json:"is_built_in"`
	// UserCount is how many accounts hold the group. A group in use cannot be deleted.
	UserCount       int64    `json:"user_count"`
	PermissionCount int      `json:"permission_count"`
	SectionCount    int      `json:"section_count"`
	Sections        []string `json:"sections"`
}

type roleForm struct {
	Name        string              `json:"name"`
	DisplayName string              `json:"display_name"`
	Label       string              `json:"label"`
	Description string              `json:"description"`
	IsBuiltIn   bool                `json:"is_built_in"`
	UserCount   int64               `json:"user_count"`
	Fields      []FieldView         `json:"fields"`
	Permissions rolePermissionsView `json:"permissions"`
}

// rolePermissionsView is the matrix of checkboxes. Selected are the keys the group holds.
type rolePermissionsView struct {
	Groups   []permissionGroupView `json:"groups"`
	Selected []string              `json:"selected"`
}

type permissionGroupView struct {
	Slug        string           `json:"slug"` // "pages"
	Name        string           `json:"name"`
	Description string           `json:"description"`
	Permissions []permissionView `json:"permissions"`
}

type permissionView struct {
	Key         string `json:"key"`
	Label       string `json:"label"`
	Unavailable bool   `json:"unavailable,omitempty"`
}

func permissionGroups() []rbac.PermissionGroup {
	return slices.DeleteFunc(rbac.PermissionGroups(), func(g rbac.PermissionGroup) bool { return g.Slug == "pages" && !page.AnyPageType() })
}

func (s *Server) roleSummary(role rbac.Role, users int64) roleRow {
	groups := permissionGroups()
	sections, held := make([]string, 0, len(groups)), 0
	for _, g := range groups {
		before := held
		for _, p := range g.Permissions {
			if s.enforcer.HasPerm(role.Name, rbac.Perm(p.Key)) {
				held++
			}
		}
		if held > before {
			sections = append(sections, g.Label)
		}
	}
	return roleRow{
		Name:            role.Name,
		DisplayName:     role.DisplayName,
		Label:           role.Label(),
		Description:     role.Description,
		IsBuiltIn:       role.IsBuiltIn,
		UserCount:       users,
		PermissionCount: held,
		SectionCount:    len(sections),
		Sections:        sections,
	}
}

// rolePermissionMatrix builds the checkbox matrix with the selected permissions ticked. A
// permission that the caller may not grant is greyed out, unless the group has it.
func (s *Server) rolePermissionMatrix(r *http.Request, selected []rbac.Perm) rolePermissionsView {
	held := make(map[string]bool, len(selected))
	for _, p := range selected {
		held[p.Key()] = true
	}
	groups := permissionGroups()
	views := make([]permissionGroupView, 0, len(groups))
	for _, g := range groups {
		perms := make([]permissionView, 0, len(g.Permissions))
		for _, p := range g.Permissions {
			perms = append(perms, permissionView{
				Key:         p.Key,
				Label:       p.Label,
				Unavailable: !held[p.Key] && !s.can(r, rbac.Perm(p.Key)),
			})
		}
		views = append(views, permissionGroupView{Slug: g.Slug, Name: g.Label, Description: g.Description, Permissions: perms})
	}
	return rolePermissionsView{Groups: views, Selected: rbac.Keys(selected)}
}

func (s *Server) roleFormOf(r *http.Request, role rbac.Role) (roleForm, error) {
	users, err := s.roles.CountUsers(role.Name)
	if err != nil {
		return roleForm{}, err
	}
	return roleForm{
		Name:        role.Name,
		DisplayName: role.DisplayName,
		Label:       role.Label(),
		Description: role.Description,
		IsBuiltIn:   role.IsBuiltIn,
		UserCount:   users,
		Fields:      roleFields(role),
		Permissions: s.rolePermissionMatrix(r, role.Permissions),
	}, nil
}

// apiRolesList returns every group with its member count.
func (s *Server) apiRolesList(w http.ResponseWriter, r *http.Request) {
	roles, err := s.roles.Roles()
	if err != nil {
		s.fail(w, r, "listing groups", err)
		return
	}
	counts, err := s.roles.UserCounts()
	if err != nil {
		s.fail(w, r, "counting accounts", err)
		return
	}
	rows := make([]roleRow, 0, len(roles))
	for _, r := range roles {
		rows = append(rows, s.roleSummary(r, counts[r.Name]))
	}
	writeJSON(w, http.StatusOK, H{"roles": rows})
}

func roleFields(role rbac.Role) []FieldView {
	return []FieldView{
		{Name: "display_name", Label: "Name", Kind: "text", Value: role.Label(), Required: true},
		{Name: "description", Label: "Description", Kind: "textarea", Value: role.Description, HelpText: "Shown where a group is chosen for an account."},
		{Name: "name", Label: "Identifier", Kind: "text", Value: role.Name, HelpText: "What the project's code calls the group: a letter, then lowercase letters, digits, dashes and underscores.", Required: true},
	}
}

func (s *Server) apiRoleNewForm(w http.ResponseWriter, r *http.Request) {
	var usual []rbac.Perm
	if s.can(r, rbac.PermAdminAccess) {
		usual = []rbac.Perm{rbac.PermAdminAccess}
	}
	writeJSON(w, http.StatusOK, roleForm{Fields: roleFields(rbac.Role{}), Permissions: s.rolePermissionMatrix(r, usual)})
}

func (s *Server) apiRoleGet(w http.ResponseWriter, r *http.Request) {
	role, ok := s.loadRole(w, r)
	if !ok {
		return
	}
	form, err := s.roleFormOf(r, *role)
	if err != nil {
		s.fail(w, r, "loading a group", err)
		return
	}
	writeJSON(w, http.StatusOK, form)
}

type roleInput struct {
	Name        string   `json:"name"`
	DisplayName string   `json:"display_name"`
	Description string   `json:"description"`
	Permissions []string `json:"permissions"`
}

func (s *Server) apiRoleCreate(w http.ResponseWriter, r *http.Request) {
	in, ok := bindRoleInput(w, r)
	if !ok || !s.mayGrant(w, r, rbac.Role{}, in) {
		return
	}
	if err := s.roles.CreateRole(rbac.Role{
		Name:        in.Name,
		DisplayName: in.DisplayName,
		Description: in.Description,
	}, rbac.Perms(withViews(in.Permissions))); err != nil {
		s.saveError(w, r, err)
		return
	}
	form, ok := s.roleFormAfterWrite(w, r, in.Name)
	if !ok {
		return
	}
	auditObject(r, "group", 0, form.Label)
	writeJSON(w, http.StatusCreated, form)
}

// apiRoleUpdate saves a group. The permissions apply from the next request, and a rename
// moves the accounts that hold the group along.
func (s *Server) apiRoleUpdate(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	role, ok := s.loadRole(w, r)
	if !ok {
		return
	}
	in, ok := bindRoleInput(w, r)
	if !ok || !s.mayGrant(w, r, *role, in) {
		return
	}
	if err := s.roles.UpdateRole(name, rbac.Role{
		Name:        in.Name,
		DisplayName: in.DisplayName,
		Description: in.Description,
	}, rbac.Perms(withViews(in.Permissions))); err != nil {
		s.saveError(w, r, err)
		return
	}
	form, ok := s.roleFormAfterWrite(w, r, in.Name)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, form)
}

// mayGrant refuses permissions that neither the group nor the caller holds.
func (s *Server) mayGrant(w http.ResponseWriter, r *http.Request, role rbac.Role, in roleInput) bool {
	var labels []string
	for _, p := range s.beyondCaller(r, rbac.Perms(in.Permissions)) {
		if !slices.Contains(role.Permissions, p) {
			labels = append(labels, rbac.PermissionLabel(p.Key()))
		}
	}
	if len(labels) == 0 {
		return true
	}
	apiError(w, http.StatusForbidden, "You can only grant permissions you hold yourself. Not yours: "+strings.Join(labels, ", ")+".")
	return false
}

func (s *Server) roleFormAfterWrite(w http.ResponseWriter, r *http.Request, name string) (roleForm, bool) {
	role, err := s.roles.Role(rbac.NormalizeRoleName(name))
	if err != nil {
		s.fail(w, r, "loading a group", err)
		return roleForm{}, false
	}
	form, err := s.roleFormOf(r, *role)
	if err != nil {
		s.fail(w, r, "loading a group", err)
		return roleForm{}, false
	}
	return form, true
}

// apiRoleDelete removes a group, built-in or not, unless accounts still hold it.
func (s *Server) apiRoleDelete(w http.ResponseWriter, r *http.Request) {
	role, ok := s.loadRole(w, r)
	if !ok {
		return
	}
	if err := s.roles.DeleteRole(role.Name); err != nil {
		s.saveError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// apiPermissions returns every permission by section, including a project's own.
func (s *Server) apiPermissions(w http.ResponseWriter, r *http.Request) {
	groups := rbac.PermissionGroups()
	out := make([]H, 0, len(groups))
	for _, g := range groups {
		perms := make([]H, 0, len(g.Permissions))
		for _, p := range g.Permissions {
			perms = append(perms, H{"key": p.Key, "label": p.Label, "description": p.Description, "section": p.SectionSlug})
		}
		out = append(out, H{"slug": g.Slug, "name": g.Label, "description": g.Description, "permissions": perms})
	}
	writeJSON(w, http.StatusOK, H{"groups": out})
}

func (s *Server) loadRole(w http.ResponseWriter, r *http.Request) (*rbac.Role, bool) {
	name := rbac.NormalizeRoleName(r.PathValue("name"))
	if name == "" {
		apiError(w, http.StatusBadRequest, "invalid group name")
		return nil, false
	}
	role, err := s.roles.Role(name)
	if err != nil {
		s.loadError(w, r, err, "group")
		return nil, false
	}
	auditObject(r, "group", 0, role.Label())
	return role, true
}

func bindRoleInput(w http.ResponseWriter, r *http.Request) (roleInput, bool) {
	var in roleInput
	if !readJSON(w, r, &in) {
		return in, false
	}
	in.Name = rbac.NormalizeRoleName(in.Name)
	in.DisplayName = strings.TrimSpace(in.DisplayName)
	in.Description = strings.TrimSpace(in.Description)
	return in, true
}

// withViews adds what is needed to get to the rest: "page:view" for "page:edit".
func withViews(keys []string) []string {
	for _, key := range keys {
		object, _ := rbac.SplitPerm(key)
		if view := object + ":view"; rbac.IsPermission(view) && !slices.Contains(keys, view) {
			keys = append(keys, view)
		}
	}
	return keys
}
