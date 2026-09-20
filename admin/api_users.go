package admin

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/gotailhq/gotail/core/auth"
	"github.com/gotailhq/gotail/core/rbac"
)

// userRow is one account in the users list.
type userRow struct {
	ID          uint   `json:"id"`
	Email       string `json:"email"`
	Name        string `json:"name"`
	Role        string `json:"role,omitempty"`
	RoleLabel   string `json:"role_label,omitempty"`
	IsActive    bool   `json:"is_active"`
	IsSuperuser bool   `json:"is_superuser"`
	LastLoginAt string `json:"last_login_at,omitempty"`
	CreatedAt   string `json:"created_at,omitempty"`
}

// userDetail is the account shown on the edit screen. IsSelf marks the signed-in
// account: the SPA hides destructive actions for it (the API refuses them
// anyway).
type userDetail struct {
	ID          uint   `json:"id"`
	Email       string `json:"email"`
	Name        string `json:"name"`
	Role        string `json:"role,omitempty"`
	RoleLabel   string `json:"role_label,omitempty"`
	IsActive    bool   `json:"is_active"`
	IsSuperuser bool   `json:"is_superuser"`
	LastLoginAt string `json:"last_login_at,omitempty"`
	CreatedAt   string `json:"created_at,omitempty"`
	IsSelf      bool   `json:"is_self"`
}

func displayName(u *auth.User) string { return strings.TrimSpace(u.FirstName + " " + u.LastName) }

func fmtTime(t *time.Time) string {
	if t == nil || t.IsZero() {
		return ""
	}
	return t.UTC().Format("2006-01-02T15:04:05Z")
}

func userRowOf(u *auth.User) userRow {
	return userRow{
		ID:          u.ID,
		Email:       u.Email,
		Name:        displayName(u),
		Role:        u.Role,
		IsActive:    u.IsActive,
		IsSuperuser: u.IsSuperuser,
		LastLoginAt: fmtTime(u.LastLoginAt),
		CreatedAt:   u.CreatedAt.UTC().Format("2006-01-02T15:04:05Z"),
	}
}

func userDetailOf(u *auth.User, isSelf bool) userDetail {
	return userDetail{
		ID:          u.ID,
		Email:       u.Email,
		Name:        displayName(u),
		Role:        u.Role,
		IsActive:    u.IsActive,
		IsSuperuser: u.IsSuperuser,
		LastLoginAt: fmtTime(u.LastLoginAt),
		CreatedAt:   u.CreatedAt.UTC().Format("2006-01-02T15:04:05Z"),
		IsSelf:      isSelf,
	}
}

// roleOptionLabel renders the entry shown in the role picker: the group's name
// and its description, so the picker explains the choice where it is made.
func roleOptionLabel(label, description string) string {
	if description == "" {
		return label
	}
	return label + " — " + description
}

// roleOptions builds the assignable group list for the role picker from the
// stored groups (Settings → Groups), so the account form always offers exactly
// the groups this project defines. The role-less choice is offered too: an
// account without a group can sign in but has no access.
func (s *Server) roleOptions(selected string) []Option {
	out := []Option{{Value: "", Label: "— No group —", Selected: selected == ""}}
	roles, err := s.roles.Roles()
	if err != nil {
		return out
	}
	for _, r := range roles {
		out = append(out, Option{
			Value:    r.Name,
			Label:    roleOptionLabel(r.Label(), r.Description),
			Selected: r.Name == selected,
		})
	}
	return out
}

// defaultRole is the group preselected when an account is created.
func (s *Server) defaultRole() string {
	roles, err := s.roles.Roles()
	if err != nil {
		return ""
	}
	for _, r := range roles {
		if r.Name == rbac.RoleEditor {
			return r.Name
		}
	}
	for _, r := range roles {
		if r.Name != rbac.RoleAdmin {
			return r.Name
		}
	}
	return ""
}

// userFormFields describes the account form. `creating` makes the password
// required instead of "leave blank to keep". The role picker is only offered to
// someone who may manage accounts; everyone else edits their own profile.
func (s *Server) userFormFields(u *auth.User, creating, canManageRoles bool) []FieldView {
	password := FieldView{
		Name:     "password",
		Label:    "Password",
		Kind:     "password",
		HelpText: "Leave blank to keep the current password.",
	}
	if creating {
		password.Required = true
		password.HelpText = "At least 8 characters — share it with the account owner over a trusted channel."
	}

	fields := []FieldView{
		{Name: "email", Label: "Email", Kind: "email", Value: u.Email, Required: true},
		{Name: "first_name", Label: "First name", Kind: "text", Value: u.FirstName},
		{Name: "last_name", Label: "Last name", Kind: "text", Value: u.LastName},
		password,
	}
	if canManageRoles {
		fields = append(fields, FieldView{
			Name:     "role",
			Label:    "Group",
			Kind:     "select",
			Options:  s.roleOptions(u.Role),
			HelpText: "What this account may do, as defined under Settings → Groups. A superuser bypasses the group entirely.",
		})
		fields = append(fields, FieldView{
			Name:     "is_active",
			Label:    "Account is active",
			Kind:     "checkbox",
			Checked:  u.IsActive,
			HelpText: "Inactive accounts cannot sign in; their content and revisions stay in place.",
		})
	}
	// Only a superuser administers accounts, so this control is always visible
	// to them — except for their own record, where changing it is refused.
	if creating || (canManageRoles && u.IsSuperuser) {
		fields = append(fields, FieldView{
			Name:     "is_superuser",
			Label:    "Superuser (full access)",
			Kind:     "checkbox",
			Checked:  u.IsSuperuser,
			HelpText: "Manages users, sites and settings regardless of the group.",
		})
	}
	return fields
}

// canManageRoles reports whether the request may assign groups: superusers and
// holders of user:manage.
func (s *Server) canManageRoles(c *gin.Context) bool {
	sess := currentSession(c)
	if sess == nil {
		return false
	}
	return sess.Superuser || s.enforcer.HasPerm(rbac.UserKey(sess.UserID), rbac.PermUserManage)
}

// roleLabels maps a stored group name to its label, so the list and detail
// responses can show "Content editor" where the row says "content_editor".
func (s *Server) roleLabels() map[string]string {
	out := map[string]string{}
	roles, err := s.roles.Roles()
	if err != nil {
		return out
	}
	for _, r := range roles {
		out[r.Name] = r.Label()
	}
	return out
}

// apiUsersList returns all users ordered by email.
func (s *Server) apiUsersList(c *gin.Context) {
	ctx := c.Request.Context()
	var users []auth.User
	if err := s.db.WithContext(ctx).Order("email ASC").Find(&users).Error; err != nil {
		apiError(c, http.StatusInternalServerError, "listing users: "+err.Error())
		return
	}
	labels := s.roleLabels()
	rows := make([]userRow, 0, len(users))
	for i := range users {
		row := userRowOf(&users[i])
		row.RoleLabel = labels[row.Role]
		rows = append(rows, row)
	}
	c.JSON(http.StatusOK, gin.H{"users": rows})
}

// apiUserNewForm returns the create form: email, password, name, group, active.
func (s *Server) apiUserNewForm(c *gin.Context) {
	u := &auth.User{IsActive: true, Role: s.defaultRole()}
	c.JSON(http.StatusOK, gin.H{"fields": s.userFormFields(u, true, true)})
}

// apiUserNew creates an account.
func (s *Server) apiUserNew(c *gin.Context) {
	var in map[string]string
	if err := c.ShouldBindJSON(&in); err != nil {
		apiError(c, http.StatusBadRequest, "invalid JSON body")
		return
	}
	email := strings.ToLower(strings.TrimSpace(in["email"]))
	password := in["password"]
	if email == "" || password == "" {
		apiError(c, http.StatusBadRequest, "Email and password are required.")
		return
	}
	role, ok := s.validRole(c, in["role"])
	if !ok {
		return
	}
	if role == "" {
		// An account created straight through the API without a group still needs
		// to be able to look around; the admin form always sends one.
		role = rbac.RoleViewer
	}
	hash, err := auth.HashPassword(password)
	if err != nil {
		apiError(c, http.StatusInternalServerError, err.Error())
		return
	}
	u := &auth.User{
		Email:        email,
		PasswordHash: hash,
		FirstName:    strings.TrimSpace(in["first_name"]),
		LastName:     strings.TrimSpace(in["last_name"]),
		Role:         role,
		IsActive:     in["is_active"] != "",
		IsSuperuser:  in["is_superuser"] != "",
	}
	if err := s.db.WithContext(c.Request.Context()).Create(u).Error; err != nil {
		apiError(c, http.StatusBadRequest, "User creation failed (email already in use?).")
		return
	}
	s.applyRole(u)
	c.JSON(http.StatusCreated, gin.H{"id": u.ID})
}

// apiUserGet returns the edit form for one account. Every signed-in user may
// open their own profile (the sidebar links to it); other accounts require
// user:manage — or the superuser flag, which the route's middleware accepts.
func (s *Server) apiUserGet(c *gin.Context) {
	u, ok := s.loadUser(c)
	if !ok {
		return
	}
	self := s.isSelf(c, u)
	manage := s.canManageRoles(c)
	if !manage && !self {
		apiError(c, http.StatusForbidden, "permission denied")
		return
	}
	detail := userDetailOf(u, self)
	detail.RoleLabel = s.roleLabels()[u.Role]
	c.JSON(http.StatusOK, gin.H{
		"user":   detail,
		"fields": s.userFormFields(u, false, manage),
	})
}

// apiUserUpdate saves an account. A submitted password replaces the stored one;
// blank keeps it. Someone editing their own profile without user:manage may
// change their name, email and password — never their group, active state or
// superuser flag.
func (s *Server) apiUserUpdate(c *gin.Context) {
	u, ok := s.loadUser(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	self := s.isSelf(c, u)
	manage := s.canManageRoles(c)
	if !manage && !self {
		apiError(c, http.StatusForbidden, "permission denied")
		return
	}
	var in map[string]string
	if err := c.ShouldBindJSON(&in); err != nil {
		apiError(c, http.StatusBadRequest, "invalid JSON body")
		return
	}

	email := strings.ToLower(strings.TrimSpace(in["email"]))
	if email == "" {
		apiError(c, http.StatusBadRequest, "Email is required.")
		return
	}
	if email != u.Email {
		var clash int64
		if err := s.db.WithContext(ctx).Model(&auth.User{}).Where("email = ? AND id <> ?", email, u.ID).Count(&clash).Error; err != nil {
			apiError(c, http.StatusInternalServerError, err.Error())
			return
		}
		if clash > 0 {
			apiError(c, http.StatusBadRequest, "Another account already uses that email.")
			return
		}
	}
	role, ok := s.validRole(c, in["role"])
	if !ok {
		return
	}
	active := in["is_active"] != ""
	superuser := u.IsSuperuser
	if _, present := in["is_superuser"]; present {
		superuser = in["is_superuser"] != ""
	}
	if !manage {
		// A profile edit submits only the profile fields; access is untouched.
		role, active, superuser = u.Role, u.IsActive, u.IsSuperuser
	}

	// Guards: an edit must never remove the last way into the admin, and nobody
	// may widen or narrow their own access.
	if self && superuser != u.IsSuperuser {
		apiError(c, http.StatusBadRequest, "You cannot change your own superuser access.")
		return
	}
	if self && !active {
		apiError(c, http.StatusBadRequest, "You cannot deactivate your own account.")
		return
	}
	if self && role != u.Role {
		apiError(c, http.StatusBadRequest, "You cannot change your own group — ask another account manager to do it.")
		return
	}
	if (u.IsSuperuser && !superuser) || (u.IsActive && !active) {
		if s.isLastActiveSuperuser(ctx, u) {
			apiError(c, http.StatusBadRequest, "At least one active superuser must remain.")
			return
		}
	}

	u.Email = email
	u.FirstName = strings.TrimSpace(in["first_name"])
	u.LastName = strings.TrimSpace(in["last_name"])
	u.Role = role
	u.IsActive = active
	u.IsSuperuser = superuser
	if pw := in["password"]; pw != "" {
		hash, err := auth.HashPassword(pw)
		if err != nil {
			apiError(c, http.StatusInternalServerError, err.Error())
			return
		}
		u.PasswordHash = hash
	}
	if err := s.db.WithContext(ctx).Save(u).Error; err != nil {
		apiError(c, http.StatusInternalServerError, err.Error())
		return
	}
	s.applyRole(u)
	// A deactivated account loses its sessions straight away.
	if !u.IsActive {
		s.sessions.DestroyUser(u.ID)
	}
	row := userRowOf(u)
	row.RoleLabel = s.roleLabels()[u.Role]
	c.JSON(http.StatusOK, gin.H{"user": row})
}

// apiUserDelete removes an account.
func (s *Server) apiUserDelete(c *gin.Context) {
	u, ok := s.loadUser(c)
	if !ok {
		return
	}
	if s.isSelf(c, u) {
		apiError(c, http.StatusBadRequest, "You cannot delete your own account.")
		return
	}
	if s.isLastActiveSuperuser(c.Request.Context(), u) {
		apiError(c, http.StatusBadRequest, "At least one active superuser must remain.")
		return
	}
	if err := s.db.WithContext(c.Request.Context()).Delete(u).Error; err != nil {
		apiError(c, http.StatusInternalServerError, err.Error())
		return
	}
	_ = s.enforcer.SetRole(rbac.UserKey(u.ID), "") // drop the stale role assignment
	s.sessions.DestroyUser(u.ID)              // and any live session
	c.Status(http.StatusNoContent)
}

// apiUserToggleActive flips the active flag. Kept for API compatibility — the
// admin UI edits the field — and guarded like the edit form.
func (s *Server) apiUserToggleActive(c *gin.Context) {
	u, ok := s.loadUser(c)
	if !ok {
		return
	}
	if s.isSelf(c, u) {
		apiError(c, http.StatusBadRequest, "You cannot deactivate your own account.")
		return
	}
	if u.IsActive && s.isLastActiveSuperuser(c.Request.Context(), u) {
		apiError(c, http.StatusBadRequest, "At least one active superuser must remain.")
		return
	}
	if err := s.db.WithContext(c.Request.Context()).Model(u).Update("is_active", !u.IsActive).Error; err != nil {
		apiError(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "User updated"})
}

// apiUserToggleSuperuser flips the superuser flag. Kept for API compatibility —
// the admin UI edits the field — and guarded like the edit form.
func (s *Server) apiUserToggleSuperuser(c *gin.Context) {
	u, ok := s.loadUser(c)
	if !ok {
		return
	}
	if s.isSelf(c, u) {
		apiError(c, http.StatusBadRequest, "You cannot change your own superuser access.")
		return
	}
	if u.IsSuperuser && s.isLastActiveSuperuser(c.Request.Context(), u) {
		apiError(c, http.StatusBadRequest, "At least one active superuser must remain.")
		return
	}
	if err := s.db.WithContext(c.Request.Context()).Model(u).Update("is_superuser", !u.IsSuperuser).Error; err != nil {
		apiError(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "User updated"})
}

// loadUser resolves :id, answering 404 when the account does not exist.
func (s *Server) loadUser(c *gin.Context) (*auth.User, bool) {
	id, ok := userParamID(c)
	if !ok {
		return nil, false
	}
	var u auth.User
	if err := s.db.WithContext(c.Request.Context()).First(&u, id).Error; err != nil {
		apiError(c, http.StatusNotFound, "user not found")
		return nil, false
	}
	return &u, true
}

// isSelf reports whether the request is about the signed-in account.
func (s *Server) isSelf(c *gin.Context, u *auth.User) bool {
	sess := currentSession(c)
	return sess != nil && sess.UserID == u.ID
}

// validRole validates the submitted group, answering 400 when it does not
// exist. An empty value means "no group" and is allowed: such an account can
// sign in but has no access.
func (s *Server) validRole(c *gin.Context, role string) (string, bool) {
	role = rbac.NormalizeRoleName(role)
	if role == "" {
		return "", true
	}
	exists, err := s.roles.RoleExists(role)
	if err != nil {
		apiError(c, http.StatusInternalServerError, err.Error())
		return "", false
	}
	if !exists {
		apiError(c, http.StatusBadRequest, "Unknown group: "+role)
		return "", false
	}
	return role, true
}

// isLastActiveSuperuser reports whether u is the only active superuser left, in
// which case deactivating, deleting or demoting it must be refused.
func (s *Server) isLastActiveSuperuser(ctx context.Context, u *auth.User) bool {
	if !u.IsSuperuser || !u.IsActive {
		return false
	}
	var others int64
	err := s.db.WithContext(ctx).
		Model(&auth.User{}).
		Where("is_superuser = ? AND is_active = ? AND id <> ?", true, true, u.ID).
		Count(&others).Error
	return err == nil && others == 0
}

// applyRole mirrors an account's stored group into the permission enforcer. It
// runs whenever a group can change and once at startup (syncRoles), so
// permissions survive restarts even though the enforcer keeps its rules in
// memory.
func (s *Server) applyRole(u *auth.User) {
	if s.enforcer == nil || u.ID == 0 {
		return
	}
	_ = s.enforcer.SetRole(rbac.UserKey(u.ID), u.Role)
}

// syncRoles loads every account's group into the enforcer at startup.
func (s *Server) syncRoles() {
	if s.enforcer == nil || s.roles == nil {
		return
	}
	assignments, err := s.roles.Assignments()
	if err != nil {
		return // e.g. the users table does not exist yet
	}
	for id, role := range assignments {
		_ = s.enforcer.SetRole(rbac.UserKey(id), role)
	}
}

func userParamID(c *gin.Context) (uint, bool) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id == 0 {
		apiError(c, http.StatusBadRequest, "invalid user id")
		return 0, false
	}
	return uint(id), true
}
