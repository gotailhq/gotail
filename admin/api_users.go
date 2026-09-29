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

// accountFieldNames are the names the account form owns: the base fields every
// account has (see core/auth.User), in both their JSON and their Go spelling,
// plus the password, which exists only on the form. A project's model is read
// for the fields it adds, and one that shadows a base field — by redeclaring
// `Email`, say — is left to the base definition rather than rendered and written
// twice.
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

// accountFormFields is the whole account form: the fields every account has,
// followed by the fields the registered account model adds. A project that
// brought its own model (Config.AuthUserModel) therefore edits it on the same
// screens, in the same form language, without writing a form — its extra fields
// are rendered by the same reflective builder pages and snippets use, and the
// names the base account form owns are skipped so nothing is offered twice.
func (s *Server) accountFormFields(u auth.UserModel, creating, canManageRoles bool) []FieldView {
	fields := s.userFormFields(u.Base(), creating, canManageRoles)
	return append(fields, modelExtraFields(u, accountFieldNames)...)
}

// applyAccountFields writes the project's own account fields from a submitted
// body onto the model, leaving the base fields to the handler that owns them.
// It runs for every account save, so a required field the project declared is
// enforced even when the body omits it entirely.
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

// isSuperuserCaller reports whether the request comes from a superuser.
//
// Holding user:manage is not the same thing. That permission administers
// accounts — creating them, naming them, putting them in groups — and it used to
// reach the superuser flag and other people's passwords as well, which made the
// permission a way to take the site over rather than to run it. The flag is the
// one thing that bypasses groups entirely, so only someone who already holds it
// can hand it out.
func (s *Server) isSuperuserCaller(r *http.Request) bool {
	sess := currentSession(r)
	return sess != nil && sess.Superuser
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

// apiUsersList returns all users ordered by email. The columns are the ones
// every account has; a project's own fields are edited on the account screen.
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

// apiUserNewForm returns the create form: email, password, name, group, active,
// and whatever fields the project's account model adds.
func (s *Server) apiUserNewForm(w http.ResponseWriter, r *http.Request) {
	u := auth.NewUser()
	b := u.Base()
	b.IsActive = true
	b.Role = s.defaultRole()
	writeJSON(w, http.StatusOK, H{"fields": s.accountFormFields(u, true, true)})
}

// apiUserNew creates an account.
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
		// An account created straight through the API without a group still needs
		// to be able to look around; the admin form always sends one.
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
	// Same rule as an edit: user:manage creates accounts, a superuser creates
	// superusers. Without this, the permission could mint one instead.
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

// apiUserGet returns the edit form for one account. Every signed-in user may
// open their own profile (the sidebar links to it); other accounts require
// user:manage — or the superuser flag, which the route's middleware accepts.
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

// apiUserUpdate saves an account. A submitted password replaces the stored one;
// blank keeps it. Someone editing their own profile without user:manage may
// change their name, email and password — never their group, active state or
// superuser flag.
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

	// The superuser flag is not user:manage's to give. That permission runs
	// accounts — creating them, naming them, putting them in groups. The flag is
	// what bypasses groups entirely, so handing it out is a different act, and
	// one that used to be reachable from here: with it, "can manage users" meant
	// "can tick this box on a second account and sign into it".
	if superuser != b.IsSuperuser && !s.isSuperuserCaller(r) {
		apiError(w, http.StatusForbidden, "Only a superuser can change superuser access.")
		return
	}
	// A password is the other half of the same act: setting someone else's needs
	// no old password and no confirmation, so it is a superuser's to do as well.
	// Anyone may still set their own — that is what the profile screen is for.
	if in["password"] != "" && !self && !s.isSuperuserCaller(r) {
		apiError(w, http.StatusForbidden, "Only a superuser can set another account's password.")
		return
	}

	// Guards: an edit must never remove the last way into the admin, and nobody
	// may widen or narrow their own access.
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
	// passwordChanged records that a new password was saved, so the sessions this
	// invalidates can be handled after the write succeeds.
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
	// A deactivated account loses its sessions straight away.
	if !b.IsActive {
		s.sessions.DestroyUser(b.ID)
	}
	if passwordChanged {
		// Every session this account holds was created under the old password, so
		// all of them are now invalid and will be refused, and deleted, as each is
		// next presented. The exception is the session making the change: whoever
		// just set the password is standing on the screen they set it on, so their
		// own session is rebound to the new password instead of being ended.
		//
		// This does nothing for the common case of a manager resetting someone
		// else's password: the caller's session belongs to the manager, so it is
		// untouched, and the account being edited loses every session it had.
		if sess := currentSession(r); sess != nil && sess.UserID == b.ID {
			s.sessions.UpdateAuthKey(sess.Token, b.ID)
		}
	}
	row := userRowOf(b)
	row.RoleLabel = s.roleLabels()[b.Role]
	writeJSON(w, http.StatusOK, H{"user": row})
}

// apiUserDelete removes an account.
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
	s.roles.BumpPolicies(r.Context())          // the other instances must drop it too
	hooks.Fire(r.Context(), hooks.HookAfterDelete, u)
	w.WriteHeader(http.StatusNoContent)
}

// apiUserToggleActive flips the active flag. Kept for API compatibility — the
// admin UI edits the field — and guarded like the edit form.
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

// apiUserToggleSuperuser flips the superuser flag. Kept for API compatibility —
// the admin UI edits the field — and guarded like the edit form.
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
	// The flag is a superuser's to hand out, not user:manage's (see apiUserUpdate).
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

// setAccountFlag flips one boolean on an account and stores it, whichever model
// accounts live in. It reports whether the write went through, having already
// answered the request when it did not.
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

// isSelf reports whether the request is about the signed-in account.
func (s *Server) isSelf(w http.ResponseWriter, r *http.Request, id uint) bool {
	sess := currentSession(r)
	return sess != nil && sess.UserID == id
}

// validRole validates the submitted group, answering 400 when it does not
// exist. An empty value means "no group" and is allowed: such an account can
// sign in but has no access.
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

// isLastActiveSuperuser reports whether u is the only active superuser left, in
// which case deactivating, deleting or demoting it must be refused.
func (s *Server) isLastActiveSuperuser(ctx context.Context, u auth.UserModel) bool {
	b := u.Base()
	if !b.IsSuperuser || !b.IsActive {
		return false
	}
	others, err := s.users.Count(ctx, "is_superuser = ? AND is_active = ? AND id <> ?", true, true, b.ID)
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
	s.enforcer.SetRole(rbac.UserKey(u.ID), u.Role)
	s.roles.BumpPolicies(context.Background())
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
