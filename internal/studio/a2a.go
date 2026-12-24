package studio

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/a2a"
	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/egress"
	"github.com/observebase/observebase/internal/egress/domains"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/forbidden"
	"github.com/observebase/observebase/internal/revisions"
	"github.com/observebase/observebase/internal/sealed"
	"github.com/observebase/observebase/internal/usertext"
)

const (
	ProtocolMCP = "mcp"
	ProtocolA2A = "a2a"

	MaxA2AAgents = 20

	WriteDirect  = "direct"
	WritePropose = "propose"

	maxCardURLRunes = 2048
	maxSecretBytes  = 8 << 10

	CodeA2ALimit           = "a2a_agent_limit"
	CodeA2ACardUnreachable = "a2a_card_unreachable"
	CodeA2ACardRefused     = "a2a_card_refused"
	CodeA2ACardInvalid     = "a2a_card_invalid"
	CodeA2ANoBinding       = "a2a_no_supported_binding"
	CodeA2AAuthNotOffered  = "a2a_auth_not_offered"
	CodeA2ASecretNeeded    = "a2a_secret_needed"
)

type A2AInput struct {
	CardURL      string
	AuthKind     string
	Secret       *string
	ClientID     *string
	Role         string
	WriteMode    string
	AllowPrivate bool
}

type A2APatch struct {
	CardURL      *string
	AuthKind     *string
	Secret       *string
	ClientID     *string
	Role         *string
	WriteMode    *string
	AllowPrivate *bool
	RefreshCard  bool
}

type A2ASkill struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
}

type A2A struct {
	CardURL       string
	Binding       string
	EndpointURL   string
	Skills        []A2ASkill
	AuthKind      string
	SecretSet     bool
	Role          string
	WriteMode     string
	AllowPrivate  bool
	CardFetchedAt time.Time
}

type credential struct {
	Secret   string `json:"secret"`
	ClientID string `json:"client_id,omitempty"`
}

type connection struct {
	cardURL      string
	auth         a2a.Auth
	role         auth.Role
	writeMode    string
	allowPrivate bool
	granted      bool
}

func (c connection) reach() egress.Reach { return A2AReach(c.allowPrivate, c.granted) }

func A2AReach(allowPrivate, granted bool) egress.Reach {
	if !allowPrivate {
		return egress.ReachPublic
	}
	return egress.ReachOf(granted)
}

type fetched struct {
	card   a2a.Card
	skills []byte
	key    cardKey
}

type cardKey struct {
	url   string
	reach egress.Reach
	kind  a2a.AuthKind
}

func (c connection) cardKey() cardKey {
	return cardKey{url: c.cardURL, reach: c.reach(), kind: c.auth.Kind}
}

var errA2AOnly = invalid("card_url, auth_kind, secret, client_id, role, write_mode, allow_private and refresh_card apply only to an A2A agent")

func isA2A(row dbsqlc.Agent) bool { return row.Protocol == ProtocolA2A }

func needAdmin() error {
	return forbidden.Need(folders.ErrForbidden, forbidden.NeedsRole(string(auth.RoleAdmin)))
}

func refuseBuiltInFields(instructions bool, tools, model, effort, costCap, monthlyCap bool) error {
	if instructions || tools || model || effort || costCap || monthlyCap {
		return invalid("an A2A agent runs on its own service, so it takes no instructions, tools, model, effort, cost_cap_usd or monthly_cap_usd")
	}
	return nil
}

func cleanAuthKind(raw string) (a2a.AuthKind, error) {
	kind := a2a.AuthKind(strings.TrimSpace(raw))
	switch kind {
	case a2a.AuthNone, a2a.AuthBearer, a2a.AuthAPIKey, a2a.AuthOAuth2ClientCredentials:
		return kind, nil
	}
	return "", invalid("auth_kind must be bearer, api_key or oauth2_client_credentials, or empty for none")
}

func cleanCredential(kind a2a.AuthKind, secret, clientID *string) (a2a.Auth, error) {
	out := a2a.Auth{Kind: kind}
	if kind == a2a.AuthNone {
		if secret != nil || clientID != nil {
			return a2a.Auth{}, invalid("secret and client_id need an auth_kind")
		}
		return out, nil
	}
	if secret == nil || *secret == "" {
		return a2a.Auth{}, invalid("auth_kind %s needs a secret", kind)
	}
	if len(*secret) > maxSecretBytes || strings.ContainsAny(*secret, "\r\n\x00") {
		return a2a.Auth{}, invalid("secret must be one line of at most %d bytes", maxSecretBytes)
	}
	out.Secret = *secret
	if kind != a2a.AuthOAuth2ClientCredentials {
		if clientID != nil {
			return a2a.Auth{}, invalid("client_id applies only to auth_kind oauth2_client_credentials")
		}
		return out, nil
	}
	if clientID == nil {
		return a2a.Auth{}, invalid("auth_kind oauth2_client_credentials needs a client_id")
	}
	id, err := cleanText("client_id", *clientID, usertext.Line(maxIdentifierRunes))
	if err != nil {
		return a2a.Auth{}, err
	}
	out.ClientID = id
	return out, nil
}

func cleanRole(raw string) (auth.Role, error) {
	if raw == "" {
		return auth.RoleViewer, nil
	}
	role, ok := auth.ParseRole(raw)
	if !ok {
		return "", invalid("role must be viewer, editor or admin")
	}
	return role, nil
}

func cleanWriteMode(raw string) (string, error) {
	switch raw {
	case "":
		return WritePropose, nil
	case WriteDirect, WritePropose:
		return raw, nil
	}
	return "", invalid("write_mode must be direct or propose")
}

func cleanConnection(in A2AInput) (connection, error) {
	var out connection
	var err error
	if out.cardURL, err = cleanText("card_url", in.CardURL, usertext.Line(maxCardURLRunes)); err != nil {
		return connection{}, err
	}
	kind, err := cleanAuthKind(in.AuthKind)
	if err != nil {
		return connection{}, err
	}
	if out.auth, err = cleanCredential(kind, in.Secret, in.ClientID); err != nil {
		return connection{}, err
	}
	if out.role, err = cleanRole(in.Role); err != nil {
		return connection{}, err
	}
	if out.writeMode, err = cleanWriteMode(in.WriteMode); err != nil {
		return connection{}, err
	}
	out.allowPrivate = in.AllowPrivate
	return out, nil
}

func cleanA2AScope(name string, datasources []string, folderIDs, tellUsers, tellTeams []pgtype.UUID) (checked, error) {
	out := checked{costCap: DefaultCostCapUSD, monthlyCap: DefaultMonthlyCapUSD}
	var err error
	if name != "" {
		if out.name, err = cleanText("name", name, usertext.Line(MaxNameRunes)); err != nil {
			return checked{}, err
		}
	}
	if out.datasources, err = cleanList("datasource_uids", datasources, MaxDatasources); err != nil {
		return checked{}, err
	}
	if out.folders, err = cleanIDs("folder_ids", folderIDs, MaxFolders); err != nil {
		return checked{}, err
	}
	if out.tellUsers, err = cleanIDs("tell_user_ids", tellUsers, MaxTell); err != nil {
		return checked{}, err
	}
	if out.tellTeams, err = cleanIDs("tell_team_ids", tellTeams, MaxTell); err != nil {
		return checked{}, err
	}
	return out, nil
}

func cardRefusal(err error, c connection) *InvalidInputError {
	refuse := func(code, message string) *InvalidInputError {
		return &InvalidInputError{Code: code, Message: message, Cause: err}
	}
	switch {
	case errors.Is(err, egress.ErrNotAllowed):
		return refuse(CodeA2ACardRefused, "the agent's host is not on the outbound domain allowlist")
	case errors.Is(err, egress.ErrPrivateAddress):
		return refuse(CodeA2ACardRefused, "the agent's address is private; only a Superuser can save one on this server, unless its operator lists the network in OBSERVEBASE_PRIVATE_NETWORKS")
	case errors.Is(err, egress.ErrBlockedAddress):
		return refuse(CodeA2ACardRefused, "the agent's address is private or blocked; an Admin may set allow_private for an agent on a private network")
	case errors.Is(err, egress.ErrInvalidURL), errors.Is(err, a2a.ErrInsecureURL):
		return refuse(CodeA2ACardRefused, refusedAddress(c))
	case errors.Is(err, a2a.ErrNoSupportedBinding):
		return refuse(CodeA2ANoBinding, "the card lists no A2A 1.0 interface over JSONRPC or HTTP+JSON")
	case errors.Is(err, a2a.ErrNoAuthScheme):
		return refuse(CodeA2AAuthNotOffered, fmt.Sprintf("the card offers no security scheme for auth_kind %s", c.auth.Kind))
	case errors.Is(err, a2a.ErrInvalidCard), errors.Is(err, egress.ErrContentType), errors.Is(err, egress.ErrTooLarge), errors.Is(err, a2a.ErrTooLarge):
		return refuse(CodeA2ACardInvalid, "the card is not a valid A2A agent card")
	}
	return refuse(CodeA2ACardUnreachable, "the agent card could not be fetched")
}

func refusedAddress(c connection) string {
	u, err := url.Parse(c.cardURL)
	if err != nil || u.Hostname() == "" {
		return "the card address is not a valid URL"
	}
	if _, err := netip.ParseAddr(u.Hostname()); err == nil {
		return "the card address is an IP address; use a domain name, which the outbound domain allowlist can name"
	}
	if _, err := domains.NormalizeHost(u.Hostname()); err != nil {
		return "the card address needs a full domain name with a dot, like agent.example.com; localhost and bare names are not allowed"
	}
	if !c.allowPrivate && u.Scheme == "https" && u.Port() != "" && u.Port() != "443" {
		return "the card must be at an https URL on port 443, or set allow_private for an agent on another port"
	}
	return "the card and the agent must be at https URLs, or http with allow_private"
}

func (s *Service) fetchCard(ctx context.Context, c connection) (fetched, error) {
	card, err := a2a.FetchCard(ctx, s.Egress, c.cardURL, c.reach())
	if err == nil {
		_, err = a2a.Dial(ctx, s.Egress, card, a2a.Options{Auth: a2a.Auth{Kind: c.auth.Kind}, Reach: c.reach()})
	}
	if err != nil {
		if ctx.Err() != nil {
			return fetched{}, ctx.Err()
		}
		return fetched{}, cardRefusal(err, c)
	}
	skills := make([]A2ASkill, len(card.Skills))
	for i, sk := range card.Skills {
		skills[i] = A2ASkill(sk)
	}
	raw, err := json.Marshal(skills)
	if err != nil {
		return fetched{}, err
	}
	return fetched{card: card, skills: raw, key: c.cardKey()}, nil
}

func (s *Service) cardFor(ctx context.Context, c connection, prefetched *fetched) (fetched, error) {
	if prefetched != nil && prefetched.key == c.cardKey() {
		return *prefetched, nil
	}
	return s.fetchCard(ctx, c)
}

func (s *Service) sealCredential(ctx context.Context, id pgtype.UUID, a a2a.Auth) ([]byte, error) {
	if a.Kind == a2a.AuthNone {
		return nil, nil
	}
	plain, err := json.Marshal(credential{Secret: a.Secret, ClientID: a.ClientID}) //nolint:gosec // marshaled only to be sealed
	if err != nil {
		return nil, err
	}
	out, err := s.Key.Seal(ctx, sealed.PurposeA2AAgentSecret, id, plain)
	if err != nil {
		return nil, fmt.Errorf("seal the A2A agent's secret: %w", err)
	}
	return out, nil
}

func (s *Service) A2AAuth(ctx context.Context, row dbsqlc.Agent) (a2a.Auth, error) {
	kind := a2a.AuthKind(row.AuthKind.String)
	if !isA2A(row) || kind == a2a.AuthNone {
		return a2a.Auth{}, nil
	}
	plain, err := s.Key.Open(ctx, sealed.PurposeA2AAgentSecret, row.ID, row.Secret)
	if err != nil {
		return a2a.Auth{}, fmt.Errorf("open the A2A agent's secret: %w", err)
	}
	var c credential
	if err := json.Unmarshal(plain, &c); err != nil {
		return a2a.Auth{}, fmt.Errorf("read the A2A agent's secret: %w", err)
	}
	return a2a.Auth{Kind: kind, Secret: c.Secret, ClientID: c.ClientID}, nil
}

func optionalText(v string) pgtype.Text { return pgtype.Text{String: v, Valid: v != ""} }

func (s *Service) checkNewA2A(ctx context.Context, by auth.Principal, in Input) (checked, connection, fetched, error) {
	if err := refuseBuiltInFields(in.Instructions != "", len(in.Tools) > 0, in.Model != nil, in.Effort != nil, in.CostCapUSD != nil, in.MonthlyCapUSD != nil); err != nil {
		return checked{}, connection{}, fetched{}, err
	}
	conn, err := cleanConnection(*in.A2A)
	if err != nil {
		return checked{}, connection{}, fetched{}, err
	}
	conn.granted = conn.allowPrivate && by.Superuser()
	common, err := cleanA2AScope(in.Name, in.DatasourceUIDs, in.FolderIDs, in.TellUserIDs, in.TellTeamIDs)
	if err != nil {
		return checked{}, connection{}, fetched{}, err
	}
	if err := s.checkScope(ctx, by, common.datasources, common.folders); err != nil {
		return checked{}, connection{}, fetched{}, err
	}
	if err := s.checkTell(ctx, nil, nil, common); err != nil {
		return checked{}, connection{}, fetched{}, err
	}
	card, err := s.fetchCard(ctx, conn)
	if err != nil {
		return checked{}, connection{}, fetched{}, err
	}
	if common.name == "" {
		if common.name, err = cleanText("name", card.card.Name, usertext.Line(MaxNameRunes)); err != nil {
			return checked{}, connection{}, fetched{}, err
		}
	}
	taken, err := s.store.nameTaken(ctx, common.name, pgtype.UUID{})
	switch {
	case err != nil:
		return checked{}, connection{}, fetched{}, err
	case taken:
		return checked{}, connection{}, fetched{}, errNameTaken(common.name)
	}
	return common, conn, card, nil
}

func (s *Service) createA2A(ctx context.Context, by auth.Principal, in Input) (Agent, error) {
	if !by.Role.AtLeast(auth.RoleAdmin) {
		return Agent{}, needAdmin()
	}
	common, conn, card, err := s.checkNewA2A(ctx, by, in)
	if err != nil {
		return Agent{}, err
	}
	triggers, err := s.prepareTriggers(ctx, by, common, in.Triggers)
	if err != nil {
		return Agent{}, err
	}
	params := dbsqlc.InsertA2AAgentParams{
		ID: pgtype.UUID{Bytes: uuid.New(), Valid: true}, Name: common.name, OwnerKind: string(by.Kind),
		DatasourceUids: common.datasources, FolderIds: common.folders, TellUserIds: common.tellUsers, TellTeamIds: common.tellTeams,
		CostCapUsd: common.costCap, MonthlyCapUsd: common.monthlyCap,
		Role: optionalText(string(conn.role)), WriteMode: optionalText(conn.writeMode), AllowPrivate: conn.allowPrivate, PrivateGranted: conn.granted,
		CardUrl: optionalText(conn.cardURL), Card: card.card.Raw, Skills: card.skills, Binding: optionalText(string(card.card.Binding)),
		EndpointUrl: optionalText(card.card.Endpoint), AuthKind: optionalText(string(conn.auth.Kind)),
	}
	if err := params.OwnerID.Scan(by.ID); err != nil {
		return Agent{}, fmt.Errorf("owner id %q: %w", by.ID, err)
	}
	if params.Secret, err = s.sealCredential(ctx, params.ID, conn.auth); err != nil {
		return Agent{}, err
	}
	row, err := s.saveNew(ctx, by, common.name, func(q *dbsqlc.Queries, observation pgtype.UUID) (dbsqlc.Agent, error) {
		return s.store.insertA2AIn(ctx, q, by, params, observation)
	}, triggers)
	if err != nil {
		return Agent{}, err
	}
	s.Logger.InfoContext(ctx, "A2A agent added", slog.String("actor_id", by.ID), slog.String("custom_agent_id", row.ID.String()))
	return s.one(ctx, by, row)
}

func (s *store) insertA2AIn(ctx context.Context, q *dbsqlc.Queries, by auth.Principal, params dbsqlc.InsertA2AAgentParams, observation pgtype.UUID) (dbsqlc.Agent, error) {
	if err := q.LockA2AAgents(ctx); err != nil {
		return dbsqlc.Agent{}, err
	}
	count, err := q.CountA2AAgents(ctx)
	switch {
	case err != nil:
		return dbsqlc.Agent{}, fmt.Errorf("count A2A agents: %w", err)
	case count >= MaxA2AAgents:
		return dbsqlc.Agent{}, &InvalidInputError{Code: CodeA2ALimit, Message: fmt.Sprintf("a workspace has at most %d A2A agents", MaxA2AAgents)}
	}
	params.ObservationID = observation
	row, err := q.InsertA2AAgent(ctx, params)
	switch {
	case db.ViolatedUnique(err) == nameKey:
		return dbsqlc.Agent{}, errNameTaken(params.Name)
	case err != nil:
		return dbsqlc.Agent{}, fmt.Errorf("insert A2A agent: %w", err)
	}
	if err := show(ctx, q, by, activity.TypeCustomAgentCreated, row, shownChange{}, map[string]any{"protocol": ProtocolA2A}); err != nil {
		return dbsqlc.Agent{}, err
	}
	return row, nil
}

func storedConnection(row dbsqlc.Agent) connection {
	return connection{
		cardURL: row.CardUrl.String, auth: a2a.Auth{Kind: a2a.AuthKind(row.AuthKind.String)},
		role: auth.Role(row.Role.String), writeMode: row.WriteMode.String, allowPrivate: row.AllowPrivate, granted: row.PrivateGranted,
	}
}

type a2aChange struct {
	common   checked
	conn     connection
	secret   []byte
	card     *fetched
	changed  []string
	rescoped bool
}

func (s *Service) mergeA2A(ctx context.Context, by auth.Principal, row dbsqlc.Agent, p Patch, prefetched *fetched) (a2aChange, error) {
	if err := refuseBuiltInFields(p.Instructions != nil, p.Tools != nil, p.Model != nil, p.Effort != nil, p.CostCapUSD != nil, p.MonthlyCapUSD != nil); err != nil {
		return a2aChange{}, err
	}
	in := merge(row, p)
	common, err := cleanA2AScope(in.Name, in.DatasourceUIDs, in.FolderIDs, in.TellUserIDs, in.TellTeamIDs)
	if err != nil {
		return a2aChange{}, err
	}
	common.costCap, common.monthlyCap = row.CostCapUsd, row.MonthlyCapUsd
	out := a2aChange{common: common, conn: storedConnection(row), secret: row.Secret}
	out.changed = slices.DeleteFunc(common.differences(storedOf(row)), func(f string) bool { return f == "instructions" })
	out.rescoped = slices.Contains(out.changed, "datasource_uids") || slices.Contains(out.changed, "folder_ids")
	if p.A2A == nil {
		return out, nil
	}
	if err := s.mergeConnection(ctx, by, row, p.A2A, prefetched, &out); err != nil {
		return a2aChange{}, err
	}
	return out, nil
}

func (s *Service) mergeConnection(ctx context.Context, by auth.Principal, row dbsqlc.Agent, ap *A2APatch, prefetched *fetched, out *a2aChange) error {
	ap, err := s.keepClientID(ctx, row, ap)
	if err != nil {
		return err
	}
	if out.conn, err = patchConnection(out.conn, ap); err != nil {
		return err
	}
	recredential := ap.AuthKind != nil || ap.Secret != nil || ap.ClientID != nil
	if recredential {
		if out.secret, err = s.sealCredential(ctx, row.ID, out.conn.auth); err != nil {
			return err
		}
	}
	was := storedConnection(row)
	out.conn.granted = grantAfter(by, was, out.conn, ap)
	out.changed = append(out.changed, connectionChanges(was, out.conn, recredential)...)
	if !ap.RefreshCard && !recredential && out.conn.cardURL == was.cardURL && out.conn.reach() == was.reach() {
		return nil
	}
	card, err := s.cardFor(ctx, out.conn, prefetched)
	if err != nil {
		return err
	}
	if ap.Secret == nil {
		if err := sameCredentialHosts(row, card.card, out.conn.auth.Kind); err != nil {
			return err
		}
	}
	out.card = &card
	out.changed = append(out.changed, "card")
	return nil
}

func grantAfter(by auth.Principal, was, now connection, ap *A2APatch) bool {
	switch {
	case !now.allowPrivate:
		return false
	case by.Superuser() && (ap.CardURL != nil || ap.AllowPrivate != nil || ap.RefreshCard):
		return true
	}
	return was.granted && now.cardURL == was.cardURL
}

func (s *Service) keepClientID(ctx context.Context, row dbsqlc.Agent, ap *A2APatch) (*A2APatch, error) {
	stored := a2a.AuthKind(row.AuthKind.String)
	rotatesSecretOnly := ap.Secret != nil && ap.ClientID == nil && (ap.AuthKind == nil || a2a.AuthKind(*ap.AuthKind) == stored)
	if !rotatesSecretOnly || stored != a2a.AuthOAuth2ClientCredentials {
		return ap, nil
	}
	was, err := s.A2AAuth(ctx, row)
	if err != nil {
		return nil, err
	}
	kept := *ap
	kept.ClientID = &was.ClientID
	return &kept, nil
}

func sameCredentialHosts(row dbsqlc.Agent, card a2a.Card, kind a2a.AuthKind) error {
	if kind == a2a.AuthNone {
		return nil
	}
	stored, err := a2a.ParseCard(row.Card, row.AllowPrivate)
	if err == nil && slices.Equal(stored.CredentialHosts(kind), card.CredentialHosts(kind)) {
		return nil
	}
	return &InvalidInputError{Code: CodeA2ASecretNeeded, Message: "the card sends the agent's credential to a new host; send the secret again, or clear auth_kind"}
}

func patchConnection(c connection, ap *A2APatch) (connection, error) {
	var err error
	if ap.CardURL != nil {
		if c.cardURL, err = cleanText("card_url", *ap.CardURL, usertext.Line(maxCardURLRunes)); err != nil {
			return connection{}, err
		}
	}
	if ap.Role != nil {
		if c.role, err = cleanRole(*ap.Role); err != nil {
			return connection{}, err
		}
	}
	if ap.WriteMode != nil {
		if c.writeMode, err = cleanWriteMode(*ap.WriteMode); err != nil {
			return connection{}, err
		}
	}
	if ap.AllowPrivate != nil {
		c.allowPrivate = *ap.AllowPrivate
	}
	if ap.AuthKind == nil && ap.Secret == nil && ap.ClientID == nil {
		return c, nil
	}
	kind := c.auth.Kind
	if ap.AuthKind != nil {
		if kind, err = cleanAuthKind(*ap.AuthKind); err != nil {
			return connection{}, err
		}
	}
	if c.auth, err = cleanCredential(kind, ap.Secret, ap.ClientID); err != nil {
		return connection{}, err
	}
	return c, nil
}

func connectionChanges(was, now connection, recredential bool) []string {
	var changed []string
	for _, f := range []struct {
		field string
		same  bool
	}{
		{"card_url", now.cardURL == was.cardURL},
		{"auth_kind", now.auth.Kind == was.auth.Kind},
		{"secret", !recredential},
		{"role", now.role == was.role},
		{"write_mode", now.writeMode == was.writeMode},
		{"allow_private", now.allowPrivate == was.allowPrivate},
	} {
		if !f.same {
			changed = append(changed, f.field)
		}
	}
	return changed
}

func (s *Service) updateA2A(ctx context.Context, by auth.Principal, row dbsqlc.Agent, p Patch) (Agent, error) {
	if !isA2A(row) {
		return Agent{}, errA2AOnly
	}
	ahead, err := s.mergeA2A(ctx, by, row, p, nil)
	if err != nil {
		return Agent{}, err
	}
	if len(ahead.changed) == 0 {
		return s.one(ctx, by, row)
	}
	plan := func(current dbsqlc.Agent) (a2aChange, error) {
		c, err := s.mergeA2A(ctx, by, current, p, ahead.card)
		if err != nil || len(c.changed) == 0 {
			return c, err
		}
		return c, s.recheckA2A(ctx, by, current, c)
	}
	done, err := s.store.updateA2A(ctx, by, row.ID, plan, func(current dbsqlc.Agent) error { return permit(by, current, ActionUpdate) })
	if err != nil {
		return Agent{}, err
	}
	if len(done.changed) == 0 {
		return s.one(ctx, by, done.after)
	}
	if done.after.Name != done.before.Name {
		s.rename(ctx, by, done.after)
	}
	s.Logger.InfoContext(ctx, "A2A agent updated", slog.String("actor_id", by.ID), slog.String("custom_agent_id", row.ID.String()))
	return s.one(ctx, by, done.after)
}

func (s *Service) recheckA2A(ctx context.Context, by auth.Principal, row dbsqlc.Agent, c a2aChange) error {
	if row.Name != c.common.name {
		taken, err := s.store.nameTaken(ctx, c.common.name, row.ID)
		switch {
		case err != nil:
			return err
		case taken:
			return errNameTaken(c.common.name)
		}
	}
	if err := s.checkTell(ctx, row.TellUserIds, row.TellTeamIds, c.common); err != nil {
		return err
	}
	if !c.rescoped {
		return nil
	}
	return s.checkScope(ctx, by, c.common.datasources, c.common.folders)
}

func a2aParams(row dbsqlc.Agent, c a2aChange) dbsqlc.UpdateA2AAgentParams {
	params := dbsqlc.UpdateA2AAgentParams{
		ID: row.ID, Name: c.common.name, DatasourceUids: c.common.datasources, FolderIds: c.common.folders,
		TellUserIds: c.common.tellUsers, TellTeamIds: c.common.tellTeams,
		Role: optionalText(string(c.conn.role)), WriteMode: optionalText(c.conn.writeMode), AllowPrivate: c.conn.allowPrivate, PrivateGranted: c.conn.granted,
		CardUrl: optionalText(c.conn.cardURL), Card: row.Card, CardFetchedAt: row.CardFetchedAt, Skills: row.Skills,
		Binding: row.Binding, EndpointUrl: row.EndpointUrl, AuthKind: optionalText(string(c.conn.auth.Kind)), Secret: c.secret,
	}
	if c.card != nil {
		params.Card, params.Skills = c.card.card.Raw, c.card.skills
		params.Binding, params.EndpointUrl = optionalText(string(c.card.card.Binding)), optionalText(c.card.card.Endpoint)
		params.CardFetchedAt = pgtype.Timestamptz{Time: time.Now(), Valid: true}
	}
	return params
}

func (s *store) updateA2A(ctx context.Context, by auth.Principal, id pgtype.UUID, plan func(dbsqlc.Agent) (a2aChange, error), verify verifyFunc) (updated, error) {
	var out updated
	var wanted string
	err := s.locked(ctx, id, verify, func(q *dbsqlc.Queries, current dbsqlc.Agent) error {
		c, err := plan(current)
		if err != nil {
			return err
		}
		out = updated{before: current, after: current, changed: c.changed}
		if len(c.changed) == 0 {
			return nil
		}
		wanted = c.common.name
		before, err := snapshotOf(ctx, q, current)
		if err != nil {
			return err
		}
		if out.after, err = q.UpdateA2AAgent(ctx, a2aParams(current, c)); err != nil {
			return err
		}
		return recordVersion(ctx, q, by, before, snapshot{agent: out.after, triggers: before.triggers}, c.changed, editedByHand)
	})
	if db.ViolatedUnique(err) == nameKey {
		return updated{}, errNameTaken(wanted)
	}
	return out, err
}

var errNoReachMove = errors.New("the agent is not in a state this move leaves")

func (s *Service) SetReachable(ctx context.Context, id pgtype.UUID, reachable bool) error {
	action, to, event := ActionUnreachable, StateUnreachable, auditUnreachable
	if reachable {
		action, to, event = ActionReachable, StateActive, auditReachable
	}
	_, err := s.store.setState(ctx, id, to, recorded(ctx, event, map[string]any{}), func(current dbsqlc.Agent) error {
		if !isA2A(current) {
			return ErrNotFound
		}
		if _, ok := Machine.Find(State(current.State), action); !ok {
			return errNoReachMove
		}
		return nil
	})
	if errors.Is(err, errNoReachMove) {
		return nil
	}
	if err != nil {
		return err
	}
	s.Logger.InfoContext(ctx, "A2A agent reachability changed", slog.String("custom_agent_id", id.String()), slog.String("state", string(to)))
	return nil
}

func a2aOf(row dbsqlc.Agent) *A2A {
	if !isA2A(row) {
		return nil
	}
	out := &A2A{
		CardURL: row.CardUrl.String, Binding: row.Binding.String, EndpointURL: row.EndpointUrl.String,
		AuthKind: row.AuthKind.String, SecretSet: len(row.Secret) > 0,
		Role: row.Role.String, WriteMode: row.WriteMode.String, AllowPrivate: row.AllowPrivate, CardFetchedAt: row.CardFetchedAt.Time,
		Skills: []A2ASkill{},
	}
	_ = json.Unmarshal(row.Skills, &out.Skills)
	return out
}

func (s *Service) MayRunA2A(ctx context.Context, by auth.Principal, id pgtype.UUID) (bool, error) {
	row, err := s.open(ctx, by, id)
	switch {
	case errors.Is(err, ErrNotFound):
		return false, nil
	case err != nil:
		return false, err
	}
	run, _ := Machine.Find(StateActive, ActionRun)
	return isA2A(row) && slices.ContainsFunc(run.Who, capabilities(by, row)), nil
}

func (s *Service) A2ARunScope(ctx context.Context, by auth.Principal, id pgtype.UUID) (revisions.AgentScope, bool, error) {
	row, err := s.open(ctx, by, id)
	switch {
	case errors.Is(err, ErrNotFound):
		return revisions.AgentScope{}, false, nil
	case err != nil:
		return revisions.AgentScope{}, false, err
	}
	if !isA2A(row) || permit(by, row, ActionRun) != nil {
		return revisions.AgentScope{}, false, nil
	}
	return scopeOf(row, row.CostCapUsd), true, nil
}

type A2ACardPreview struct {
	Name        string
	Description string
	Binding     string
	EndpointURL string
	Streaming   bool
	Skills      []A2ASkill
}

func (s *Service) PreviewA2ACard(ctx context.Context, by auth.Principal, cardURL string, allowPrivate bool) (A2ACardPreview, error) {
	if !by.Role.AtLeast(auth.RoleAdmin) {
		return A2ACardPreview{}, needAdmin()
	}
	conn, err := cleanConnection(A2AInput{CardURL: cardURL, AllowPrivate: allowPrivate})
	if err != nil {
		return A2ACardPreview{}, err
	}
	conn.granted = conn.allowPrivate && by.Superuser()
	card, err := s.fetchCard(ctx, conn)
	if err != nil {
		return A2ACardPreview{}, err
	}
	skills := make([]A2ASkill, len(card.card.Skills))
	for i, sk := range card.card.Skills {
		skills[i] = A2ASkill(sk)
	}
	return A2ACardPreview{
		Name: card.card.Name, Description: card.card.Description, Binding: string(card.card.Binding),
		EndpointURL: card.card.Endpoint, Streaming: card.card.Streaming, Skills: skills,
	}, nil
}
