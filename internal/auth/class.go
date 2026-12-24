package auth

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/observebase/observebase/internal/audit"
)

type Class string

const (
	Read        Class = "read"
	Write       Class = "write"
	BrowserOnly Class = "browser"
)

const CodeUserTokenScope = "user_token_scope"

var userTokenRefusals = map[Class]string{
	Write:       "this CLI sign-in is read-only; run observebase login --browser --write to make changes",
	BrowserOnly: "a CLI sign-in never does this, with or without --write; do it in Observebase in your browser",
}

type userTokenRefusal struct {
	Error        string `json:"error"`
	Code         string `json:"code"`
	NeededSignIn Class  `json:"needed_sign_in"`
}

func (c Class) known() bool {
	return c == Read || c == Write || c == BrowserOnly
}

func (c Class) admits(p Principal) bool {
	return p.CLISession == "" || c == Read || c == Write && p.CLIWrites
}

func requireClass(class Class) gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx := c.Request.Context()
		if p, _ := FromContext(ctx); !class.admits(p) {
			audit.Conclude(ctx, audit.Result{Action: actionScopeRejected, Outcome: audit.OutcomeDenied, Reason: CodeUserTokenScope})
			c.AbortWithStatusJSON(http.StatusForbidden, userTokenRefusal{Error: userTokenRefusals[class], Code: CodeUserTokenScope, NeededSignIn: class})
			return
		}
		c.Next()
	}
}
