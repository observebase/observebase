package auth

type Role string

const (
	RoleViewer    Role = "viewer"
	RoleCommenter Role = "commenter"
	RoleEditor    Role = "editor"
	RoleAdmin     Role = "admin"
	RoleSuperuser Role = "superuser"
	RoleAuditor   Role = "auditor"

	RoleSignedIn         Role = "signed_in"
	RoleInstallManager   Role = "install_manager"
	RoleInstallSuperuser Role = "install_superuser"
)

type RoleSource string

const (
	SourceAdminEmails RoleSource = "admin_emails"
	SourceFirstUser   RoleSource = "first_user"
	SourceGroup       RoleSource = "group"
	SourceManual      RoleSource = "manual"
	SourceDefault     RoleSource = "default"
)

func (r Role) rank() int {
	switch r {
	case RoleViewer:
		return 1
	case RoleCommenter:
		return 2
	case RoleEditor:
		return 3
	case RoleAdmin:
		return 4
	case RoleSuperuser:
		return 5
	}
	return 0
}

func ParseRole(s string) (Role, bool) {
	r := Role(s)
	return r, r.rank() > 0 && r != RoleSuperuser
}

func parseMemberRole(s string) (Role, bool) {
	if Role(s) == RoleAuditor {
		return RoleAuditor, true
	}
	return ParseRole(s)
}

func parsePrincipalRole(s string) (Role, bool) {
	if Role(s) == RoleAuditor {
		return RoleAuditor, true
	}
	return ParseAnyRole(s)
}

func ParseAnyRole(s string) (Role, bool) {
	r := Role(s)
	return r, r.rank() > 0
}

func (r Role) Delegated() Role {
	if r == RoleSuperuser {
		return RoleAdmin
	}
	return r
}

func (r Role) AtLeast(floor Role) bool {
	return r.rank() > 0 && r.rank() >= floor.rank()
}

func (s RoleSource) Locked() bool {
	return s == SourceAdminEmails || s == SourceFirstUser || s == SourceGroup
}
