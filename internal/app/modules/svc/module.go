package svc

import (
	"assistant/internal/app/module"
	"assistant/internal/bootstrap/psl"
	"crypto/subtle"

	"github.com/gin-gonic/gin"
)

type Module struct {
	handler *Handler
}

func NewModule() module.Module {
	return &Module{
		handler: NewHandler(NewService()),
	}
}

func (m *Module) Name() string { return "svr" }

func (m *Module) Register(r *gin.RouterGroup) {
	m.handler.Register(r)
}

func (m *Module) Middleware() []gin.HandlerFunc {
	return []gin.HandlerFunc{
		func(c *gin.Context) {
			username, password, ok := c.Request.BasicAuth()
			if !ok {
				c.Header("WWW-Authenticate", `Basic realm="cmd"`)
				c.AbortWithStatusJSON(401, gin.H{"code": 40101, "message": "unauthorized"})
				return
			}
			cfg := psl.GetConfig()
			if cfg == nil || cfg.App.RootUsername == "" || cfg.App.RootPassword == "" {
				c.Header("WWW-Authenticate", `Basic realm="cmd"`)
				c.AbortWithStatusJSON(401, gin.H{"code": 40101, "message": "unauthorized"})
				return
			}
			userOK := subtle.ConstantTimeCompare([]byte(username), []byte(cfg.App.RootUsername)) == 1
			passOK := subtle.ConstantTimeCompare([]byte(password), []byte(cfg.App.RootPassword)) == 1
			if !userOK || !passOK {
				c.Header("WWW-Authenticate", `Basic realm="cmd"`)
				c.AbortWithStatusJSON(401, gin.H{"code": 40101, "message": "unauthorized"})
				return
			}
			c.Next()
		},
	}
}
