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

// roleOptions lists the assignable roles. The label carries the description, so
// the picker itself explains what each choice may do.
func roleOptions(selected string) []Option {
	names := rbac.RoleNames()
	out := make([]Option, 0, len(names))
	for _, r := range names {
		out = append(out, Option{
			Value:    r,
			Label:    strings.ToUpper(r[:1]) + r[1:] + " — " + rbac.RoleDescription(r),
			Selected: r == selected,
		})
	}
	return out
}

// userFormFields describes the account form. `creating` makes the password
// required instead of "leave blank to keep".
func userFormFields(u *auth.User, creating bool) []FieldView {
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
		{
			Name:     "role",
			Label:    "Role",
			Kind:     "select",
			Options:  roleOptions(u.Role),
			HelpText: "What this account may do. A superuser bypasses the role entirely.",
		},
		{
			Name:     "is_active",
			Label:    "Account is active",
			Kind:     "checkbox",
			Checked:  u.IsActive,
			HelpText: "Inactive accounts cannot sign in; their content and revisions stay in place.",
		},
	}
	// Only a superuser administers accounts, so this control is always visible
	// to them — except for their own record, where changing it is refused.
	if creating || u.IsSuperuser {
		fields = append(fields, FieldView{
			Name:     "is_superuser",
			Label:    "Superuser (full access)",
			Kind:     "checkbox",
			Checked:  u.IsSuperuser,
			HelpText: "Manages users, sites and settings regardless of the role.",
		})
	}
	return fields
}

// apiUsersList returns all users ordered by email.
func (s *Server) apiUsersList(c *gin.Context) {
	ctx := c.Request.Context()
	var users []auth.User
	if err := s.db.WithContext(ctx).Order("email ASC").Find(&users).Error; err != nil {
		apiError(c, http.StatusInternalServerError, "listing users: "+err.Error())
		return
	}
	rows := make([]userRow, 0, len(users))
	for i := range users {
		rows = append(rows, userRowOf(&users[i]))
	}
	c.JSON(http.StatusOK, gin.H{"users": rows})
}

// apiUserNewForm returns the create form: email, password, name, role, active.
func (s *Server) apiUserNewForm(c *gin.Context) {
	u := &auth.User{IsActive: true, Role: rbac.RoleEditor}
	c.JSON(http.StatusOK, gin.H{"fields": userFormFields(u, true)})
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
	role, ok := validRole(c, in["role"])
	if !ok {
		return
	}
	if role == "" {
		// An account created straight through the API without a role still needs
		// to be able to look around; the admin form always sends a role.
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

// apiUserGet returns the edit form for one account.
func (s *Server) apiUserGet(c *gin.Context) {
	u, ok := s.loadUser(c)
	if !ok {
		return
	}
	self := s.isSelf(c, u)
	c.JSON(http.StatusOK, gin.H{
		"user":   userDetailOf(u, self),
		"fields": userFormFields(u, false),
	})
}

// apiUserUpdate saves an account. A submitted password replaces the stored one;
// blank keeps it.
func (s *Server) apiUserUpdate(c *gin.Context) {
	u, ok := s.loadUser(c)
	if !ok {
		return
	}
	var in map[string]string
	if err := c.ShouldBindJSON(&in); err != nil {
		apiError(c, http.StatusBadRequest, "invalid JSON body")
		return
	}
	ctx := c.Request.Context()
	self := s.isSelf(c, u)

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
	role, ok := validRole(c, in["role"])
	if !ok {
		return
	}
	active := in["is_active"] != ""
	superuser := u.IsSuperuser
	if _, present := in["is_superuser"]; present {
		superuser = in["is_superuser"] != ""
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
	c.JSON(http.StatusOK, gin.H{"user": userRowOf(u)})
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
	_ = s.enforcer.SetRole(userKey(u.ID), "") // drop the stale role assignment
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

// validRole validates the submitted role, answering 400 when it is unknown. An
// empty value means "no role" and is allowed.
func validRole(c *gin.Context, role string) (string, bool) {
	role = strings.TrimSpace(role)
	if role == "" || rbac.IsRole(role) {
		return role, true
	}
	apiError(c, http.StatusBadRequest, "Unknown role: "+role)
	return "", false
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

// applyRole mirrors an account's stored role into the permission enforcer. It
// runs whenever a role can change and once at startup (syncRoles), so
// permissions survive restarts even though the enforcer keeps its rules in
// memory.
func (s *Server) applyRole(u *auth.User) {
	if s.enforcer == nil || u.ID == 0 {
		return
	}
	_ = s.enforcer.SetRole(userKey(u.ID), u.Role)
}

// syncRoles loads every account's role into the enforcer at startup.
func (s *Server) syncRoles() {
	if s.enforcer == nil {
		return
	}
	var users []auth.User
	if err := s.db.Select("id", "role").Where("role <> ?", "").Find(&users).Error; err != nil {
		return // e.g. the table does not exist yet
	}
	for i := range users {
		_ = s.enforcer.SetRole(userKey(users[i].ID), users[i].Role)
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
