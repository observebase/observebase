package auth

import (
	"net/http"
	"slices"
	"strings"

	"github.com/gin-gonic/gin"
)

var auditorReads = []string{
	"/audit/aggregate", "/audit/events", "/audit/events/:id", "/audit/export", "/audit/facets", "/audit/fields", "/audit/histogram", "/audit/stream",
	"/audit/checkpoints", "/audit/verification",
	"/outbound-domains", "/workspace/settings",
}

func auditorMay(c *gin.Context, floor Role) bool {
	if c.Request.Method != http.MethodGet || floor == RoleInstallSuperuser {
		return false
	}
	return floor == RoleSignedIn || slices.Contains(auditorReads, strings.TrimPrefix(c.FullPath(), "/api/v1"))
}

func (r Role) ReadsAudit() bool {
	return r.AtLeast(RoleAdmin) || r == RoleAuditor
}

func (s *Service) OfferAuditor(offered bool) {
	s.auditorOffered = offered
}

func (s *Service) ParseGrantedRole(name string) (Role, bool) {
	if s.auditorOffered && Role(name) == RoleAuditor {
		return RoleAuditor, true
	}
	return ParseRole(name)
}

func onlySuperusersGrantAuditor(grant RoleGrant) error {
	touchesAuditor := grant.From == RoleAuditor || grant.To == RoleAuditor
	if grant.From == grant.To || !touchesAuditor || grant.By.InstallSuperuser {
		return nil
	}
	return &RoleRefusedError{NeededRole: RoleInstallSuperuser}
}
