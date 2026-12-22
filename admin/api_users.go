package admin

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gotailhq/gotail/core/auth"
	"github.com/gotailhq/gotail/core/hooks"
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

// userDetail is the account on the edit screen. IsSelf marks the signed-in account.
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

// accountFieldNames are the base fields, which are not offered again as a project's own.
var accountFieldNames = map[string]bool{
	"id": true, "ID": true,
	"email": true, "Email": true,
	"password": true, "password_hash": true, "PasswordHash": true,
	"first_name": true, "FirstName": true,
	"last_name": true, "LastName": true,
	"role": true, "Role": true,
	"is_active": true, "IsActive": true,
	"is_superuser": true, "IsSuperuser": true,
	"last_login_at": true, "LastLoginAt": true,
	"created_at": true, "CreatedAt": true,
	"updated_at": true, "UpdatedAt": true,
}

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

func roleOptionLabel(label, description string) string {
	if description == "" {
		return label
	}
	return label + " — " + description
}

// roleOptions lists the groups for the picker.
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

// userFormFields are the base account fields. The group and the active flag are only
// offered to somebody who may manage accounts.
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
	// Not offered for an existing account that is not a superuser.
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

// accountFormFields is the whole account form, with the fields of Config.AuthUserModel.
func (s *Server) accountFormFields(u auth.UserModel, creating, canManageRoles bool) []FieldView {
	fields := s.userFormFields(u.Base(), creating, canManageRoles)
	return append(fields, modelExtraFields(u, accountFieldNames)...)
}

// applyAccountFields writes a project's own account fields. A field missing from the body
// is emptied, or refused when it is required.
func applyAccountFields(u auth.UserModel, in map[string]string) error {
	return applyModelFields(u, in, accountFieldNames)
}

// canManageRoles reports whether the request may assign groups: superusers and
// holders of user:manage.
func (s *Server) canManageRoles(w http.ResponseWriter, r *http.Request) bool {
	sess := currentSession(r)
	if sess == nil {
		return false
	}
	return sess.Superuser || s.enforcer.HasPerm(rbac.UserKey(sess.UserID), rbac.PermUserManage)
}

// isSuperuserCaller reports whether the request comes from a superuser. user:manage is
// not enough to grant the superuser flag or to set another account's password: either
// one would let its holder become a superuser.
func (s *Server) isSuperuserCaller(r *http.Request) bool {
	sess := currentSession(r)
	return sess != nil && sess.Superuser
}

// roleLabels maps group names to their labels.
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
func (s *Server) apiUsersList(w http.ResponseWriter, r *http.Request) {
	users, err := s.users.List(r.Context(), "email ASC")
	if err != nil {
		apiError(w, http.StatusInternalServerError, "listing users: "+err.Error())
		return
	}
	labels := s.roleLabels()
	rows := make([]userRow, 0, len(users))
	for _, u := range users {
		row := userRowOf(u.Base())
		row.RoleLabel = labels[row.Role]
		rows = append(rows, row)
	}
	writeJSON(w, http.StatusOK, H{"users": rows})
}

func (s *Server) apiUserNewForm(w http.ResponseWriter, r *http.Request) {
	u := auth.NewUser()
	b := u.Base()
	b.IsActive = true
	b.Role = s.defaultRole()
	writeJSON(w, http.StatusOK, H{"fields": s.accountFormFields(u, true, true)})
}

func (s *Server) apiUserNew(w http.ResponseWriter, r *http.Request) {
	var in map[string]string
	if err := decodeJSON(r, &in); err != nil {
		apiError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	email := strings.ToLower(strings.TrimSpace(in["email"]))
	password := in["password"]
	if email == "" || password == "" {
		apiError(w, http.StatusBadRequest, "Email and password are required.")
		return
	}
	role, ok := s.validRole(w, r, in["role"])
	if !ok {
		return
	}
	if role == "" {
		// An account created without a group becomes a viewer.
		role = rbac.RoleViewer
	}
	hash, err := auth.HashPassword(password)
	if err != nil {
		apiError(w, http.StatusInternalServerError, err.Error())
		return
	}
	u := auth.NewUser()
	b := u.Base()
	b.Email = email
	b.PasswordHash = hash
	b.FirstName = strings.TrimSpace(in["first_name"])
	b.LastName = strings.TrimSpace(in["last_name"])
	b.Role = role
	b.IsActive = in["is_active"] != ""
	// user:manage creates accounts, but only a superuser creates superusers.
	b.IsSuperuser = in["is_superuser"] != "" && s.isSuperuserCaller(r)
	if err := applyAccountFields(u, in); err != nil {
		apiError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.users.Create(r.Context(), u); err != nil {
		apiError(w, http.StatusBadRequest, "User creation failed (email already in use?).")
		return
	}
	s.applyRole(b)
	hooks.Fire(r.Context(), hooks.HookAfterSave, u)
	writeJSON(w, http.StatusCreated, H{"id": b.ID})
}

// apiUserGet returns an account and its edit form. Any but your own needs user:manage.
func (s *Server) apiUserGet(w http.ResponseWriter, r *http.Request) {
	u, ok := s.loadUser(w, r)
	if !ok {
		return
	}
	self := s.isSelf(w, r, u.Base().ID)
	manage := s.canManageRoles(w, r)
	if !manage && !self {
		apiError(w, http.StatusForbidden, "permission denied")
		return
	}
	detail := userDetailOf(u.Base(), self)
	detail.RoleLabel = s.roleLabels()[detail.Role]
	writeJSON(w, http.StatusOK, H{
		"user":   detail,
		"fields": s.accountFormFields(u, false, manage),
	})
}

// apiUserUpdate saves an account; a blank password keeps the stored one. Without
// user:manage only your own profile is editable, and never your group or other access.
func (s *Server) apiUserUpdate(w http.ResponseWriter, r *http.Request) {
	u, ok := s.loadUser(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	b := u.Base()
	self := s.isSelf(w, r, b.ID)
	manage := s.canManageRoles(w, r)
	if !manage && !self {
		apiError(w, http.StatusForbidden, "permission denied")
		return
	}
	var in map[string]string
	if err := decodeJSON(r, &in); err != nil {
		apiError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}

	email := strings.ToLower(strings.TrimSpace(in["email"]))
	if email == "" {
		apiError(w, http.StatusBadRequest, "Email is required.")
		return
	}
	if email != b.Email {
		clash, err := s.users.Count(ctx, "email = ? AND id <> ?", email, b.ID)
		if err != nil {
			apiError(w, http.StatusInternalServerError, err.Error())
			return
		}
		if clash > 0 {
			apiError(w, http.StatusBadRequest, "Another account already uses that email.")
			return
		}
	}
	role, ok := s.validRole(w, r, in["role"])
	if !ok {
		return
	}
	active := in["is_active"] != ""
	superuser := b.IsSuperuser
	if _, present := in["is_superuser"]; present {
		superuser = in["is_superuser"] != ""
	}
	if !manage {
		// A profile edit submits only the profile fields; access is untouched.
		role, active, superuser = b.Role, b.IsActive, b.IsSuperuser
	}

	// See isSuperuserCaller for this check and the next.
	if superuser != b.IsSuperuser && !s.isSuperuserCaller(r) {
		apiError(w, http.StatusForbidden, "Only a superuser can change superuser access.")
		return
	}
	if in["password"] != "" && !self && !s.isSuperuserCaller(r) {
		apiError(w, http.StatusForbidden, "Only a superuser can set another account's password.")
		return
	}

	// The last way into the admin must stay, and nobody may change their own access.
	if self && superuser != b.IsSuperuser {
		apiError(w, http.StatusBadRequest, "You cannot change your own superuser access.")
		return
	}
	if self && !active {
		apiError(w, http.StatusBadRequest, "You cannot deactivate your own account.")
		return
	}
	if self && role != b.Role {
		apiError(w, http.StatusBadRequest, "You cannot change your own group — ask another account manager to do it.")
		return
	}
	if (b.IsSuperuser && !superuser) || (b.IsActive && !active) {
		if s.isLastActiveSuperuser(ctx, u) {
			apiError(w, http.StatusBadRequest, "At least one active superuser must remain.")
			return
		}
	}

	b.Email = email
	b.FirstName = strings.TrimSpace(in["first_name"])
	b.LastName = strings.TrimSpace(in["last_name"])
	b.Role = role
	b.IsActive = active
	b.IsSuperuser = superuser
	passwordChanged := false
	if pw := in["password"]; pw != "" {
		hash, err := auth.HashPassword(pw)
		if err != nil {
			apiError(w, http.StatusInternalServerError, err.Error())
			return
		}
		b.PasswordHash = hash
		passwordChanged = true
	}
	if err := applyAccountFields(u, in); err != nil {
		apiError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.users.Save(ctx, u); err != nil {
		apiError(w, http.StatusInternalServerError, err.Error())
		return
	}
	hooks.Fire(ctx, hooks.HookAfterSave, u)
	s.applyRole(b)
	if !b.IsActive {
		s.sessions.DestroyUser(b.ID)
	}
	if passwordChanged {
		// Other sessions of this account end, because they are tied to the old password.
		// The one making the change is bound to the new password, so that it goes on.
		if sess := currentSession(r); sess != nil && sess.UserID == b.ID {
			s.sessions.UpdateAuthKey(sess.Token, b.ID)
		}
	}
	row := userRowOf(b)
	row.RoleLabel = s.roleLabels()[b.Role]
	writeJSON(w, http.StatusOK, H{"user": row})
}

func (s *Server) apiUserDelete(w http.ResponseWriter, r *http.Request) {
	u, ok := s.loadUser(w, r)
	if !ok {
		return
	}
	b := u.Base()
	if s.isSelf(w, r, b.ID) {
		apiError(w, http.StatusBadRequest, "You cannot delete your own account.")
		return
	}
	if s.isLastActiveSuperuser(r.Context(), u) {
		apiError(w, http.StatusBadRequest, "At least one active superuser must remain.")
		return
	}
	if err := s.users.Delete(r.Context(), b.ID); err != nil {
		apiError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.enforcer.SetRole(rbac.UserKey(b.ID), "") // drop the stale role assignment
	s.sessions.DestroyUser(b.ID)               // and any live session
	s.roles.BumpPolicies(r.Context())
	hooks.Fire(r.Context(), hooks.HookAfterDelete, u)
	w.WriteHeader(http.StatusNoContent)
}

// apiUserToggleActive flips the active flag. The admin's own screens do not use it.
func (s *Server) apiUserToggleActive(w http.ResponseWriter, r *http.Request) {
	u, ok := s.loadUser(w, r)
	if !ok {
		return
	}
	b := u.Base()
	if s.isSelf(w, r, b.ID) {
		apiError(w, http.StatusBadRequest, "You cannot deactivate your own account.")
		return
	}
	if b.IsActive && s.isLastActiveSuperuser(r.Context(), u) {
		apiError(w, http.StatusBadRequest, "At least one active superuser must remain.")
		return
	}
	if !s.setAccountFlag(w, r, u, "is_active", !b.IsActive) {
		return
	}
	writeJSON(w, http.StatusOK, H{"message": "User updated"})
}

// apiUserToggleSuperuser flips the superuser flag. The admin's own screens do not use it.
func (s *Server) apiUserToggleSuperuser(w http.ResponseWriter, r *http.Request) {
	u, ok := s.loadUser(w, r)
	if !ok {
		return
	}
	b := u.Base()
	if s.isSelf(w, r, b.ID) {
		apiError(w, http.StatusBadRequest, "You cannot change your own superuser access.")
		return
	}
	// user:manage is not enough (see isSuperuserCaller).
	if !s.isSuperuserCaller(r) {
		apiError(w, http.StatusForbidden, "Only a superuser can change superuser access.")
		return
	}
	if b.IsSuperuser && s.isLastActiveSuperuser(r.Context(), u) {
		apiError(w, http.StatusBadRequest, "At least one active superuser must remain.")
		return
	}
	if !s.setAccountFlag(w, r, u, "is_superuser", !b.IsSuperuser) {
		return
	}
	writeJSON(w, http.StatusOK, H{"message": "User updated"})
}

// setAccountFlag stores one flag of an account, or answers with an error.
func (s *Server) setAccountFlag(w http.ResponseWriter, r *http.Request, u auth.UserModel, flag string, value bool) bool {
	b := u.Base()
	switch flag {
	case "is_active":
		b.IsActive = value
	case "is_superuser":
		b.IsSuperuser = value
	}
	if err := s.users.Save(r.Context(), u); err != nil {
		apiError(w, http.StatusInternalServerError, err.Error())
		return false
	}
	return true
}

// loadUser resolves :id, answering 404 when the account does not exist.
func (s *Server) loadUser(w http.ResponseWriter, r *http.Request) (auth.UserModel, bool) {
	id, ok := userParamID(w, r)
	if !ok {
		return nil, false
	}
	u, err := s.users.ByID(r.Context(), id)
	if err != nil {
		apiError(w, http.StatusNotFound, "user not found")
		return nil, false
	}
	return u, true
}

func (s *Server) isSelf(w http.ResponseWriter, r *http.Request, id uint) bool {
	sess := currentSession(r)
	return sess != nil && sess.UserID == id
}

// validRole checks that the submitted group exists. An empty value means no group.
func (s *Server) validRole(w http.ResponseWriter, r *http.Request, role string) (string, bool) {
	role = rbac.NormalizeRoleName(role)
	if role == "" {
		return "", true
	}
	exists, err := s.roles.RoleExists(role)
	if err != nil {
		apiError(w, http.StatusInternalServerError, err.Error())
		return "", false
	}
	if !exists {
		apiError(w, http.StatusBadRequest, "Unknown group: "+role)
		return "", false
	}
	return role, true
}

// isLastActiveSuperuser reports whether u is the only active superuser left.
func (s *Server) isLastActiveSuperuser(ctx context.Context, u auth.UserModel) bool {
	b := u.Base()
	if !b.IsSuperuser || !b.IsActive {
		return false
	}
	others, err := s.users.Count(ctx, "is_superuser = ? AND is_active = ? AND id <> ?", true, true, b.ID)
	return err == nil && others == 0
}

// applyRole copies an account's group into the enforcer, which keeps its rules in memory.
func (s *Server) applyRole(u *auth.User) {
	if s.enforcer == nil || u.ID == 0 {
		return
	}
	s.enforcer.SetRole(rbac.UserKey(u.ID), u.Role)
	s.roles.BumpPolicies(context.Background())
}

// syncRoles copies the group of every account that has one into the enforcer.
func (s *Server) syncRoles() {
	if s.enforcer == nil || s.roles == nil {
		return
	}
	assignments, err := s.roles.Assignments()
	if err != nil {
		return // e.g. the users table does not exist yet
	}
	for id, role := range assignments {
		s.enforcer.SetRole(rbac.UserKey(id), role)
	}
}

func userParamID(w http.ResponseWriter, r *http.Request) (uint, bool) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || id == 0 {
		apiError(w, http.StatusBadRequest, "invalid user id")
		return 0, false
	}
	return uint(id), true
}
