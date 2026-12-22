package admin

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"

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
	userRow
	IsSelf  bool `json:"is_self"`
	CanEdit bool `json:"can_edit"`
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

func userRowOf(u *auth.User, groupLabels map[string]string) userRow {
	return userRow{
		ID:          u.ID,
		Email:       u.Email,
		Name:        displayName(u),
		Role:        u.Role,
		RoleLabel:   groupLabels[u.Role],
		IsActive:    u.IsActive,
		IsSuperuser: u.IsSuperuser,
		LastLoginAt: fmtTime(u.LastLoginAt),
		CreatedAt:   fmtTime(&u.CreatedAt),
	}
}

func roleOptionLabel(label, description string) string {
	if description == "" {
		return label
	}
	return label + " — " + description
}

// roleOptions lists the groups that the caller may assign, and the selected one.
func (s *Server) roleOptions(r *http.Request, selected string) []Option {
	out := []Option{{Value: "", Label: "— No group —", Selected: selected == ""}}
	roles, err := s.roles.Roles()
	if err != nil {
		return out
	}
	for _, role := range roles {
		if role.Name != selected && len(s.beyondCaller(r, role.Permissions)) > 0 {
			continue
		}
		out = append(out, Option{
			Value:    role.Name,
			Label:    roleOptionLabel(role.Label(), role.Description),
			Selected: role.Name == selected,
		})
	}
	return out
}

// defaultRole is the group preselected when an account is created.
func (s *Server) defaultRole(r *http.Request) string {
	first := ""
	for _, o := range s.roleOptions(r, "") {
		if o.Value == rbac.RoleEditor {
			return o.Value
		}
		if first == "" && o.Value != rbac.RoleAdmin {
			first = o.Value
		}
	}
	return first
}

// accountFormFields is the whole account form, with the fields of Config.AuthUserModel.
// The group and the flags are only offered to somebody who may change them.
func (s *Server) accountFormFields(r *http.Request, m auth.UserModel) []FieldView {
	u := m.Base()
	creating := u.ID == 0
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
	if s.can(r, rbac.PermUserManage) {
		fields = append(fields, FieldView{
			Name:     "role",
			Label:    "Group",
			Kind:     "select",
			Options:  s.roleOptions(r, u.Role),
			HelpText: "What this account may do, as defined under Settings → Groups. A superuser bypasses the group entirely.",
		}, FieldView{
			Name:     "is_active",
			Label:    "Account is active",
			Kind:     "checkbox",
			Checked:  u.IsActive,
			HelpText: "Inactive accounts cannot sign in; their content and revisions stay in place.",
		})
	}
	if s.isSuperuserCaller(r) && !s.isSelf(r, u.ID) {
		fields = append(fields, FieldView{
			Name:     "is_superuser",
			Label:    "Superuser (full access)",
			Kind:     "checkbox",
			Checked:  u.IsSuperuser,
			HelpText: "Manages users, sites and settings regardless of the group.",
		})
	}
	return append(fields, modelExtraFields(m, accountFieldNames)...)
}

// isSuperuserCaller reports whether the request comes from a superuser. user:manage is
// not enough to grant the superuser flag or to set another account's password: either
// one would let its holder become a superuser.
func (s *Server) isSuperuserCaller(r *http.Request) bool {
	sess := currentSession(r)
	return sess != nil && sess.Superuser
}

// mayEdit is true for one's own account and, with user:manage, for all but superusers.
func (s *Server) mayEdit(r *http.Request, u *auth.User) bool {
	return s.isSelf(r, u.ID) || s.isSuperuserCaller(r) || (!u.IsSuperuser && s.can(r, rbac.PermUserManage))
}

func (s *Server) refuseEdit(w http.ResponseWriter, r *http.Request) {
	reason := "permission denied"
	if s.can(r, rbac.PermUserManage) {
		reason = "Only a superuser can change a superuser's account."
	}
	apiError(w, http.StatusForbidden, reason)
}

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

func (s *Server) apiUsersList(w http.ResponseWriter, r *http.Request) {
	users, err := s.users.List(r.Context(), "email ASC")
	if err != nil {
		apiError(w, http.StatusInternalServerError, "listing users: "+err.Error())
		return
	}
	labels := s.roleLabels()
	rows := make([]userRow, 0, len(users))
	for _, u := range users {
		rows = append(rows, userRowOf(u.Base(), labels))
	}
	writeJSON(w, http.StatusOK, H{"users": rows})
}

func (s *Server) apiUserNewForm(w http.ResponseWriter, r *http.Request) {
	u := auth.NewUser()
	u.Base().Role = s.defaultRole(r)
	writeJSON(w, http.StatusOK, H{"fields": s.accountFormFields(r, u)})
}

func (s *Server) apiUserNew(w http.ResponseWriter, r *http.Request) {
	u := auth.NewUser()
	if s.saveAccount(w, r, u) {
		writeJSON(w, http.StatusCreated, H{"id": u.Base().ID})
	}
}

// apiUserGet returns an account and its edit form. Any but your own needs user:manage.
func (s *Server) apiUserGet(w http.ResponseWriter, r *http.Request) {
	u, ok := s.loadUser(w, r)
	if !ok {
		return
	}
	self := s.isSelf(r, u.Base().ID)
	if !self && !s.can(r, rbac.PermUserManage) {
		apiError(w, http.StatusForbidden, "permission denied")
		return
	}
	detail := userDetail{userRow: userRowOf(u.Base(), s.roleLabels()), IsSelf: self, CanEdit: s.mayEdit(r, u.Base())}
	fields := []FieldView{}
	if detail.CanEdit {
		fields = s.accountFormFields(r, u)
	}
	writeJSON(w, http.StatusOK, H{"user": detail, "fields": fields})
}

// apiUserUpdate saves an account. Without user:manage only your own profile is editable.
func (s *Server) apiUserUpdate(w http.ResponseWriter, r *http.Request) {
	u, ok := s.loadUser(w, r)
	if !ok {
		return
	}
	if !s.mayEdit(r, u.Base()) {
		s.refuseEdit(w, r)
		return
	}
	if s.saveAccount(w, r, u) {
		writeJSON(w, http.StatusOK, H{"user": userRowOf(u.Base(), s.roleLabels())})
	}
}

// saveAccount puts the submitted form into u and stores it, or answers with the reason why
// not. A value that was not sent stays as it is, and so does a blank password.
func (s *Server) saveAccount(w http.ResponseWriter, r *http.Request, u auth.UserModel) bool {
	refuse := func(status int, reason string) bool {
		apiError(w, status, reason)
		return false
	}
	var in map[string]string
	if !readJSON(w, r, &in) {
		return false
	}
	text := func(key, current string) string {
		if v, sent := in[key]; sent {
			return strings.TrimSpace(v)
		}
		return current
	}
	flag := func(key string, current bool) bool {
		if v, sent := in[key]; sent {
			return boolValue(v)
		}
		return current
	}

	ctx, b := r.Context(), u.Base()
	creating, self := b.ID == 0, s.isSelf(r, b.ID)
	email, password := auth.NormalizeEmail(text("email", b.Email)), in["password"]
	role, active, superuser := b.Role, b.IsActive, b.IsSuperuser
	if s.can(r, rbac.PermUserManage) {
		role = rbac.NormalizeRoleName(text("role", role))
		active = flag("is_active", active)
		superuser = flag("is_superuser", superuser)
	}
	switch {
	case email == "":
		return refuse(http.StatusBadRequest, "Email is required.")
	case creating && password == "":
		return refuse(http.StatusBadRequest, "Password is required.")
	case password != "" && passwordProblem(password) != "":
		return refuse(http.StatusBadRequest, passwordProblem(password))
	case superuser != b.IsSuperuser && !s.isSuperuserCaller(r):
		return refuse(http.StatusForbidden, "Only a superuser can change superuser access.")
	case password != "" && !creating && !self && !s.isSuperuserCaller(r):
		return refuse(http.StatusForbidden, "Only a superuser can set another account's password.")
	case self && superuser != b.IsSuperuser:
		return refuse(http.StatusBadRequest, "You cannot change your own superuser access.")
	case self && !active:
		return refuse(http.StatusBadRequest, "You cannot deactivate your own account.")
	case self && role != b.Role:
		return refuse(http.StatusBadRequest, "You cannot change your own group — ask another account manager to do it.")
	case !(superuser && active) && s.isLastActiveSuperuser(ctx, u):
		return refuse(http.StatusBadRequest, "At least one active superuser must remain.")
	}
	if role != b.Role && !s.mayAssign(w, r, role) {
		return false
	}

	b.Email = email
	b.FirstName = text("first_name", b.FirstName)
	b.LastName = text("last_name", b.LastName)
	b.Role, b.IsActive, b.IsSuperuser = role, active, superuser
	if password != "" {
		hash, err := auth.HashPassword(password)
		if err != nil {
			return refuse(http.StatusInternalServerError, err.Error())
		}
		b.PasswordHash = hash
	}
	if err := bindForm(reflect.ValueOf(u), in, accountFieldNames, false); err != nil {
		formError(w, err)
		return false
	}
	if err := hooks.Fire(ctx, hooks.HookBeforeSave, u); err != nil {
		saveError(w, err, http.StatusInternalServerError)
		return false
	}
	store := s.users.Save
	if creating {
		store = s.users.Create
	}
	if err := store(ctx, u); err != nil {
		if taken, _ := s.users.Count(ctx, "email = ? AND id <> ?", email, b.ID); taken > 0 {
			return refuse(http.StatusBadRequest, "Another account already uses that email.")
		}
		return refuse(http.StatusInternalServerError, err.Error())
	}
	hooks.Fire(ctx, hooks.HookAfterSave, u)
	if !active {
		s.sessions.DestroyUser(b.ID)
	}
	if password != "" && self {
		// A new password ends every session of the account but this one.
		s.sessions.UpdateAuthKey(currentSession(r).Token, b.ID)
	}
	return true
}

func (s *Server) apiUserDelete(w http.ResponseWriter, r *http.Request) {
	u, ok := s.loadUser(w, r)
	if !ok {
		return
	}
	b := u.Base()
	if s.isSelf(r, b.ID) {
		apiError(w, http.StatusBadRequest, "You cannot delete your own account.")
		return
	}
	if !s.mayEdit(r, b) {
		s.refuseEdit(w, r)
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
	s.sessions.DestroyUser(b.ID)
	hooks.Fire(r.Context(), hooks.HookAfterDelete, u)
	w.WriteHeader(http.StatusNoContent)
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

func (s *Server) isSelf(r *http.Request, id uint) bool {
	sess := currentSession(r)
	return sess != nil && sess.UserID == id
}

// mayAssign checks that the group exists and grants nothing the caller does not hold.
func (s *Server) mayAssign(w http.ResponseWriter, r *http.Request, name string) bool {
	if name == "" {
		return true
	}
	role, err := s.roles.Role(name)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		apiError(w, http.StatusBadRequest, "Unknown group: "+name)
		return false
	}
	if err != nil {
		apiError(w, http.StatusInternalServerError, err.Error())
		return false
	}
	if len(s.beyondCaller(r, role.Permissions)) > 0 {
		apiError(w, http.StatusForbidden, "You can only assign a group whose permissions you hold yourself.")
		return false
	}
	return true
}

// isLastActiveSuperuser reports whether u is the only active superuser left.
func (s *Server) isLastActiveSuperuser(ctx context.Context, u auth.UserModel) bool {
	b := u.Base()
	if !b.IsSuperuser || !b.IsActive {
		return false
	}
	others, err := s.users.Count(ctx, "is_superuser = ? AND is_active = ? AND id <> ?", true, true, b.ID)
	return err != nil || others == 0
}

func userParamID(w http.ResponseWriter, r *http.Request) (uint, bool) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || id == 0 {
		apiError(w, http.StatusBadRequest, "invalid user id")
		return 0, false
	}
	return uint(id), true
}
