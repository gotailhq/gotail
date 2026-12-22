package admin

import (
	"errors"
	"net/http"
	"slices"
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
	// UserCount is how many accounts hold the group. A group in use cannot be deleted.
	UserCount       int64    `json:"user_count"`
	PermissionCount int      `json:"permission_count"`
	SectionCount    int      `json:"section_count"`
	Sections        []string `json:"sections"`
}

// roleForm is the group edit form.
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

type permissionView struct {
	Key         string `json:"key"`
	Label       string `json:"label"`
	Checked     bool   `json:"checked"`
	Unavailable bool   `json:"unavailable,omitempty"`
}

func (s *Server) roleSummary(role rbac.Role, users int64) roleRow {
	groups := rbac.PermissionGroups()
	sections := make([]string, 0, len(groups))
	for _, g := range groups {
		for _, p := range g.Permissions {
			if s.enforcer.HasPerm(role.Name, rbac.Perm(p.Key)) {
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

// rolePermissionMatrix builds the checkbox matrix with the selected permissions ticked. A
// permission that the caller may not grant is greyed out, unless the group has it.
func (s *Server) rolePermissionMatrix(r *http.Request, selected []rbac.Perm) rolePermissionsView {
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
				Key:         p.Key,
				Label:       p.Label,
				Checked:     held[p.Key],
				Unavailable: !held[p.Key] && !s.can(r, rbac.Perm(p.Key)),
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

func (s *Server) roleFormOf(r *http.Request, role rbac.Role) (roleForm, error) {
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
		Permissions: s.rolePermissionMatrix(r, role.Permissions),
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
		Permissions: s.rolePermissionMatrix(r, nil),
	})
}

func (s *Server) apiRoleGet(w http.ResponseWriter, r *http.Request) {
	role, ok := s.loadRole(w, r)
	if !ok {
		return
	}
	form, err := s.roleFormOf(r, *role)
	if err != nil {
		apiError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, form)
}

// roleInput is the submitted group form.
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

// roleFormAfterWrite returns the form of a group that was just written.
func (s *Server) roleFormAfterWrite(w http.ResponseWriter, r *http.Request, name string) (roleForm, bool) {
	role, err := s.roles.Role(rbac.NormalizeRoleName(name))
	if err != nil {
		apiError(w, http.StatusInternalServerError, err.Error())
		return roleForm{}, false
	}
	form, err := s.roleFormOf(r, *role)
	if err != nil {
		apiError(w, http.StatusInternalServerError, err.Error())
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
		apiError(w, http.StatusBadRequest, roleError(err))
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
		if errors.Is(err, gorm.ErrRecordNotFound) {
			apiError(w, http.StatusNotFound, "group not found")
			return nil, false
		}
		apiError(w, http.StatusInternalServerError, err.Error())
		return nil, false
	}
	return role, true
}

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
