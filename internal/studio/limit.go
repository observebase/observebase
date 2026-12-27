package studio

import (
	"encoding/json"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/db/dbsqlc"
)

type Limit struct {
	Given bool
	USD   *float64
}

func LimitOf(usd *float64) Limit { return Limit{Given: true, USD: usd} }

func (l *Limit) UnmarshalJSON(raw []byte) error {
	l.Given = true
	return json.Unmarshal(raw, &l.USD)
}

func (l Limit) MarshalJSON() ([]byte, error) { return json.Marshal(l.USD) }

func (l Limit) Or(otherwise *float64) *float64 {
	if l.Given {
		return l.USD
	}
	return otherwise
}

func a2aLimits() checked {
	perRun, perMonth := a2aCostCapUSD, DefaultMonthlyCapUSD
	return checked{costCap: &perRun, monthlyCap: &perMonth}
}

func SameLimit(a, b *float64) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func floatPtr(v pgtype.Float8) *float64 {
	if !v.Valid {
		return nil
	}
	return &v.Float64
}

func float(v *float64) pgtype.Float8 {
	if v == nil {
		return pgtype.Float8{}
	}
	return pgtype.Float8{Float64: *v, Valid: true}
}

func limited(row dbsqlc.Agent) bool { return row.CostCapUsd.Valid || row.MonthlyCapUsd.Valid }

func (c checked) limited() bool { return c.costCap != nil || c.monthlyCap != nil }
