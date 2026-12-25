package proxyhttp

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"log/slog"
	"maps"
	"slices"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/queryproxy"
	"github.com/observebase/observebase/internal/ttlcache"
	"github.com/observebase/observebase/pkg/spec"
)

const (
	resultTTL          = 10 * time.Second
	resultMaxCost      = 64 << 20
	resultMaxEntry     = 4 << 20
	valuesMaxCost      = 8 << 20
	valuesMaxEntry     = 1 << 20
	maxResponseBytes   = 32 << 20
	specCacheEntries   = 256
	runTimeout         = time.Minute
	valuesResolution   = 10
	valuesEntryBase    = 64
	valuesItemOverhead = 16
	dataEntryBase      = 512
)

type cacheKey [sha256.Size]byte

type specKey struct {
	id      pgtype.UUID
	version int
}

type loadedVersion struct {
	dashboard *spec.Dashboard
	usesUser  bool
}

type queryMeta struct {
	Ref       string          `json:"ref"`
	Kind      queryproxy.Kind `json:"kind"`
	StepMS    int64           `json:"step_ms"`
	Exemplars string          `json:"exemplars,omitempty"`
	Executed  string          `json:"executed,omitempty"`
}

type dataEntry struct {
	frames    json.RawMessage
	exemplars json.RawMessage
	queries   []queryMeta
	kind      queryproxy.Kind
	from      time.Time
	to        time.Time
	step      time.Duration
	meta      resultMeta
	canPage   bool

	executedAt time.Time
}

type valuesEntry struct {
	values    []string
	texts     []string
	truncated bool
}

func newValuesEntry(options []spec.VariableOption, truncated bool) valuesEntry {
	entry := valuesEntry{values: spec.OptionValues(options), truncated: truncated}
	if slices.ContainsFunc(options, func(o spec.VariableOption) bool { return o.Text != o.Value }) {
		entry.texts = spec.OptionTexts(options)
	}
	return entry
}

type caches struct {
	specs       *ttlcache.Cache[specKey, loadedVersion]
	data        *ttlcache.Cache[cacheKey, dataEntry]
	dataFlights *ttlcache.Group[dataEntry]
	values      *ttlcache.Cache[cacheKey, valuesEntry]
}

func newCaches(logger *slog.Logger) *caches {
	return &caches{
		specs:       ttlcache.NewCounted[specKey, loadedVersion]("dashboard_specs", 0, specCacheEntries),
		data:        ttlcache.New[cacheKey, dataEntry]("panel_data", resultTTL, resultMaxCost),
		dataFlights: ttlcache.NewGroup[dataEntry](runTimeout, logger),
		values:      ttlcache.New[cacheKey, valuesEntry]("variable_options", resultTTL, valuesMaxCost),
	}
}

func (e dataEntry) cost() int64 { return int64(dataEntryBase + len(e.frames) + len(e.exemplars)) }

func (e valuesEntry) cost() int64 {
	cost := int64(valuesEntryBase)
	for _, v := range e.values {
		cost += int64(len(v)) + valuesItemOverhead
	}
	for _, t := range e.texts {
		cost += int64(len(t)) + valuesItemOverhead
	}
	return cost
}

type keyBuilder struct{ buf []byte }

func (k *keyBuilder) text(s string) {
	k.buf = binary.BigEndian.AppendUint64(k.buf, uint64(len(s)))
	k.buf = append(k.buf, s...)
}

func (k *keyBuilder) number(n int64) {
	k.buf = binary.AppendVarint(k.buf, n)
}

func (k *keyBuilder) selections(selections map[string]queryproxy.Selection) {
	k.number(int64(len(selections)))
	for _, name := range slices.Sorted(maps.Keys(selections)) {
		sel := selections[name]
		k.text(name)
		if sel.All {
			k.number(1)
		} else {
			k.number(0)
		}
		k.number(int64(len(sel.Values)))
		for _, value := range sel.Values {
			k.text(value)
		}
	}
}

func (k *keyBuilder) unsigned(n uint64) {
	k.buf = binary.BigEndian.AppendUint64(k.buf, n)
}

func (k *keyBuilder) sum() cacheKey { return sha256.Sum256(k.buf) }

const restrictedScope = "\x00restricted"

func (h *Handler) cacheScope(ctx context.Context, v loadedVersion) (held context.Context, user datasource.QueryUser, scope string) {
	principal, _ := auth.FromContext(ctx)
	user = queryproxy.UserFor(principal)
	if v.usesUser {
		scope = principalScope(principal.Kind, user)
	}
	held, granted := h.registry.HoldGrants(ctx)
	if datasource.ReadsRestricted(ctx) {
		scope += restrictedScope
	} else if len(granted) > 0 {
		scope += grantedScope(granted)
	}
	return held, user, scope
}

func grantedScope(uids []string) string {
	var k keyBuilder
	k.text("granted")
	for _, uid := range uids {
		k.text(uid)
	}
	sum := k.sum()
	return string(sum[:])
}

func principalScope(kind auth.PrincipalKind, user datasource.QueryUser) string {
	var k keyBuilder
	k.text(string(kind))
	k.text(user.ID)
	k.text(user.Login)
	k.text(user.Email)
	k.text(user.Name)
	sum := k.sum()
	return string(sum[:])
}

func dataKey(generation uint64, id pgtype.UUID, version int, panelID string, kind queryproxy.Kind, al alignment, selections map[string]queryproxy.Selection, principal string) cacheKey {
	var k keyBuilder
	k.text("data")
	k.unsigned(generation)
	k.text(string(id.Bytes[:]))
	k.number(int64(version))
	k.text(panelID)
	k.text(string(kind))
	k.number(al.rng.From.UnixMilli())
	k.number(al.rng.To.UnixMilli())
	k.number(al.step.Milliseconds())
	k.text(al.zone.String())
	k.selections(selections)
	k.text(principal)
	return k.sum()
}

func valuesKey(generation uint64, id pgtype.UUID, version int, name string, from, to time.Time, earlier map[string]queryproxy.Selection, principal string) cacheKey {
	var k keyBuilder
	k.text("values")
	k.unsigned(generation)
	k.text(string(id.Bytes[:]))
	k.number(int64(version))
	k.text(name)
	k.number(from.Unix() / valuesResolution)
	k.number(to.Unix() / valuesResolution)
	k.selections(earlier)
	k.text(principal)
	return k.sum()
}
