package admin

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"

	"gorm.io/gorm"

	"gotail.org/core/page"
	"gotail.org/core/rbac"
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
			if s.Enforcer.HasPerm(role.Name, rbac.Perm(p.Key)) {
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
	// Ticked are the permissions that were ticked (true) or unticked. The others stay.
	Ticked map[string]bool `json:"ticked"`
}

func (s *Server) apiRoleCreate(w http.ResponseWriter, r *http.Request) {
	var in roleInput
	if !s.readJSON(w, r, &in) {
		return
	}
	perms, ok := s.allowedRolePermissions(w, r, rbac.Role{}, in)
	if !ok {
		return
	}
	role := rbac.Role{Name: in.Name, DisplayName: in.DisplayName, Description: in.Description, Permissions: perms}
	if err := s.DB.WithContext(r.Context()).Create(&role).Error; err != nil {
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
// moves the accounts that hold the group along. What is not sent stays as it is.
func (s *Server) apiRoleUpdate(w http.ResponseWriter, r *http.Request) {
	var sent json.RawMessage
	if !s.readJSON(w, r, &sent) {
		return
	}
	// Read the group after the body: another manager may have changed it while the request
	// was still arriving. Permissions that it no longer has must not be kept "as before".
	role, ok := s.loadRole(w, r)
	if !ok {
		return
	}
	in := roleInput{Name: role.Name, DisplayName: role.DisplayName, Description: role.Description, Permissions: rbac.Keys(role.Permissions)}
	if json.Unmarshal(sent, &in) != nil {
		apiError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	perms, ok := s.allowedRolePermissions(w, r, *role, in)
	if !ok {
		return
	}
	saved := s.DB.WithContext(r.Context()).Model(&rbac.Role{}).Where("name = ?", role.Name).
		Updates(map[string]any{"name": in.Name, "display_name": in.DisplayName, "description": in.Description, "permissions": perms})
	if saved.Error == nil && saved.RowsAffected == 0 {
		saved.Error = gorm.ErrRecordNotFound // somebody else has renamed or deleted it meanwhile
	}
	if saved.Error != nil {
		s.saveError(w, r, saved.Error)
		return
	}
	form, ok := s.roleFormAfterWrite(w, r, in.Name)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, form)
}

// allowedRolePermissions reads the permissions of the group that would be saved, and refuses
// ones that neither the group nor the caller holds. A key that is not registered is dropped
// before its object's view permission is added: otherwise an invented key could ask for a
// view the caller may not grant.
func (s *Server) allowedRolePermissions(w http.ResponseWriter, r *http.Request, role rbac.Role, in roleInput) ([]rbac.Perm, bool) {
	keys := slices.DeleteFunc(in.Permissions, func(key string) bool {
		object, _ := rbac.SplitPerm(key)
		_, isSent := in.Ticked[key]
		maySee, isSeeSent := in.Ticked[object+":view"]
		return isSent || isSeeSent && !maySee // or the right to see it would come back with what somebody else has ticked meanwhile
	})
	for key, isOn := range in.Ticked {
		if isOn {
			keys = append(keys, key)
		}
	}
	perms := s.rolePermissions(r, role, keys)
	var labels []string
	for _, p := range s.beyondCaller(r, perms) {
		if !slices.Contains(role.Permissions, p) {
			labels = append(labels, rbac.PermissionLabel(p.Key()))
		}
	}
	if len(labels) == 0 {
		return perms, true
	}
	apiError(w, http.StatusForbidden, "You can only grant permissions you hold yourself. Not yours: "+strings.Join(labels, ", ")+".")
	return nil, false
}

func (s *Server) roleFormAfterWrite(w http.ResponseWriter, r *http.Request, name string) (roleForm, bool) {
	role, err := s.roles.Role(rbac.NormalizeRoleName(name))
	if err != nil { // somebody else may have deleted or renamed it by now
		s.loadError(w, r, err, "group")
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
	gone := s.DB.WithContext(r.Context()).Delete(role)
	if gone.Error == nil && gone.RowsAffected == 0 {
		gone.Error = gorm.ErrRecordNotFound
	}
	if gone.Error != nil {
		s.saveError(w, r, gone.Error)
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

// rolePermissions keeps the known permissions and adds what is needed to get to the rest:
// "page:view" for "page:edit". A view that the caller does not hold is only kept when the
// group already has it, so saving a group can never hand out a permission the caller lacks.
func (s *Server) rolePermissions(r *http.Request, role rbac.Role, keys []string) []rbac.Perm {
	known := make([]string, 0, len(keys))
	for _, p := range rbac.Perms(keys) {
		if rbac.IsPermission(p.Key()) {
			known = append(known, p.Key())
		}
	}
	for _, key := range known {
		object, _ := rbac.SplitPerm(key)
		view := rbac.Perm(object + ":view")
		if rbac.IsPermission(view.Key()) && !slices.Contains(known, view.Key()) &&
			(s.can(r, view) || slices.Contains(role.Permissions, view)) {
			known = append(known, view.Key())
		}
	}
	return rbac.Perms(known)
}
