package studio

import (
	"fmt"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/usertext"
)

type checked struct {
	name         string
	instructions string
	datasources  []string
	folders      []pgtype.UUID
	tools        []string
	tellUsers    []pgtype.UUID
	tellTeams    []pgtype.UUID
	model        *string
	effort       *string
	costCap      float64
	monthlyCap   float64
}

func invalid(format string, args ...any) *InvalidInputError {
	return &InvalidInputError{Code: CodeInvalid, Message: fmt.Sprintf(format, args...)}
}

func cleanText(field, raw string, rule usertext.Rule) (string, error) {
	cleaned, err := usertext.Clean(field, raw, rule)
	if err != nil {
		return "", &InvalidInputError{Code: CodeInvalid, Message: err.Error(), Cause: err}
	}
	return cleaned, nil
}

func cleanList(field string, in []string, limit int) ([]string, error) {
	out := make([]string, 0, len(in))
	for _, raw := range in {
		item, err := cleanText(field, raw, usertext.Line(maxIdentifierRunes))
		if err != nil {
			return nil, err
		}
		if !slices.Contains(out, item) {
			out = append(out, item)
		}
	}
	if len(out) > limit {
		return nil, invalid("%s takes at most %d entries; got %d", field, limit, len(out))
	}
	return out, nil
}

func cleanIDs(field string, in []pgtype.UUID, limit int) ([]pgtype.UUID, error) {
	out := make([]pgtype.UUID, 0, len(in))
	for _, id := range in {
		if !id.Valid {
			return nil, invalid("%s holds an empty id", field)
		}
		if !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	if len(out) > limit {
		return nil, invalid("%s takes at most %d entries; got %d", field, limit, len(out))
	}
	return out, nil
}

func cleanChoice(raw *string) *string {
	if raw == nil {
		return nil
	}
	trimmed := strings.TrimSpace(*raw)
	if trimmed == "" {
		return nil
	}
	return &trimmed
}

func cleanCostCap(raw *float64) (float64, error) {
	if raw == nil {
		return DefaultCostCapUSD, nil
	}
	if !(*raw > 0) || *raw > MaxCostCapUSD {
		return 0, invalid("cost_cap_usd must be above 0 and at most %g", MaxCostCapUSD)
	}
	return *raw, nil
}

func cleanMonthlyCap(raw *float64) (float64, error) {
	if raw == nil {
		return DefaultMonthlyCapUSD, nil
	}
	if !(*raw > 0) || *raw > MaxMonthlyCapUSD {
		return 0, invalid("monthly_cap_usd must be above 0 and at most %g", MaxMonthlyCapUSD)
	}
	return *raw, nil
}

func clean(in Input) (checked, error) {
	var out checked
	var err error
	if out.name, err = cleanText("name", in.Name, usertext.Line(MaxNameRunes)); err != nil {
		return checked{}, err
	}
	if out.instructions, err = cleanText("instructions", in.Instructions, usertext.Text(MaxInstructionRunes)); err != nil {
		return checked{}, err
	}
	if out.datasources, err = cleanList("datasource_uids", in.DatasourceUIDs, MaxDatasources); err != nil {
		return checked{}, err
	}
	if out.folders, err = cleanIDs("folder_ids", in.FolderIDs, MaxFolders); err != nil {
		return checked{}, err
	}
	if out.tools, err = cleanList("tools", in.Tools, MaxTools); err != nil {
		return checked{}, err
	}
	if out.tellUsers, err = cleanIDs("tell_user_ids", in.TellUserIDs, MaxTell); err != nil {
		return checked{}, err
	}
	if out.tellTeams, err = cleanIDs("tell_team_ids", in.TellTeamIDs, MaxTell); err != nil {
		return checked{}, err
	}
	out.model, out.effort = cleanChoice(in.Model), cleanChoice(in.Effort)
	if out.costCap, err = cleanCostCap(in.CostCapUSD); err != nil {
		return checked{}, err
	}
	if out.monthlyCap, err = cleanMonthlyCap(in.MonthlyCapUSD); err != nil {
		return checked{}, err
	}
	if out.costCap > out.monthlyCap {
		return checked{}, invalid("cost_cap_usd cannot be above monthly_cap_usd")
	}
	return out, nil
}
