package types

type HttpLoginReq struct {
	Username string `json:"username" binding:"required,max=64" example:"username"`
	Password string `json:"password" binding:"required,max=72" example:"password"`
}

type HttpRefreshReq struct {
	RefreshToken string `json:"refreshToken" binding:"required,max=200" example:"6f1c2e0a-....-4b7d.Zm9vYmFy..."`
}

// HttpLoginResp is returned by login and refresh.
type HttpLoginResp struct {
	HttpRespBase
	Data HttpLoginRespData `json:"data"`
}

type HttpLoginRespData struct {
	// AccessToken goes in "Authorization: Bearer <accessToken>".
	AccessToken string `json:"accessToken" example:"eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9..."`
	TokenType   string `json:"tokenType" example:"Bearer"`
	// ExpiresIn: seconds until the access token expires.
	ExpiresIn int64 `json:"expiresIn" example:"600"`
	// RefreshToken gets a new pair from POST /api/v1/login/refresh. It can be used
	// once: each refresh returns a new one, and replaying an old one ends the session.
	RefreshToken string `json:"refreshToken" example:"6f1c2e0a-....-4b7d.Zm9vYmFy..."`
	// RefreshExpiresIn: seconds until the session ends if not refreshed.
	RefreshExpiresIn int64 `json:"refreshExpiresIn" example:"604800"`
}
