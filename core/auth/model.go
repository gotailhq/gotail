package auth

import (
	"reflect"
	"sync/atomic"

	"gorm.io/gorm"
)

// UserModel is the account model. A project may bring its own: embed User, add fields, and set
// it as gotail.Config.AuthUserModel.
//
//	type Account struct {
//	    auth.User `gorm:"embedded"`
//	    Timezone  string `json:"timezone" gorm:"size:64"`
//	}
//
// The fields are added to the table of User, so the accounts that are in it stay. A model that
// names another table starts without any.
type UserModel interface {
	// Base returns the embedded account record. Embedding User provides it.
	Base() *User
	// TableName is where the accounts live. Embedding User provides it too.
	TableName() string
}

// userModel holds the registered account model. The last registration wins.
var userModel atomic.Pointer[UserModel]

// RegisterUserModel makes m the account model for this process, and nil the built-in one. It
// panics when m cannot be used. gotail.New calls it with Config.AuthUserModel.
func RegisterUserModel(m UserModel) {
	if m == nil {
		userModel.Store(nil)
		return
	}
	if m.TableName() == "" {
		panic("auth: an account model must name its table")
	}
	if m.Base() == nil {
		panic("auth: an account model must embed auth.User")
	}
	userModel.Store(&m)
}

// UserPrototype returns the registered account model.
func UserPrototype() UserModel {
	if m := userModel.Load(); m != nil {
		return *m
	}
	return &User{}
}

// UserTable is the table accounts live in.
func UserTable() string { return UserPrototype().TableName() }

// NewUser allocates an empty, active account of the registered model.
func NewUser() UserModel {
	u := reflect.New(reflect.TypeOf(UserPrototype()).Elem()).Interface().(UserModel)
	u.Base().IsActive = true
	return u
}

// NewUserStore builds a store over db.
func NewUserStore(db *gorm.DB) *UserStore { return &UserStore{db: db} }
