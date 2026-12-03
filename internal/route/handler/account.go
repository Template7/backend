package handler

import (
	"github.com/Template7/backend/api/types"
	"github.com/Template7/backend/internal/route/middleware"
	"github.com/Template7/backend/internal/route/response"
	"github.com/Template7/backend/internal/t7Error"
	authV1 "github.com/Template7/protobuf/gen/proto/template7/auth"
	"github.com/gin-gonic/gin"
)

// ChangePassword
// @Summary Change password
// @Description Checks the current password, stores the new one and ends every other session of the user.
// @Tags V1,User
// @version 1.0
// @Param request body types.HttpChangePasswordReq true "Request"
// @produce json
// @Success 200 {object} types.HttpRespBase "Response"
// @failure 400 {object} types.HttpRespError "current password incorrect (code 1056) or invalid body"
// @Security BearerAuth
// @Router /api/v1/user/password [put]
func (u *UserController) ChangePassword(c *gin.Context) {
	var req types.HttpChangePasswordReq
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BindError(c, err)
		return
	}
	claims, ok := middleware.CurrentClaims(c)
	if !ok {
		response.Error(c, t7Error.InvalidToken.WithDetail("no claims in context"))
		return
	}
	if err := u.userService.ChangePassword(c.Request.Context(), claims.UserId, req.CurrentPassword, req.NewPassword, claims.Sid); err != nil {
		response.Error(c, err)
		return
	}
	response.JSON(c, response.Ok(c))
}

// ListUsers
// @Summary List users
// @Tags V1,Admin
// @version 1.0
// @Param cursor query string false "nextCursor of the previous page"
// @Param limit query int false "page size, 1-200 (default 50)"
// @produce json
// @Success 200 {object} types.HttpListUsersResp "Response"
// @Security BearerAuth
// @Router /admin/v1/users [get]
func (u *UserController) ListUsers(c *gin.Context) {
	var q types.HttpListUsersQuery
	if err := c.ShouldBindQuery(&q); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	accounts, next, err := u.userService.ListUsers(c.Request.Context(), q.Cursor, q.Limit)
	if err != nil {
		response.Error(c, err)
		return
	}
	data := make([]types.HttpAdminUser, len(accounts))
	for i, a := range accounts {
		data[i] = types.HttpAdminUser{
			UserId: a.UserId, Username: a.Username, Role: a.Role, Status: a.Status,
			Nickname: a.Nickname, Email: a.Email, CreatedAt: a.CreatedAt.UnixMilli(),
		}
	}
	response.JSON(c, types.HttpListUsersResp{HttpRespBase: response.Ok(c), Data: data, NextCursor: next})
}

// SetUserStatus
// @Summary Set account status
// @Description Takes effect on the user's next request. Blocking also ends all the user's sessions.
// @Tags V1,Admin
// @version 1.0
// @Param userId path string true "User ID"
// @Param request body types.HttpSetUserStatusReq true "Request"
// @produce json
// @Success 200 {object} types.HttpRespBase "Response"
// @failure 400 {object} types.HttpRespError "own account (code 1061) or invalid body"
// @failure 404 {object} types.HttpRespError "user not found"
// @failure 409 {object} types.HttpRespError "would block the last active admin (code 1062)"
// @Security BearerAuth
// @Router /admin/v1/users/{userId}/status [put]
func (u *UserController) SetUserStatus(c *gin.Context) {
	var req types.HttpSetUserStatusReq
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BindError(c, err)
		return
	}
	actorId, ok := currentUserId(c)
	if !ok {
		return
	}
	status := authV1.AccountStatus(authV1.AccountStatus_value[req.Status])
	if err := u.userService.SetStatus(c.Request.Context(), actorId, c.Param("userId"), status); err != nil {
		response.Error(c, err)
		return
	}
	response.JSON(c, response.Ok(c))
}

// SetUserRole
// @Summary Set role
// @Description Replaces the user's role; takes effect on the user's next request.
// @Tags V1,Admin
// @version 1.0
// @Param userId path string true "User ID"
// @Param request body types.HttpSetUserRoleReq true "Request"
// @produce json
// @Success 200 {object} types.HttpRespBase "Response"
// @failure 400 {object} types.HttpRespError "own account (code 1061) or invalid body"
// @failure 404 {object} types.HttpRespError "user not found"
// @failure 409 {object} types.HttpRespError "would demote the last active admin (code 1062)"
// @Security BearerAuth
// @Router /admin/v1/users/{userId}/role [put]
func (u *UserController) SetUserRole(c *gin.Context) {
	var req types.HttpSetUserRoleReq
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BindError(c, err)
		return
	}
	actorId, ok := currentUserId(c)
	if !ok {
		return
	}
	role := authV1.Role(authV1.Role_value[req.Role])
	if err := u.userService.SetRole(c.Request.Context(), actorId, c.Param("userId"), role); err != nil {
		response.Error(c, err)
		return
	}
	response.JSON(c, response.Ok(c))
}

// LogoutAll
// @Summary Log out everywhere
// @Description Ends every session of the caller, this one included.
// @Tags V1,Login
// @version 1.0
// @produce json
// @Success 200 {object} types.HttpLogoutAllResp "Response"
// @Security BearerAuth
// @Router /api/v1/logout/all [post]
func (a *AuthController) LogoutAll(c *gin.Context) {
	userId, ok := currentUserId(c)
	if !ok {
		return
	}
	n, err := a.service.LogoutAll(c.Request.Context(), userId, "")
	if err != nil {
		response.Error(c, err)
		return
	}
	response.JSON(c, types.HttpLogoutAllResp{
		HttpRespBase: response.Ok(c),
		Data:         types.HttpLogoutAllRespData{EndedSessions: n},
	})
}
