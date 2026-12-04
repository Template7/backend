package middleware

import (
	"github.com/Template7/backend/internal/auth"
	"github.com/Template7/backend/internal/cache"
	"github.com/Template7/backend/internal/config"
	"github.com/Template7/backend/internal/user"
	"github.com/Template7/common/logger"
	"github.com/gin-gonic/gin"
)

// keys set on the gin context by AuthToken
const (
	UserId = "userId"
	Role   = "role"
	Status = "status"
	Claims = "claims"
)

type Controller struct {
	userSvc      user.Service
	authSvc      auth.Auth
	cache        cache.Interface
	maxBodyBytes int64
	log          *logger.Logger
}

func New(userSvc user.Service, authSvc auth.Auth, cache cache.Interface, cfg *config.Config, log *logger.Logger) *Controller {
	maxBody := cfg.Service.MaxBodyBytes
	if maxBody <= 0 {
		maxBody = defaultMaxBodyBytes
	}
	return &Controller{
		userSvc:      userSvc,
		authSvc:      authSvc,
		cache:        cache,
		maxBodyBytes: maxBody,
		log:          log.WithService("middleware"),
	}
}

// CurrentUserId returns the id of the authenticated user set by AuthToken.
func CurrentUserId(c *gin.Context) (string, bool) {
	id := c.GetString(UserId)
	return id, id != ""
}

// CurrentClaims returns the claims of the token the request was authenticated with.
func CurrentClaims(c *gin.Context) (*auth.UserTokenClaims, bool) {
	v, ok := c.Get(Claims)
	if !ok {
		return nil, false
	}
	claims, ok := v.(*auth.UserTokenClaims)
	return claims, ok
}

func currentRole(c *gin.Context) (string, bool) {
	r := c.GetString(Role)
	return r, r != ""
}

func currentStatus(c *gin.Context) (int, bool) {
	v, ok := c.Get(Status)
	if !ok {
		return 0, false
	}
	s, ok := v.(int)
	return s, ok
}
