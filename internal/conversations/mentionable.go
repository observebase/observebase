package conversations

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/folders"
)

const (
	maxMentionableUsers  = 20
	mentionableScanRows  = 100
	mentionableScanPages = 20
	maxMentionTermRunes  = 100
)

type User struct {
	ID    string
	Name  string
	Email string
}

var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

func likePattern(term string) string {
	return "%" + likeEscaper.Replace(strings.TrimSpace(term)) + "%"
}

func (s *Service) MentionableUsers(ctx context.Context, by auth.Principal, t Target, term string, limit int) ([]User, bool, error) {
	sc, err := s.scopeOf(ctx, by, t)
	if err != nil {
		return nil, false, err
	}
	if !sc.abilities.Comment {
		return nil, false, folders.ErrForbidden
	}
	self, err := db.ParseUUID(by.ID)
	if err != nil {
		self = pgtype.UUID{}
	}
	users := []User{}
	want := min(limit, maxMentionableUsers)
	var afterKey string
	var afterID pgtype.UUID
	for page := 0; page < mentionableScanPages && len(users) <= want; page++ {
		rows, err := s.db.Queries().MentionCandidates(ctx, dbsqlc.MentionCandidatesParams{Self: self, Pattern: likePattern(term), AfterKey: afterKey, AfterID: afterID, RowLimit: mentionableScanRows})
		if err != nil {
			return nil, false, fmt.Errorf("list mention candidates: %w", err)
		}
		for _, row := range rows {
			if len(users) > want {
				break
			}
			visible, err := s.canView(ctx, userPrincipal(row.ID, row.Name, row.Email, row.Role, row.Groups), sc.target)
			if err != nil {
				return nil, false, err
			}
			if visible {
				users = append(users, User{ID: row.ID.String(), Name: cmp.Or(row.Name, row.Email), Email: row.Email})
			}
		}
		if len(rows) < mentionableScanRows {
			break
		}
		last := rows[len(rows)-1]
		afterKey, afterID = last.SortKey, last.ID
	}
	if len(users) > want {
		return users[:want], true, nil
	}
	return users, false, nil
}

func (s *Service) canView(ctx context.Context, p auth.Principal, t Target) (bool, error) {
	found, err := s.scopeOf(ctx, p, t)
	if errors.Is(err, ErrTargetNotFound) {
		return false, nil
	}
	return found.abilities.View, err
}

func userPrincipal(id pgtype.UUID, name, email, role string, groups []string) auth.Principal {
	parsed, _ := auth.ParseRole(role)
	return auth.Principal{Kind: auth.KindUser, ID: id.String(), Name: name, Email: email, Role: parsed, Groups: groups}
}
