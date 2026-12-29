package admin

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strings"

	"gorm.io/gorm"

	"gotail.org/core/auth"
	"gotail.org/core/hooks"
	"gotail.org/core/rbac"
	"gotail.org/internal/refusal"
	"gotail.org/internal/rowlock"
)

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

// zoneName is what the name of a time zone looks like. The browser knows which there are: a server
// without tzdata does not.
var zoneName = regexp.MustCompile(`^[A-Za-z0-9_+/-]{0,64}$`)

// userDetail is the account on the edit screen. IsSelf marks the signed-in account.
type userDetail struct {
	userRow
	IsSelf  bool `json:"is_self"`
	CanEdit bool `json:"can_edit"`
}

func displayName(u *auth.User) string { return strings.TrimSpace(u.FirstName + " " + u.LastName) }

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
		HelpText: "Leave it empty to keep the current one.",
	}
	if creating {
		password.Required = true
		password.HelpText = "At least 8 characters."
	}

	fields := []FieldView{
		{Name: "email", Label: "Email", Kind: "email", Value: u.Email, Required: true},
		{Name: "first_name", Label: "First name", Kind: "text", Value: u.FirstName},
		{Name: "last_name", Label: "Last name", Kind: "text", Value: u.LastName},
	}
	if creating || s.isSelf(r, u.ID) || s.isSuperuserCaller(r) {
		fields = append(fields, password)
	}
	if s.isSelf(r, u.ID) {
		fields = append(fields, FieldView{Name: "time_zone", Label: "Time zone", Kind: "timezone", Value: u.TimeZone})
	}
	if s.can(r, rbac.PermUserManage) && !s.isSelf(r, u.ID) {
		fields = append(fields, FieldView{
			Name:     "role",
			Label:    "Group",
			Kind:     "select",
			Options:  s.roleOptions(r, u.Role),
			HelpText: "Decides what the account may do. A superuser may do everything, whatever the group.",
		}, FieldView{
			Name:     "is_active",
			Label:    "Account is active",
			Kind:     "checkbox",
			Checked:  u.IsActive,
			HelpText: "Switch it off to keep somebody from signing in. What they wrote stays.",
		})
	}
	if s.isSuperuserCaller(r) && !s.isSelf(r, u.ID) {
		fields = append(fields, FieldView{
			Name:     "is_superuser",
			Label:    "Superuser (full access)",
			Kind:     "checkbox",
			Checked:  u.IsSuperuser,
			HelpText: "May do everything, whatever the group.",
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
	p := parseListPaging(r)
	users, total, err := s.users.Search(r.Context(), p.Query, p.PerPage, (p.Page-1)*p.PerPage)
	if err != nil {
		s.fail(w, r, "listing users", err)
		return
	}
	labels := s.roleLabels()
	rows := make([]userRow, 0, len(users))
	for _, u := range users {
		rows = append(rows, userRowOf(u.Base(), labels))
	}
	writeJSON(w, http.StatusOK, H{"users": rows, "total": total, "page": p.Page, "per_page": effectivePerPage(p, total)})
}

func (s *Server) apiUserNewForm(w http.ResponseWriter, r *http.Request) {
	u := auth.NewUser()
	u.Base().Role = s.defaultRole(r)
	writeJSON(w, http.StatusOK, H{"fields": s.accountFormFields(r, u)})
}

func (s *Server) apiUserNew(w http.ResponseWriter, r *http.Request) {
	var in map[string]string
	if !s.readJSON(w, r, &in) {
		return
	}
	u := auth.NewUser()
	if s.saveAccount(w, r, u, in) {
		auditObject(r, "account", u.Base().ID, u.Base().Email)
		writeJSON(w, http.StatusCreated, H{"id": u.Base().ID})
	}
}

// apiUserGet returns an account and its edit form. Any but your own needs user:view.
func (s *Server) apiUserGet(w http.ResponseWriter, r *http.Request) {
	u, ok := s.loadUser(w, r)
	if !ok {
		return
	}
	self := s.isSelf(r, u.Base().ID)
	if !self && !s.can(r, rbac.PermUserView) {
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
	var in map[string]string
	if !s.readJSON(w, r, &in) {
		return
	}
	u, ok := s.loadUser(w, r) // after the form, which can take long to arrive
	if !ok {
		return
	}
	if !s.mayEdit(r, u.Base()) {
		s.refuseEdit(w, r)
		return
	}
	if s.saveAccount(w, r, u, in) {
		writeJSON(w, http.StatusOK, H{"user": userRowOf(u.Base(), s.roleLabels())})
	}
}

// saveAccount puts the submitted form into u and stores it, or answers with the reason why
// not. A value that was not sent stays as it is, and so does a blank password.
func (s *Server) saveAccount(w http.ResponseWriter, r *http.Request, u auth.UserModel, in map[string]string) bool {
	refuse := func(status int, field, reason string) bool {
		apiFieldError(w, status, reason, field)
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
			return ticked(v)
		}
		return current
	}

	ctx, b, before := r.Context(), u.Base(), *u.Base()
	read, err := columnValues(s.DB, u)
	if err != nil {
		s.fail(w, r, "reading an account", err)
		return false
	}
	creating, self := b.ID == 0, s.isSelf(r, b.ID)
	email, password := auth.NormalizeEmail(text("email", b.Email)), in["password"]
	zone := b.TimeZone
	if self {
		zone = text("time_zone", zone)
	}
	role, active, superuser := b.Role, b.IsActive, b.IsSuperuser
	if s.can(r, rbac.PermUserManage) {
		role = rbac.NormalizeRoleName(text("role", role))
		active = flag("is_active", active)
		superuser = flag("is_superuser", superuser)
	}
	switch {
	case !auth.ValidEmail(email):
		return refuse(http.StatusBadRequest, "email", noEmail)
	case creating && password == "":
		return refuse(http.StatusBadRequest, "password", "Password is required.")
	case password != "" && passwordProblem(password) != "":
		return refuse(http.StatusBadRequest, "password", passwordProblem(password))
	case !zoneName.MatchString(zone):
		return refuse(http.StatusBadRequest, "time_zone", "There is no such time zone.")
	case superuser != b.IsSuperuser && !s.isSuperuserCaller(r):
		return refuse(http.StatusForbidden, "is_superuser", "Only a superuser can change superuser access.")
	case password != "" && !creating && !self && !s.isSuperuserCaller(r):
		return refuse(http.StatusForbidden, "password", "Only a superuser can set another account's password.")
	case self && superuser != b.IsSuperuser:
		return refuse(http.StatusBadRequest, "is_superuser", "You cannot change your own superuser access.")
	case self && !active:
		return refuse(http.StatusBadRequest, "is_active", "You cannot deactivate your own account.")
	case self && role != b.Role:
		return refuse(http.StatusBadRequest, "role", "You cannot change your own group — ask another account manager to do it.")
	}
	if role != b.Role && !s.mayAssign(w, r, role) {
		return false
	}

	b.Email = email
	b.FirstName = text("first_name", b.FirstName)
	b.LastName = text("last_name", b.LastName)
	b.TimeZone = zone
	b.Role, b.IsActive, b.IsSuperuser = role, active, superuser
	if password != "" {
		hash, err := auth.HashPassword(password)
		if err != nil {
			s.fail(w, r, "hashing a password", err)
			return false
		}
		b.PasswordHash = hash
	}
	s.referToImages(r, u, in)
	if err := bindForm(u, in, accountFieldNames, false); err != nil {
		s.saveError(w, r, err)
		return false
	}
	if err := hooks.Fire(ctx, hooks.HookBeforeSave, u); err != nil {
		s.saveError(w, r, err)
		return false
	}
	err = s.withGroup(ctx, role, role != before.Role, func(db *gorm.DB) error {
		if creating {
			return keepZeros(db, u, func() error { return auth.NewUserStore(db).Create(ctx, u) })
		}
		return s.changeAccount(db, r, before, func(users *auth.UserStore, now auth.UserModel) error {
			if err := keepOthers(db, u, now, read); err != nil {
				return err
			}
			return users.Save(ctx, u)
		})
	})
	if err != nil {
		s.saveError(w, r, err)
		return false
	}
	if password != "" && self {
		// A new password ends every session of the account but this one. First of all, because
		// the signals can take long, and this session may ask for something else meanwhile.
		s.Sessions.UpdateAuthKey(currentSession(r).Token, b.ID)
	}
	s.Pages.ReloadSites(ctx)
	hooks.Fire(ctx, hooks.HookAfterSave, u)
	if !active {
		s.lockOut(ctx, b.ID)
	}
	return true
}

// withGroup runs save, which gives an account the group if isNew is set. Nobody can delete or rename the group meanwhile.
func (s *Server) withGroup(ctx context.Context, name string, isNew bool, save func(db *gorm.DB) error) error {
	db := s.DB.WithContext(ctx)
	if name == "" || !isNew {
		return save(db)
	}
	// The group is locked before the accounts, as rbac.Store does it, or the two could wait for each other.
	group := func(tx *gorm.DB) *gorm.DB { return tx.Model(&rbac.Role{}).Where("name = ?", name) }
	return rowlock.Transaction(db, group, "name", func(tx *gorm.DB) error {
		exists, err := rbac.NewStore(tx, nil).RoleExists(name)
		if err != nil {
			return err
		}
		if !exists {
			return refusal.On("role", "Unknown group: %s", name)
		}
		return save(tx)
	})
}

// changeAccount lets change save or delete an account that the request has read as before. It locks
// the account and that of the caller, and what both may do must still be the same. So a slow save
// brings back neither an old password nor a deleted account, and two superusers cannot deactivate
// each other: one of them is always left.
func (s *Server) changeAccount(db *gorm.DB, r *http.Request, before auth.User, change func(users *auth.UserStore, now auth.UserModel) error) error {
	ctx, caller := r.Context(), currentSession(r)
	// Both in the order of their ids, or two requests could wait for each other.
	both := func(tx *gorm.DB) *gorm.DB {
		return tx.Model(auth.NewUser()).Where("id IN ?", []uint{before.ID, caller.UserID}).Order("id")
	}
	return rowlock.Transaction(db, both, "id", func(tx *gorm.DB) error {
		asks, err := s.Sessions.GetIn(tx, caller.Token)
		if err != nil {
			return err
		}
		users := auth.NewUserStore(tx)
		u, err := users.ByID(ctx, before.ID)
		if err != nil {
			return err
		}
		now := u.Base()
		isSame := asks.Superuser == caller.Superuser && asks.Role == caller.Role && now.PasswordHash == before.PasswordHash &&
			now.IsActive == before.IsActive && now.IsSuperuser == before.IsSuperuser && now.Role == before.Role
		if !isSame {
			return errOutdated
		}
		return change(users, u)
	})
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
	if err := s.changeAccount(s.DB.WithContext(r.Context()), r, *b, func(users *auth.UserStore, _ auth.UserModel) error { return users.Delete(r.Context(), b.ID) }); err != nil {
		s.saveError(w, r, err)
		return
	}
	s.Pages.ReloadSites(r.Context())
	s.lockOut(r.Context(), b.ID)
	hooks.Fire(r.Context(), hooks.HookAfterDelete, u)
	w.WriteHeader(http.StatusNoContent)
}

// lockOut ends the sessions of an account, and the links to previews that it has given away.
func (s *Server) lockOut(ctx context.Context, id uint) {
	s.Sessions.DestroyUser(id)
	if err := s.Pages.EndPreviews(ctx, id); err != nil {
		s.logf("the previews of account %d: %v", id, err)
	}
}

// loadUser resolves :id, answering 404 when the account does not exist.
func (s *Server) loadUser(w http.ResponseWriter, r *http.Request) (auth.UserModel, bool) {
	return load(s, w, r, "account", s.users.ByID, func(u auth.UserModel) string { return u.Base().Email })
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
		s.fail(w, r, "loading a group", err)
		return false
	}
	if len(s.beyondCaller(r, role.Permissions)) > 0 {
		apiError(w, http.StatusForbidden, "You can only assign a group whose permissions you hold yourself.")
		return false
	}
	return true
}
