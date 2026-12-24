package audit

import (
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/db/dbsqlc"
)

func columnsOf(batch []dbsqlc.InsertAuditEventParams) dbsqlc.InsertAuditEventsParams {
	n := len(batch)
	c := dbsqlc.InsertAuditEventsParams{
		WorkspaceIds: make([]pgtype.UUID, 0, n), Ids: make([]pgtype.UUID, 0, n), OccurredAts: make([]pgtype.Timestamptz, 0, n),
		Categories: make([]string, 0, n), Actions: make([]string, 0, n), Outcomes: make([]string, 0, n), Reasons: make([]string, 0, n),
		Statuses: make([]int32, 0, n), DurationMss: make([]int32, 0, n), ActorKinds: make([]string, 0, n), ActorIds: make([]pgtype.UUID, 0, n),
		ActorNames: make([]string, 0, n), ActorRoles: make([]string, 0, n), Initiators: make([]string, 0, n), AgentIds: make([]pgtype.UUID, 0, n),
		AgentNames: make([]string, 0, n), RunIds: make([]pgtype.UUID, 0, n), AuthMethods: make([]string, 0, n), CredentialIds: make([]string, 0, n),
		Origins: make([]string, 0, n), OriginClients: make([]string, 0, n), Tools: make([]string, 0, n), ClientIps: make([]string, 0, n),
		UserAgents: make([]string, 0, n), RequestIds: make([]pgtype.UUID, 0, n), TraceIds: make([]string, 0, n), HttpMethods: make([]string, 0, n),
		Routes: make([]string, 0, n), TargetKinds: make([]string, 0, n), TargetIds: make([]string, 0, n), TargetNames: make([]string, 0, n),
		FolderIds: make([]pgtype.UUID, 0, n), DashboardIds: make([]pgtype.UUID, 0, n), ObservationIds: make([]pgtype.UUID, 0, n),
		ThreadIds: make([]pgtype.UUID, 0, n), ChatIds: make([]pgtype.UUID, 0, n), DatasourceUids: make([]string, 0, n), Data: make([][]byte, 0, n),
		ActivitySeqs: make([]int64, 0, n), ServerIds: make([]string, 0, n), ServerVersions: make([]string, 0, n),
	}
	for _, r := range batch {
		c.WorkspaceIds = append(c.WorkspaceIds, r.WorkspaceID)
		c.Ids = append(c.Ids, r.ID)
		c.OccurredAts = append(c.OccurredAts, r.OccurredAt)
		c.Categories = append(c.Categories, r.Category)
		c.Actions = append(c.Actions, r.Action)
		c.Outcomes = append(c.Outcomes, r.Outcome)
		c.Reasons = append(c.Reasons, r.Reason.String)
		c.Statuses = append(c.Statuses, absentAsMinusOne(r.Status))
		c.DurationMss = append(c.DurationMss, absentAsMinusOne(r.DurationMs))
		c.ActorKinds = append(c.ActorKinds, r.ActorKind)
		c.ActorIds = append(c.ActorIds, r.ActorID)
		c.ActorNames = append(c.ActorNames, r.ActorName.String)
		c.ActorRoles = append(c.ActorRoles, r.ActorRole.String)
		c.Initiators = append(c.Initiators, r.Initiator)
		c.AgentIds = append(c.AgentIds, r.AgentID)
		c.AgentNames = append(c.AgentNames, r.AgentName.String)
		c.RunIds = append(c.RunIds, r.RunID)
		c.AuthMethods = append(c.AuthMethods, r.AuthMethod.String)
		c.CredentialIds = append(c.CredentialIds, r.CredentialID.String)
		c.Origins = append(c.Origins, r.Origin)
		c.OriginClients = append(c.OriginClients, r.OriginClient.String)
		c.Tools = append(c.Tools, r.Tool.String)
		c.ClientIps = append(c.ClientIps, addressOf(r))
		c.UserAgents = append(c.UserAgents, r.UserAgent.String)
		c.RequestIds = append(c.RequestIds, r.RequestID)
		c.TraceIds = append(c.TraceIds, r.TraceID.String)
		c.HttpMethods = append(c.HttpMethods, r.HttpMethod.String)
		c.Routes = append(c.Routes, r.Route.String)
		c.TargetKinds = append(c.TargetKinds, r.TargetKind.String)
		c.TargetIds = append(c.TargetIds, r.TargetID.String)
		c.TargetNames = append(c.TargetNames, r.TargetName.String)
		c.FolderIds = append(c.FolderIds, r.FolderID)
		c.DashboardIds = append(c.DashboardIds, r.DashboardID)
		c.ObservationIds = append(c.ObservationIds, r.ObservationID)
		c.ThreadIds = append(c.ThreadIds, r.ThreadID)
		c.ChatIds = append(c.ChatIds, r.ChatID)
		c.DatasourceUids = append(c.DatasourceUids, r.DatasourceUid.String)
		c.Data = append(c.Data, r.Data)
		c.ActivitySeqs = append(c.ActivitySeqs, seqOrMinusOne(r.ActivitySeq))
		c.ServerIds = append(c.ServerIds, r.ServerID)
		c.ServerVersions = append(c.ServerVersions, r.ServerVersion)
	}
	return c
}

func absentAsMinusOne(v pgtype.Int4) int32 {
	if !v.Valid {
		return -1
	}
	return v.Int32
}

func seqOrMinusOne(v pgtype.Int8) int64 {
	if !v.Valid {
		return -1
	}
	return v.Int64
}

func addressOf(r dbsqlc.InsertAuditEventParams) string {
	if r.ClientIp == nil {
		return ""
	}
	return r.ClientIp.String()
}
