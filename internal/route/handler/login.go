package handler

import (
	"github.com/Template7/backend/api/types"
	"github.com/Template7/backend/internal/auth"
	"github.com/Template7/backend/internal/route/middleware"
	"github.com/Template7/backend/internal/route/response"
	"github.com/Template7/backend/internal/t7Error"
	"github.com/gin-gonic/gin"
)

type AuthController struct {
	service auth.Auth
}

func NewAuthController(service auth.Auth) *AuthController {
	return &AuthController{service: service}
}

// NativeLogin
// @Summary Native login
// @Description For users. The admin is refused (401) and signs in with Google instead.
// @Tags Auth
// @version 1.0
// @Param request body types.HttpLoginReq true "Request"
// @produce json
// @Success 200 {object} types.HttpLoginResp "Response"
// @failure 400 {object} types.HttpRespError
// @failure 401 {object} types.HttpRespError "invalid user name or password"
// @failure 403 {object} types.HttpRespError "the account is blocked"
// @failure 429 {object} types.HttpRespError "too many failed attempts, try again later"
// @Router /api/v1/login/native [post]
func (a *AuthController) NativeLogin(c *gin.Context) {
	var req types.HttpLoginReq
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BindError(c, err)
		return
	}

	tokens, err := a.service.Login(c.Request.Context(), req.Username, req.Password, c.ClientIP())
	if err != nil {
		response.Error(c, err)
		return
	}
	writeTokens(c, tokens)
}

// GoogleLoginConfig
// @Summary Google sign-in settings
// @Description The OAuth client id the admin app asks Google for an ID token with; empty when not configured.
// @Tags Auth
// @version 1.0
// @produce json
// @Success 200 {object} types.HttpGoogleLoginConfigResp "Response"
// @Router /api/v1/login/google [get]
func (a *AuthController) GoogleLoginConfig(c *gin.Context) {
	response.JSON(c, types.HttpGoogleLoginConfigResp{
		HttpRespBase: response.Ok(c),
		Data:         types.HttpGoogleLoginConfigData{ClientId: a.service.GoogleClientId()},
	})
}

// GoogleLogin
// @Summary Admin login with Google
// @Description Signs in as the admin with a Google ID token. Only the configured Google accounts are accepted,
// @Description and each ID token works once.
// @Tags Auth
// @version 1.0
// @Param request body types.HttpGoogleLoginReq true "Request"
// @produce json
// @Success 200 {object} types.HttpLoginResp "Response"
// @failure 400 {object} types.HttpRespError
// @failure 401 {object} types.HttpRespError "invalid, expired or already used ID token, or not configured"
// @failure 403 {object} types.HttpRespError "not one of the admin's Google accounts"
// @failure 429 {object} types.HttpRespError
// @Router /api/v1/login/google [post]
func (a *AuthController) GoogleLogin(c *gin.Context) {
	var req types.HttpGoogleLoginReq
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BindError(c, err)
		return
	}
	tokens, err := a.service.LoginAdminWithGoogle(c.Request.Context(), req.IdToken)
	if err != nil {
		response.Error(c, err)
		return
	}
	writeTokens(c, tokens)
}

// Refresh
// @Summary Refresh tokens
// @Description Exchanges a refresh token for a new access and refresh token. Each refresh token works once;
// @Description replaying an old one ends the session.
// @Tags Auth
// @version 1.0
// @Param request body types.HttpRefreshReq true "Request"
// @produce json
// @Success 200 {object} types.HttpLoginResp "Response"
// @failure 400 {object} types.HttpRespError
// @failure 401 {object} types.HttpRespError "invalid, expired, reused or logged-out refresh token"
// @Router /api/v1/login/refresh [post]
func (a *AuthController) Refresh(c *gin.Context) {
	var req types.HttpRefreshReq
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BindError(c, err)
		return
	}
	tokens, err := a.service.Refresh(c.Request.Context(), req.RefreshToken)
	if err != nil {
		response.Error(c, err)
		return
	}
	writeTokens(c, tokens)
}

func writeTokens(c *gin.Context, t auth.Tokens) {
	// tokens must not end up in shared or browser caches
	c.Header("Cache-Control", "no-store")
	response.JSON(c, types.HttpLoginResp{
		HttpRespBase: response.Ok(c),
		Data: types.HttpLoginRespData{
			AccessToken:      t.AccessToken,
			TokenType:        "Bearer",
			ExpiresIn:        int64(t.AccessExpiresIn.Seconds()),
			RefreshToken:     t.RefreshToken,
			RefreshExpiresIn: int64(t.RefreshExpiresIn.Seconds()),
		},
	})
}

// Logout
// @Summary Log out
// @Description Ends the session of the token used for this request: its refresh token stops working at once,
// @Description and its access tokens are refused by money and admin routes at once and elsewhere when they expire.
// @Tags Auth
// @version 1.0
// @produce json
// @Success 200 {object} types.HttpRespBase "Response"
// @failure 401 {object} types.HttpRespError
// @Security BearerAuth
// @Router /api/v1/logout [post]
func (a *AuthController) Logout(c *gin.Context) {
	claims, ok := middleware.CurrentClaims(c)
	if !ok {
		response.Error(c, t7Error.InvalidToken.WithDetail("no claims in context"))
		return
	}
	if err := a.service.Logout(c.Request.Context(), claims); err != nil {
		response.Error(c, err)
		return
	}
	response.JSON(c, response.Ok(c))
}
