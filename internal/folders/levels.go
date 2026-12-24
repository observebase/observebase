package folders

import "github.com/observebase/observebase/internal/auth"

type Level int

const (
	LevelNone Level = iota
	LevelView
	LevelComment
	LevelEdit
	LevelAdmin
)

func ParseLevel(s string) (Level, bool) {
	switch s {
	case "view":
		return LevelView, true
	case "comment":
		return LevelComment, true
	case "edit":
		return LevelEdit, true
	case "admin":
		return LevelAdmin, true
	}
	return LevelNone, false
}

func (l Level) String() string {
	switch l {
	case LevelView:
		return "view"
	case LevelComment:
		return "comment"
	case LevelEdit:
		return "edit"
	case LevelAdmin:
		return "admin"
	}
	return "none"
}

type Facts struct {
	Restricted bool
	AdminsOnly bool
	Grants     []Level
	Creator    bool
	Personal   bool
	Owner      bool
}

func roleLevels(role auth.Role) (base, creator Level) {
	switch role {
	case auth.RoleViewer:
		return LevelView, LevelView
	case auth.RoleCommenter:
		return LevelComment, LevelComment
	case auth.RoleEditor:
		return LevelEdit, LevelAdmin
	}
	return LevelNone, LevelNone
}

func personalLevel(role auth.Role, f Facts) Level {
	if f.Owner && role.AtLeast(auth.RoleViewer) || role.AtLeast(auth.RoleSuperuser) {
		return LevelEdit
	}
	return LevelNone
}

func LevelFor(role auth.Role, f Facts) Level {
	if f.Personal {
		return personalLevel(role, f)
	}
	if role.AtLeast(auth.RoleAdmin) {
		return LevelAdmin
	}
	if f.AdminsOnly {
		return LevelNone
	}
	base, creator := roleLevels(role)
	if base == LevelNone || f.Restricted && len(f.Grants) == 0 && !f.Creator {
		return LevelNone
	}
	level := base
	for _, g := range f.Grants {
		level = max(level, g)
	}
	if f.Creator {
		level = max(level, creator)
	}
	return level
}

func MayMoveInto(target Folder) bool {
	return !target.Personal
}

type Abilities struct {
	View, Comment, Edit, Manage, Create bool
}

func AbilitiesFor(l Level) Abilities {
	return Abilities{
		View:    l >= LevelView,
		Comment: l >= LevelComment,
		Edit:    l >= LevelEdit,
		Manage:  l == LevelAdmin,
		Create:  l >= LevelEdit,
	}
}

func (a Abilities) Level() Level {
	switch {
	case a.Manage:
		return LevelAdmin
	case a.Edit:
		return LevelEdit
	case a.Comment:
		return LevelComment
	case a.View:
		return LevelView
	}
	return LevelNone
}

type Need int

const (
	NeedView Need = iota
	NeedComment
	NeedEdit
	NeedContent
	NeedManage
	NeedCreate
)

func (n Need) Level() string {
	switch n {
	case NeedView:
		return "view"
	case NeedComment:
		return "comment"
	case NeedManage:
		return "manage"
	}
	return "edit"
}

func (a Abilities) Has(n Need) bool {
	switch n {
	case NeedView:
		return a.View
	case NeedComment:
		return a.Comment
	case NeedEdit, NeedContent:
		return a.Edit
	case NeedManage:
		return a.Manage
	case NeedCreate:
		return a.Create
	}
	return false
}
