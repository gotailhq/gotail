package admin

import (
	"errors"
	"net/http"
	"strings"

	"gorm.io/gorm"

	"github.com/gotailhq/gotail/core/rbac"
)

// roleRow is one group in the groups list.
type roleRow struct {
	Name        string `json:"name"`
	DisplayName string `json:"display_name"`
	// Label is the name shown in the admin (DisplayName, falling back to Name).
	Label       string `json:"label"`
	Description string `json:"description"`
	IsBuiltIn   bool   `json:"is_built_in"`
	// UserCount is how many accounts hold the group (deleting one that is in
	// use is refused).
	UserCount int64 `json:"user_count"`
	// PermissionCount and SectionCount summarize the granted permissions, so
	// the list needs no second request to say what a group may do.
	PermissionCount int      `json:"permission_count"`
	SectionCount    int      `json:"section_count"`
	Sections        []string `json:"sections"`
}

// roleForm is the group edit form. The permission matrix arrives as its own
// field so the SPA can render checkboxes grouped by admin section, and is
// submitted separately from the raw string payload (see apiRoleCreate).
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

// rolePermissionsView is the checkbox matrix: Field is the pseudo-field the SPA
// keys the selection on, Groups are the sections of the admin, and Selected
// lists the permission keys the group currently holds.
type rolePermissionsView struct {
	Field    FieldView             `json:"field"`
	Groups   []permissionGroupView `json:"groups"`
	Selected []string              `json:"selected"`
}

// permissionGroupView is one admin section with its permissions.
type permissionGroupView struct {
	// Slug identifies the section ("pages"); Name is its label.
	Slug        string           `json:"slug"`
	Name        string           `json:"name"`
	Description string           `json:"description"`
	Permissions []permissionView `json:"permissions"`
}

// permissionView is one permission in the matrix.
type permissionView struct {
	Key         string `json:"key"`
	Label       string `json:"label"`
	Checked     bool   `json:"checked"`
	Unavailable bool   `json:"unavailable,omitempty"`
}

// roleSummary turns a stored group into a list row.
func (s *Server) roleSummary(role rbac.Role, users int64) roleRow {
	groups := rbac.PermissionGroups()
	sections := make([]string, 0, len(groups))
	for _, g := range groups {
		for _, p := range g.Permissions {
			if s.enforcer != nil && s.enforcer.HasRolePerm(role.Name, rbac.Perm(p.Key)) {
				sections = append(sections, g.Label)
				break
			}
		}
	}
	return roleRow{
		Name:            role.Name,
		DisplayName:     role.DisplayName,
		Label:           role.Label(),
		Description:     role.Description,
		IsBuiltIn:       role.IsBuiltIn,
		UserCount:       users,
		PermissionCount: len(role.Permissions),
		SectionCount:    len(sections),
		Sections:        sections,
	}
}

// rolePermissionMatrix builds the checkbox matrix for a group: every section of
// the admin with its permissions, each marked with the group's current state.
// The matrix is built from the stored permissions (not the enforcer) so the
// form shows exactly what a save would keep.
func rolePermissionMatrix(selected []rbac.Perm) rolePermissionsView {
	held := make(map[string]bool, len(selected))
	for _, p := range selected {
		held[p.Key()] = true
	}
	groups := rbac.PermissionGroups()
	views := make([]permissionGroupView, 0, len(groups))
	for _, g := range groups {
		perms := make([]permissionView, 0, len(g.Permissions))
		for _, p := range g.Permissions {
			perms = append(perms, permissionView{
				Key:     p.Key,
				Label:   p.Label,
				Checked: held[p.Key],
			})
		}
		views = append(views, permissionGroupView{Slug: g.Slug, Name: g.Label, Description: g.Description, Permissions: perms})
	}
	return rolePermissionsView{
		Field: FieldView{
			Name:     "permissions",
			Label:    "What this group may do",
			Kind:     "checkbox",
			HelpText: "Unticked sections are hidden from the admin and refused by the API.",
		},
		Groups:   views,
		Selected: rbac.Keys(selected),
	}
}

// roleFormOf describes one group for the edit form.
func (s *Server) roleFormOf(role rbac.Role) (roleForm, error) {
	users, err := s.roles.CountUsers(role.Name)
	if err != nil {
		return roleForm{}, err
	}
	fields := []FieldView{
		{
			Name:     "name",
			Label:    "Name",
			Kind:     "text",
			Value:    role.Name,
			Required: true,
			HelpText: "Lowercase identifier, unique to this project. It cannot be changed for the built-in groups.",
		},
		{
			Name:     "display_name",
			Label:    "Label",
			Kind:     "text",
			Value:    role.DisplayName,
			HelpText: "How the group is named in the admin. Defaults to the name.",
		},
		{
			Name:     "description",
			Label:    "Description",
			Kind:     "textarea",
			Value:    role.Description,
			HelpText: "Shown next to the group wherever an account picks one.",
		},
	}
	return roleForm{
		Name:        role.Name,
		DisplayName: role.DisplayName,
		Label:       role.Label(),
		Description: role.Description,
		IsBuiltIn:   role.IsBuiltIn,
		UserCount:   users,
		Fields:      fields,
		Permissions: rolePermissionMatrix(role.Permissions),
	}, nil
}

// apiRolesList returns every group with its member count.
func (s *Server) apiRolesList(w http.ResponseWriter, r *http.Request) {
	roles, err := s.roles.Roles()
	if err != nil {
		apiError(w, http.StatusInternalServerError, "listing groups: "+err.Error())
		return
	}
	counts, err := s.roles.UserCounts()
	if err != nil {
		apiError(w, http.StatusInternalServerError, "counting accounts: "+err.Error())
		return
	}
	rows := make([]roleRow, 0, len(roles))
	for _, r := range roles {
		rows = append(rows, s.roleSummary(r, counts[r.Name]))
	}
	writeJSON(w, http.StatusOK, H{"roles": rows})
}

// apiRoleNewForm describes the create form: an empty group with no permissions.
func (s *Server) apiRoleNewForm(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, roleForm{
		Fields: []FieldView{
			{
				Name:     "name",
				Label:    "Name",
				Kind:     "text",
				Required: true,
				HelpText: "Lowercase identifier, unique to this project. It cannot be changed for the built-in groups.",
			},
			{
				Name:     "display_name",
				Label:    "Label",
				Kind:     "text",
				HelpText: "How the group is named in the admin. Defaults to the name.",
			},
			{
				Name:     "description",
				Label:    "Description",
				Kind:     "textarea",
				HelpText: "Shown next to the group wherever an account picks one.",
			},
		},
		Permissions: rolePermissionMatrix(nil),
	})
}

// apiRoleGet returns one group's form.
func (s *Server) apiRoleGet(w http.ResponseWriter, r *http.Request) {
	role, ok := s.loadRole(w, r)
	if !ok {
		return
	}
	form, err := s.roleFormOf(*role)
	if err != nil {
		apiError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, form)
}

// roleInput is the submitted group form: the editable text fields plus the
// permission keys the matrix had ticked.
type roleInput struct {
	Name        string   `json:"name"`
	DisplayName string   `json:"display_name"`
	Description string   `json:"description"`
	Permissions []string `json:"permissions"`
}

// apiRoleCreate adds a group.
func (s *Server) apiRoleCreate(w http.ResponseWriter, r *http.Request) {
	in, ok := bindRoleInput(w, r)
	if !ok {
		return
	}
	if err := s.roles.CreateRole(rbac.Role{
		Name:        in.Name,
		DisplayName: in.DisplayName,
		Description: in.Description,
	}, rbac.Perms(in.Permissions)); err != nil {
		apiError(w, http.StatusBadRequest, roleError(err))
		return
	}
	form, ok := s.roleFormAfterWrite(w, r, in.Name)
	if !ok {
		return
	}
	writeJSON(w, http.StatusCreated, form)
}

// apiRoleUpdate saves a group. The permissions take effect immediately: the
// store rebuilds the enforcer's rules, so the next request is already judged by
// the new matrix. A rename moves the accounts that hold the group along with
// it.
func (s *Server) apiRoleUpdate(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if _, ok := s.loadRole(w, r); !ok {
		return
	}
	in, ok := bindRoleInput(w, r)
	if !ok {
		return
	}
	if err := s.roles.UpdateRole(name, rbac.Role{
		Name:        in.Name,
		DisplayName: in.DisplayName,
		Description: in.Description,
	}, rbac.Perms(in.Permissions)); err != nil {
		apiError(w, http.StatusBadRequest, roleError(err))
		return
	}
	form, ok := s.roleFormAfterWrite(w, r, in.Name)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, form)
}

// roleFormAfterWrite describes a group that was just written; the name is the
// one it ended up with.
func (s *Server) roleFormAfterWrite(w http.ResponseWriter, r *http.Request, name string) (roleForm, bool) {
	role, err := s.roles.Role(rbac.NormalizeRoleName(name))
	if err != nil {
		apiError(w, http.StatusInternalServerError, err.Error())
		return roleForm{}, false
	}
	form, err := s.roleFormOf(*role)
	if err != nil {
		apiError(w, http.StatusInternalServerError, err.Error())
		return roleForm{}, false
	}
	return form, true
}

// apiRoleDelete removes a group — including one goTail seeded, since a project
// may have no use for the default groups. A group that accounts still hold is
// refused, so no account is ever left without access by accident; a deleted
// default group is not created again on the next start.
func (s *Server) apiRoleDelete(w http.ResponseWriter, r *http.Request) {
	role, ok := s.loadRole(w, r)
	if !ok {
		return
	}
	if err := s.roles.DeleteRole(role.Name); err != nil {
		apiError(w, http.StatusBadRequest, roleError(err))
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// apiPermissions returns the permission catalog: every section of the admin and
// the permissions it offers, including the ones a project registered with
// rbac.RegisterGroupsSection. It is the static half of the groups matrix, so the
// SPA can label a permission without loading a group.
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

// loadRole resolves the :name route parameter.
func (s *Server) loadRole(w http.ResponseWriter, r *http.Request) (*rbac.Role, bool) {
	name := rbac.NormalizeRoleName(r.PathValue("name"))
	if name == "" {
		apiError(w, http.StatusBadRequest, "invalid group name")
		return nil, false
	}
	role, err := s.roles.Role(name)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			apiError(w, http.StatusNotFound, "group not found")
			return nil, false
		}
		apiError(w, http.StatusInternalServerError, err.Error())
		return nil, false
	}
	return role, true
}

// bindRoleInput reads the submitted group form.
func bindRoleInput(w http.ResponseWriter, r *http.Request) (roleInput, bool) {
	var in roleInput
	if err := decodeJSON(r, &in); err != nil {
		apiError(w, http.StatusBadRequest, "invalid JSON body")
		return in, false
	}
	in.Name = rbac.NormalizeRoleName(in.Name)
	in.DisplayName = strings.TrimSpace(in.DisplayName)
	in.Description = strings.TrimSpace(in.Description)
	return in, true
}

// roleError turns a store error into a message fit for the admin UI.
func roleError(err error) string {
	switch {
	case errors.Is(err, rbac.ErrRoleExists):
		return "Another group already uses that name."
	default:
		return err.Error()
	}
}
