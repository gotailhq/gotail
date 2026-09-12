package admin

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/gotailhq/gotails/core/auth"
)

type userRow struct {
	ID          uint   `json:"id"`
	Email       string `json:"email"`
	Name        string `json:"name"`
	IsActive    bool   `json:"is_active"`
	IsSuperuser bool   `json:"is_superuser"`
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
	for _, u := range users {
		rows = append(rows, userRow{
			ID:          u.ID,
			Email:       u.Email,
			Name:        strings.TrimSpace(u.FirstName + " " + u.LastName),
			IsActive:    u.IsActive,
			IsSuperuser: u.IsSuperuser,
		})
	}
	c.JSON(http.StatusOK, gin.H{"users": rows})
}

// apiUserNew creates a user.
func (s *Server) apiUserNew(c *gin.Context) {
	var in struct {
		Email     string `json:"email"`
		Password  string `json:"password"`
		FirstName string `json:"first_name"`
		LastName  string `json:"last_name"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		apiError(c, http.StatusBadRequest, "invalid JSON body")
		return
	}
	in.Email = strings.TrimSpace(in.Email)
	in.FirstName = strings.TrimSpace(in.FirstName)
	in.LastName = strings.TrimSpace(in.LastName)
	if in.Email == "" || in.Password == "" {
		apiError(c, http.StatusBadRequest, "Email and password are required.")
		return
	}
	hash, err := auth.HashPassword(in.Password)
	if err != nil {
		apiError(c, http.StatusInternalServerError, err.Error())
		return
	}
	u := &auth.User{
		Email:        strings.ToLower(in.Email),
		PasswordHash: hash,
		FirstName:    in.FirstName,
		LastName:     in.LastName,
		IsActive:     true,
	}
	if err := s.db.WithContext(c.Request.Context()).Create(u).Error; err != nil {
		apiError(c, http.StatusBadRequest, "User creation failed (email already in use?).")
		return
	}
	c.JSON(http.StatusCreated, gin.H{"id": u.ID})
}

// apiUserToggleActive flips the user's active flag.
func (s *Server) apiUserToggleActive(c *gin.Context) {
	id, ok := userParamID(c)
	if !ok {
		return
	}
	var u auth.User
	if err := s.db.WithContext(c.Request.Context()).First(&u, id).Error; err != nil {
		apiError(c, http.StatusNotFound, "user not found")
		return
	}
	u.IsActive = !u.IsActive
	if err := s.db.WithContext(c.Request.Context()).Model(&u).Update("is_active", u.IsActive).Error; err != nil {
		apiError(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "User updated"})
}

// apiUserToggleSuperuser flips the user's superuser flag.
func (s *Server) apiUserToggleSuperuser(c *gin.Context) {
	id, ok := userParamID(c)
	if !ok {
		return
	}
	var u auth.User
	if err := s.db.WithContext(c.Request.Context()).First(&u, id).Error; err != nil {
		apiError(c, http.StatusNotFound, "user not found")
		return
	}
	u.IsSuperuser = !u.IsSuperuser
	if err := s.db.WithContext(c.Request.Context()).Model(&u).Update("is_superuser", u.IsSuperuser).Error; err != nil {
		apiError(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "User updated"})
}

func userParamID(c *gin.Context) (uint, bool) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id == 0 {
		apiError(c, http.StatusBadRequest, "invalid user id")
		return 0, false
	}
	return uint(id), true
}
