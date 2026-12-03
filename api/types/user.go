package types

import (
	authV1 "github.com/Template7/protobuf/gen/proto/template7/auth"
	userV1 "github.com/Template7/protobuf/gen/proto/template7/user"
)

type HttpUserInfoResp struct {
	HttpRespBase
	Data HttpUserInfoRespData `json:"data"`
}

type HttpUserInfoRespData struct {
	UserId   string `json:"userId" example:"userId001"`
	Role     string `json:"role" example:"user"`
	Status   string `json:"status" example:"activated"`
	Nickname string `json:"nickname" example:"example"`
	Email    string `json:"email" example:"example@email.com"`
}

// HttpCreateUserReq: the operator role exists in the proto but has no
// permissions yet, so it can't be assigned.
type HttpCreateUserReq struct {
	Username string `json:"username" binding:"required,min=3,max=64" example:"username"`
	// 8 to 72 bytes (bcrypt's limit; checked again in the service)
	Password string `json:"password" binding:"required,min=8,max=72" example:"password"`
	Role     string `json:"role" binding:"required,oneof=admin user" example:"user"`
	Nickname string `json:"nickname" binding:"max=64" example:"nickname"`
	Email    string `json:"email" binding:"omitempty,email,max=128" example:"example@email.com"`
}

func (h HttpCreateUserReq) ToProto() *userV1.CreateUserRequest {
	return &userV1.CreateUserRequest{
		Username: h.Username,
		Password: h.Password,
		Role:     authV1.Role(authV1.Role_value[h.Role]),
		Nickname: h.Nickname,
		Email:    h.Email,
	}
}

type HttpCreateUserResp struct {
	HttpRespBase
	Data HttpCreateUserRespData `json:"data"`
}

type HttpCreateUserRespData struct {
	UserId string `json:"userId" example:"f47ac10b-58cc-0372-8567-0e02b2c3d479"`
	// ActivationCode is empty if it couldn't be stored; get one from
	// POST /admin/v1/users/{userId}/activation-code
	ActivationCode string `json:"activationCode" example:"0b25b3a8-2e85-452b-8d54-527f7e68a875"`
}

type HttpUpdateUserInfoReq struct {
	Nickname string `json:"nickname" binding:"required,max=64" example:"nickname"`
}

type HttpGetUserWalletsResp struct {
	HttpRespBase
	Data []HttpGetUserWalletsRespData `json:"data"`
}

type HttpGetUserWalletsRespData struct {
	Id       string                              `json:"id" example:"af68a360-d035-469c-8ae9-a8640c2ffd19"`
	Balances []HttpGetUserWalletsRespDataBalance `json:"balances"`
}

type HttpGetUserWalletsRespDataBalance struct {
	Currency string `json:"currency" example:"usd"`
	Amount   string `json:"amount" example:"100"`
}

type HttpActivateUserReq struct {
	ActivationCode string `json:"activationCode" binding:"required,max=64"`
}

type HttpActivateUserResp struct {
	HttpRespBase
	Data HttpActivateUserRespData `json:"data"`
}

type HttpActivateUserRespData struct {
	Success bool `json:"success"`
}

type HttpReissueActivationCodeResp struct {
	HttpRespBase
	Data HttpReissueActivationCodeRespData `json:"data"`
}

type HttpReissueActivationCodeRespData struct {
	ActivationCode string `json:"activationCode" example:"0b25b3a8-2e85-452b-8d54-527f7e68a875"`
}

type HttpChangePasswordReq struct {
	CurrentPassword string `json:"currentPassword" binding:"required,max=72" example:"old-password"`
	// 8 to 72 bytes
	NewPassword string `json:"newPassword" binding:"required,min=8,max=72" example:"new-password"`
}

type HttpLogoutAllResp struct {
	HttpRespBase
	Data HttpLogoutAllRespData `json:"data"`
}

type HttpLogoutAllRespData struct {
	EndedSessions int `json:"endedSessions" example:"3"`
}

type HttpSetUserStatusReq struct {
	Status string `json:"status" binding:"required,oneof=blocked initialized activated" example:"blocked"`
}

type HttpSetUserRoleReq struct {
	Role string `json:"role" binding:"required,oneof=admin user" example:"user"`
}

type HttpListUsersQuery struct {
	Cursor string `form:"cursor" binding:"max=36"`
	Limit  int    `form:"limit" binding:"omitempty,min=1,max=200"`
}

type HttpListUsersResp struct {
	HttpRespBase
	Data []HttpAdminUser `json:"data"`
	// NextCursor fetches the next page (?cursor=); empty on the last page.
	NextCursor string `json:"nextCursor" example:"f47ac10b-58cc-0372-8567-0e02b2c3d479"`
}

type HttpAdminUser struct {
	UserId    string `json:"userId" example:"f47ac10b-58cc-0372-8567-0e02b2c3d479"`
	Username  string `json:"username" example:"alice"`
	Role      string `json:"role" example:"user"` // admin, user or none
	Status    string `json:"status" example:"activated"`
	Nickname  string `json:"nickname" example:"Ali"`
	Email     string `json:"email" example:"alice@example.com"`
	CreatedAt int64  `json:"createdAt" example:"1764682120000"` // unix ms
}
