package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/clientgone"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/logattrs"
	"github.com/observebase/observebase/pkg/spec"
)

const (
	maxTimeZoneBytes       = 64
	maxPreferredModelRunes = 200
	maxPreferredEffort     = 32
)

type Preferences struct {
	TimeZone *string         `json:"time_zone"`
	Model    *PreferredModel `json:"model"`
}

type PreferredModel struct {
	Model  string  `json:"model"`
	Effort *string `json:"effort"`
}

type settable[T any] struct {
	sent  bool
	value *T
}

func (s *settable[T]) UnmarshalJSON(data []byte) error {
	s.sent = true
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	return dec.Decode(&s.value)
}

type preferencesPatch struct {
	TimeZone settable[string]         `json:"time_zone"`
	Model    settable[PreferredModel] `json:"model"`
}

func (p preferencesPatch) check() error {
	switch {
	case !p.TimeZone.sent && !p.Model.sent:
		return errors.New("send time_zone, model or both")
	case p.TimeZone.value != nil:
		if err := checkPreferredZone(*p.TimeZone.value); err != nil {
			return err
		}
	}
	if chosen := p.Model.value; chosen != nil {
		if !isOneWord(chosen.Model, maxPreferredModelRunes) {
			return fmt.Errorf("model.model must be 1 to %d characters without spaces", maxPreferredModelRunes)
		}
		if chosen.Effort != nil && !isOneWord(*chosen.Effort, maxPreferredEffort) {
			return fmt.Errorf("model.effort must be 1 to %d characters without spaces", maxPreferredEffort)
		}
	}
	return nil
}

func checkPreferredZone(zone string) error {
	if len(zone) > maxTimeZoneBytes {
		return fmt.Errorf("time_zone must be at most %d bytes", maxTimeZoneBytes)
	}
	if _, err := spec.LoadZone(zone); err != nil {
		return fmt.Errorf("time_zone: %w", err)
	}
	return nil
}

func isOneWord(s string, limit int) bool {
	return s != "" && utf8.RuneCountInString(s) <= limit && !hasControlChars(s) && !strings.ContainsFunc(s, unicode.IsSpace)
}

func (p preferencesPatch) params(userID pgtype.UUID) dbsqlc.SetUserPreferencesParams {
	params := dbsqlc.SetUserPreferencesParams{
		UserID: userID, SetsTimeZone: p.TimeZone.sent, TimeZone: optionalText(p.TimeZone.value), SetsModel: p.Model.sent,
	}
	if chosen := p.Model.value; chosen != nil {
		params.Model, params.Effort = optionalText(&chosen.Model), optionalText(chosen.Effort)
	}
	return params
}

func optionalText(s *string) pgtype.Text {
	if s == nil {
		return pgtype.Text{}
	}
	return pgtype.Text{String: *s, Valid: true}
}

func preferencesFrom(timeZone, model, effort pgtype.Text) *Preferences {
	out := &Preferences{}
	if timeZone.Valid {
		out.TimeZone = &timeZone.String
	}
	if model.Valid {
		out.Model = &PreferredModel{Model: model.String}
		if effort.Valid {
			out.Model.Effort = &effort.String
		}
	}
	return out
}

func (s *Service) preferencesOf(ctx context.Context, p Principal) *Preferences {
	if p.Kind != KindUser || p.Role == "" {
		return nil
	}
	if p.Role == RoleAuditor {
		return &Preferences{}
	}
	row, err := s.readPreferences(ctx, p)
	if errors.Is(err, pgx.ErrNoRows) {
		return &Preferences{}
	}
	if err != nil {
		if ctx.Err() == nil {
			s.logger.WarnContext(ctx, "read the caller's preferences", logattrs.Failure("preferences_read_failed", err, slog.String("actor_id", p.ID))...)
		}
		return nil
	}
	return preferencesFrom(row.TimeZone, row.Model, row.Effort)
}

func (s *Service) readPreferences(ctx context.Context, p Principal) (dbsqlc.GetUserPreferencesRow, error) {
	id, err := db.ParseUUID(p.ID)
	if err != nil {
		return dbsqlc.GetUserPreferencesRow{}, err
	}
	return s.queries.GetUserPreferences(ctx, id)
}

func (s *Service) setPreferences(c *gin.Context) {
	var patch preferencesPatch
	if !decodeBody(c, &patch) {
		return
	}
	if err := patch.check(); err != nil {
		abortError(c, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	ctx := c.Request.Context()
	caller, _ := FromContext(ctx)
	saved, err := s.writePreferences(ctx, caller, patch)
	if err != nil {
		if clientgone.Handle(c, s.logger, "set preferences", err) {
			return
		}
		s.logger.ErrorContext(ctx, "set preferences", logattrs.Failure("preferences_write_failed", err, slog.String("actor_id", caller.ID))...)
		abortError(c, http.StatusInternalServerError, "internal", "internal error")
		return
	}
	c.JSON(http.StatusOK, saved)
}

func (s *Service) writePreferences(ctx context.Context, caller Principal, patch preferencesPatch) (*Preferences, error) {
	id, err := db.ParseUUID(caller.ID)
	if err != nil {
		return nil, err
	}
	row, err := s.queries.SetUserPreferences(ctx, patch.params(id))
	if err != nil {
		return nil, err
	}
	return preferencesFrom(row.TimeZone, row.Model, row.Effort), nil
}
