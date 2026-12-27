package audit

import (
	"maps"
	"slices"
	"unicode/utf8"
)

type Action string

type Category string

const (
	CategoryAuth         Category = "auth"
	CategoryAccess       Category = "access"
	CategoryContent      Category = "content"
	CategoryConversation Category = "conversation"
	CategoryAgent        Category = "agent"
	CategoryQuery        Category = "query"
	CategoryAdmin        Category = "admin"
	CategorySystem       Category = "system"
)

type Class string

const (
	ClassChange Class = "change"
	ClassAccess Class = "access"
)

type Spec struct {
	Category Category
	Class    Class
	Data     []string
}

const (
	ActionGap    Action = "audit.gap"
	ActionPrune  Action = "audit.prune"
	ActionRefuse Action = "request.refuse"

	ActionOAuthRegister  Action = "oauth.client_register"
	ActionOAuthAuthorize Action = "oauth.authorize"
	ActionOAuthExchange  Action = "oauth.token"
	ActionOAuthRevoke    Action = "oauth.revoke"
)

var (
	titleKeys         = []string{"title"}
	movedKeys         = []string{"title", "from_folder_id", "to_folder_id"}
	versionKeys       = []string{"version", "parent_version", "restored_from", "title", "summary"}
	annotKeys         = []string{"title", "panel_id", "tags", "time_from", "time_to"}
	alertKeys         = []string{"title", "severity", "service"}
	alertRuleKeys     = []string{"name", "state"}
	agentUpdateKeys   = []string{"version", "before", "after", "how"}
	agentKeys         = []string{"name", "from_name", "changed", "run_id", "spent_usd", "monthly_cap_usd", "count", "trigger_id", "trigger_kind", "trigger_state", "firing_id", "reason", "hop", "build_new", "protocol"}
	savedKeys         = []string{"title", "kind", "changed", "from_folder_id", "to_folder_id"}
	serviceKeys       = []string{"title", "changed"}
	obsKeys           = []string{"title", "from_title", "from_folder_id", "to_folder_id", "revision"}
	suggestionKeys    = []string{"title", "block_id", "block_kind", "block_title", "suggestion_id", "action"}
	followUpKeys      = []string{"title", "follow_up_id", "change"}
	blockKeys         = []string{"title", "block_id", "block_kind", "block_title", "state"}
	proposalKeys      = []string{"title", "revision", "base_version", "version", "subject"}
	knowledgeKeys     = []string{"title", "kind", "version", "changed", "from_file"}
	threadKeys        = []string{"object", "title", "version", "panel_id", "message_id", "resolved_by_version", "mentioned"}
	runKeys           = []string{"intent", "continues_id", "attempt", "result_version", "failure_code", "cost_usd", "dashboard_title", "panels_repaired", "result"}
	messageKeys       = []string{"anchor_kind", "body_length"}
	arrangeKeys       = []string{"title", "changed"}
	promptKeys        = []string{"changed", "from_name", "owner_id"}
	testKeys          = []string{"type", "host", "healthy"}
	connTestKeys      = []string{"host", "healthy"}
	fetchKeys         = []string{"host"}
	usageKeys         = []string{"model", "input_tokens", "output_tokens"}
	linkKeys          = []string{"object", "title", "prefix", "expires_at"}
	accessKeys        = []string{"object", "title", "general", "requested_by"}
	dsAccessKeys      = []string{"uid", "name", "requested_by"}
	accountKeys       = []string{"name", "role", "takes_runs", "takes_a2a_tasks", "key_id", "key_name", "expires_at", "renamed", "description_changed"}
	userKeys          = []string{"name", "email", "role", "from_role", "to_role", "manual", "source", "sessions", "grants", "changed"}
	webhookKeys       = []string{"name", "host", "event_types", "changes", "url_changed", "private"}
	grantKeys         = []string{"client", "user_id", "user_name", "mode", "reason"}
	domainKeys        = []string{"domain"}
	settingsKeys      = []string{"changed", "reset", "limits_changed"}
	renameKeys        = []string{"name"}
	moduleKeys        = []string{"enabled"}
	lifecycleKeys     = []string{"slug", "name", "rows"}
	modelProviderKeys = []string{"uid", "kind", "label", "host", "models", "changes", "key_changed"}
	grafanaKeys       = []string{"name", "host", "changes", "token_changed"}
	sourceKeys        = []string{"uid", "type", "name", "host", "changes", "address_changed", "settings_changed", "credentials_changed"}
	sourceGroupKeys   = []string{"uid", "name", "added", "removed"}
	audienceKeys      = []string{"uid", "type", "name", "host", "from", "to"}
	contextKeys       = []string{"name", "host", "private", "audience", "changes", "url_changed", "credential_changed"}
	probeKeys         = []string{"host", "private", "found", "new", "changed", "gone", "ignored"}
	toolKeys          = []string{"host", "private", "tool", "hash", "provisioned"}
	actionRequestKeys = []string{"source", "tool", "arguments", "digest", "failure"}
	callKeys          = []string{"host", "private", "tool", "arguments", "truncated"}
	sharingKeys       = []string{"admins_only", "admins_only_before"}
	gapKeys           = []string{"lost"}
	pruneKeys         = []string{"partitions", "before"}
	readKeys          = []string{"form", "since", "until", "query", "row_count"}
	searchKeys        = []string{"view", "field"}
	exportKeys        = []string{"format", "truncated"}
	jobKeys           = []string{"trigger", "duration_ms"}
	importKeys        = []string{"connection_id"}
	countKeys         = []string{"count"}
	providerKeys      = []string{"provider_error"}
	overflowKeys      = []string{"overflow"}
	streamKeys        = []string{"stream"}
	windowKeys        = []string{"from", "to"}
	queryKeys         = []string{"query", "row_count"}
	tokenKeys         = []string{"grant_type"}
	signInKeys        = []string{"sign_in_link"}
	deliverKeys       = []string{"event_type"}
	mailServerKeys    = []string{"host", "port", "security", "private", "from_address", "password_changed"}
	notificationKeys  = []string{"kind", "channel", "recipient_id"}

	expiryKeys       = []string{"expiry"}
	homeKeys         = []string{"dashboard_id"}
	renamedKeys      = []string{"from_title", "title"}
	permissionKeys   = []string{"added", "removed", "changed", "count_before", "count_after", "truncated"}
	memberKeys       = []string{"user_id", "user_name"}
	approvalRuleKeys = []string{"rules", "from_rules", "user_groups"}
	teamRenameKeys   = []string{"from_name"}
	membershipKeys   = []string{"role", "from_role", "teams", "grants", "folder_grants"}
)

func MessageData(body, anchorKind string) map[string]any {
	data := map[string]any{"body_length": utf8.RuneCountInString(body)}
	if anchorKind != "" {
		data["anchor_kind"] = anchorKind
	}
	return data
}

func change(c Category, data ...[]string) Spec {
	return Spec{Category: c, Class: ClassChange, Data: slices.Concat(data...)}
}

func access(c Category, data ...[]string) Spec {
	return Spec{Category: c, Class: ClassAccess, Data: slices.Concat(data...)}
}

var catalog = map[Action]Spec{
	"auth.login":               change(CategoryAuth, signInKeys),
	"auth.logout":              change(CategoryAuth),
	"oauth.client_register":    change(CategoryAuth),
	"oauth.authorize":          change(CategoryAuth),
	"oauth.token":              change(CategoryAuth, tokenKeys),
	"oauth.revoke":             change(CategoryAuth),
	"auth.login_failed":        access(CategoryAuth, countKeys, overflowKeys, providerKeys),
	"auth.credential_rejected": access(CategoryAuth, countKeys, overflowKeys),
	"auth.csrf_rejected":       access(CategoryAuth, countKeys, overflowKeys),
	"auth.workspace_refused":   access(CategoryAuth, countKeys, overflowKeys),
	"auth.scope_rejected":      access(CategoryAuth, countKeys, overflowKeys),
	"auth.cli_authorize":       change(CategoryAuth),
	"auth.cli_approve":         change(CategoryAuth),
	"auth.cli_login":           change(CategoryAuth),
	"auth.cli_logout":          change(CategoryAuth),
	"auth.session_end":         change(CategoryAuth),
	"auth.sessions_end_others": change(CategoryAuth, countKeys),
	"request.refuse":           access(CategoryAccess),

	"dashboard.view":   access(CategoryAccess, []string{"version"}),
	"observation.view": access(CategoryAccess, []string{"updated_at"}),
	"chat.view":        access(CategoryAccess, []string{"owner_id"}),
	"chat.list":        access(CategoryAccess, []string{"scope"}),
	"run.view":         access(CategoryAccess, []string{"owner_id"}),
	"run.list":         access(CategoryAccess, []string{"scope"}),
	"public_link.view": access(CategoryAccess),
	"audit.search":     access(CategoryAccess, readKeys, searchKeys),
	"audit.export":     access(CategoryAccess, readKeys, exportKeys),

	"audit.install_search": access(CategoryAccess, readKeys, searchKeys),

	"dashboard.create":            change(CategoryContent, versionKeys),
	"dashboard.update":            change(CategoryContent, versionKeys),
	"dashboard.restore":           change(CategoryContent, versionKeys),
	"dashboard.move":              change(CategoryContent, movedKeys),
	"dashboard.delete":            change(CategoryContent, titleKeys),
	"dashboard.undelete":          change(CategoryContent, titleKeys),
	"trash.purge":                 change(CategoryContent),
	"annotation.create":           change(CategoryContent, annotKeys),
	"annotation.update":           change(CategoryContent, annotKeys),
	"annotation.delete":           change(CategoryContent, annotKeys),
	"finding.create":              change(CategoryContent, titleKeys, []string{"agent_request_id"}),
	"alert.open":                  change(CategoryContent, alertKeys),
	"alert.resolve":               change(CategoryContent, alertKeys),
	"alert.give_verdict":          change(CategoryContent, alertKeys, []string{"verdict", "run_id"}),
	"alert.check_recovery":        change(CategoryContent, alertKeys, []string{"result"}),
	"alert_rule.create":           change(CategoryContent, alertRuleKeys),
	"alert_rule.update":           change(CategoryContent, alertRuleKeys),
	"alert_rule.delete":           change(CategoryContent, alertRuleKeys),
	"action_request.open":         change(CategoryAgent, actionRequestKeys),
	"action_request.approve":      change(CategoryAgent, actionRequestKeys),
	"action_request.reject":       change(CategoryAgent, actionRequestKeys),
	"action_request.add_approval": change(CategoryAgent, actionRequestKeys),
	"action_request.expire":       change(CategoryAgent, actionRequestKeys),
	"action_request.succeed":      change(CategoryAgent, actionRequestKeys),
	"action_request.fail":         change(CategoryAgent, actionRequestKeys),
	"action_request.lose":         change(CategoryAgent, actionRequestKeys),
	"finding.pin":                 change(CategoryContent, []string{"annotation_id"}),
	"saved_search.create":         change(CategoryContent, savedKeys),
	"saved_search.update":         change(CategoryContent, savedKeys),
	"saved_search.move":           change(CategoryContent, savedKeys),
	"saved_search.delete":         change(CategoryContent, savedKeys),
	"service.create":              change(CategoryContent, serviceKeys),
	"service.update":              change(CategoryContent, serviceKeys),
	"service.delete":              change(CategoryContent, serviceKeys),
	"custom_agent.create":         change(CategoryContent, agentKeys),
	"custom_agent.update":         change(CategoryContent, agentKeys, agentUpdateKeys),
	"custom_agent.pause":          change(CategoryContent, agentKeys),
	"custom_agent.resume":         change(CategoryContent, agentKeys),
	"custom_agent.stop":           change(CategoryContent, agentKeys),
	"custom_agent.delete":         change(CategoryContent, agentKeys),
	"custom_agent.run":            change(CategoryAgent, agentKeys),
	"custom_agent.pause_budget":   change(CategoryContent, agentKeys),
	"custom_agent.resume_budget":  change(CategoryContent, agentKeys),
	"custom_agent.pause_all":      change(CategoryContent, agentKeys),
	"custom_agent.resume_all":     change(CategoryContent, agentKeys),
	"custom_agent.unreachable":    change(CategoryContent, agentKeys),
	"custom_agent.reachable":      change(CategoryContent, agentKeys),
	"custom_agent.trigger_create": change(CategoryContent, agentKeys),
	"custom_agent.trigger_update": change(CategoryContent, agentKeys),
	"custom_agent.trigger_pause":  change(CategoryContent, agentKeys),
	"custom_agent.trigger_resume": change(CategoryContent, agentKeys),
	"custom_agent.trigger_delete": change(CategoryContent, agentKeys),
	"custom_agent.wake":           change(CategoryAgent, agentKeys),
	"custom_agent.wake_refuse":    change(CategoryAgent, agentKeys),
	"custom_agent.find":           change(CategoryAgent, agentKeys),
	"saved_prompt.create":         change(CategoryContent, promptKeys),
	"saved_prompt.update":         change(CategoryContent, promptKeys),
	"saved_prompt.share":          change(CategoryContent, promptKeys),
	"saved_prompt.unshare":        change(CategoryContent, promptKeys),
	"saved_prompt.delete":         change(CategoryContent, promptKeys),
	"observation.create":          change(CategoryContent, obsKeys),
	"observation.update":          change(CategoryContent, obsKeys),
	"observation.move":            change(CategoryContent, obsKeys),
	"observation.delete":          change(CategoryContent, obsKeys),
	"observation.undelete":        change(CategoryContent, obsKeys),
	"observation.resolve":         change(CategoryContent, obsKeys),
	"observation.reopen":          change(CategoryContent, obsKeys),
	"observation.publish":         change(CategoryContent, obsKeys),
	"observation.rca_withdraw":    change(CategoryContent, obsKeys),
	"observation.rca_undelete":    change(CategoryContent, obsKeys),
	"observation.block_add":       change(CategoryContent, blockKeys),
	"observation.block_update":    change(CategoryContent, blockKeys),
	"observation.block_keep":      change(CategoryContent, blockKeys),
	"observation.block_discard":   change(CategoryContent, blockKeys),
	"observation.block_remove":    change(CategoryContent, blockKeys),
	"observation.version_restore": change(CategoryContent, blockKeys),
	"observation.change_suggest":  change(CategoryContent, suggestionKeys),
	"observation.change_accept":   change(CategoryContent, suggestionKeys),
	"observation.change_reject":   change(CategoryContent, suggestionKeys),
	"observation.change_withdraw": change(CategoryContent, suggestionKeys),
	"observation.follow_up":       change(CategoryContent, followUpKeys),
	"observation.arrange":         change(CategoryContent, arrangeKeys),
	"observation.edit":            change(CategoryContent, arrangeKeys),
	"knowledge.create":            change(CategoryContent, knowledgeKeys),
	"knowledge.update":            change(CategoryContent, knowledgeKeys),
	"knowledge.delete":            change(CategoryContent, knowledgeKeys),
	"proposal.open":               change(CategoryContent, proposalKeys),
	"proposal.update":             change(CategoryContent, proposalKeys),
	"proposal.merge":              change(CategoryContent, proposalKeys),
	"proposal.discard":            change(CategoryContent, proposalKeys),
	"folder.create":               change(CategoryContent, titleKeys),
	"folder.rename":               change(CategoryContent, renamedKeys),
	"folder.delete":               change(CategoryContent),
	"home_dashboard.set":          change(CategoryContent, homeKeys),
	"home_dashboard.clear":        change(CategoryContent, homeKeys),
	"grafana_import.start":        change(CategoryContent, importKeys),
	"grafana_import.cancel":       change(CategoryContent, importKeys),

	"thread.open":                 change(CategoryConversation, threadKeys, messageKeys),
	"thread.message":              change(CategoryConversation, threadKeys, messageKeys),
	"thread.message_edit":         change(CategoryConversation, threadKeys),
	"thread.message_delete":       change(CategoryConversation, threadKeys),
	"thread.resolve":              change(CategoryConversation, threadKeys),
	"thread.reopen":               change(CategoryConversation, threadKeys),
	"thread.mention":              change(CategoryConversation, threadKeys),
	"thread.agent_set":            change(CategoryConversation),
	"chat.create":                 change(CategoryConversation),
	"chat.turn":                   change(CategoryConversation, messageKeys),
	"chat.archive":                change(CategoryConversation),
	"chat.scope":                  change(CategoryConversation),
	"chat.responder":              change(CategoryConversation),
	"chat.queue_turn":             change(CategoryConversation, messageKeys),
	"chat.unqueue_turn":           change(CategoryConversation),
	"message.post":                change(CategoryConversation, messageKeys),
	"run.share":                   change(CategoryConversation, []string{"finding_id", "on_the_page"}),
	"run.withdraw":                change(CategoryConversation, []string{"finding_id"}),
	"finding.apply":               change(CategoryConversation, []string{"run_id"}),
	"finding.save_as_observation": change(CategoryConversation),
	"finding.propose":             change(CategoryConversation),

	"run.queue":         change(CategoryAgent, runKeys),
	"run.start":         change(CategoryAgent, runKeys),
	"run.finish":        change(CategoryAgent, runKeys, usageKeys),
	"run.cancel":        change(CategoryAgent, runKeys),
	"run.conclude":      change(CategoryAgent, runKeys),
	"run.release":       change(CategoryAgent, runKeys),
	"run.keep":          change(CategoryAgent, runKeys),
	"run.discard_draft": change(CategoryAgent, runKeys),
	"run.await_input":   change(CategoryAgent, runKeys),
	"run.answer":        change(CategoryAgent, runKeys),
	"run.retry":         change(CategoryAgent),
	"run.rerun":         change(CategoryAgent),
	"run.continue":      change(CategoryAgent),
	"run.resume":        change(CategoryAgent),
	"run.update":        change(CategoryAgent),
	"run.archive":       change(CategoryAgent),
	"run.unarchive":     change(CategoryAgent),
	"agent.update":      change(CategoryAdmin),
	"agent.tool_call":   access(CategoryAgent),
	"a2a.task_start":    change(CategoryAgent, []string{"skill", "context_id"}),
	"a2a.task_cancel":   change(CategoryAgent, []string{"context_id"}),
	"a2a.push_config":   change(CategoryAgent, []string{"host", "deleted"}),
	"mcp_source.call":   access(CategoryAgent, callKeys),

	"query.run": access(CategoryQuery, streamKeys, windowKeys, queryKeys),

	"user.role_change":                   change(CategoryAdmin, userKeys),
	"user.sign_out_everywhere":           change(CategoryAdmin, userKeys),
	"user.invite":                        change(CategoryAdmin, userKeys),
	"user.invite_update":                 change(CategoryAdmin, userKeys),
	"user.invite_withdraw":               change(CategoryAdmin, userKeys),
	"user.provision":                     change(CategoryAdmin, userKeys),
	"user.identity_change":               change(CategoryAdmin, userKeys),
	"user.deactivate":                    change(CategoryAdmin, userKeys),
	"user.reactivate":                    change(CategoryAdmin, userKeys),
	"user.remove":                        change(CategoryAdmin, userKeys),
	"service_account.create":             change(CategoryAdmin, accountKeys),
	"service_account.update":             change(CategoryAdmin, accountKeys),
	"service_account.delete":             change(CategoryAdmin, accountKeys),
	"service_account.key_create":         change(CategoryAdmin, accountKeys),
	"service_account.key_update":         change(CategoryAdmin, accountKeys, expiryKeys),
	"service_account.key_revoke":         change(CategoryAdmin, accountKeys),
	"webhook.create":                     change(CategoryAdmin, webhookKeys),
	"webhook.update":                     change(CategoryAdmin, webhookKeys),
	"webhook.secret_rotate":              change(CategoryAdmin, webhookKeys),
	"webhook.delete":                     change(CategoryAdmin, webhookKeys),
	"webhook.skip":                       change(CategoryAdmin),
	"mail_server.update":                 change(CategoryAdmin, mailServerKeys),
	"mail_server.delete":                 change(CategoryAdmin, mailServerKeys),
	"notification.test":                  change(CategoryAdmin, countKeys),
	"workspace.secret_key_rotate":        change(CategoryAdmin),
	"model_provider.create":              change(CategoryAdmin, modelProviderKeys),
	"model_provider.update":              change(CategoryAdmin, modelProviderKeys),
	"model_provider.delete":              change(CategoryAdmin, modelProviderKeys),
	"workspace.settings_update":          change(CategoryAdmin, settingsKeys),
	"workspace.rename":                   change(CategoryAdmin, renameKeys),
	"agent_module.toggle":                change(CategoryAdmin, moduleKeys),
	"workspace.create":                   change(CategoryAdmin, lifecycleKeys),
	"workspace.suspend":                  change(CategoryAdmin, lifecycleKeys),
	"workspace.resume":                   change(CategoryAdmin, lifecycleKeys),
	"workspace.delete":                   change(CategoryAdmin, lifecycleKeys),
	"workspace.purge":                    change(CategoryAdmin, lifecycleKeys),
	"workspace.update":                   change(CategoryAdmin, lifecycleKeys),
	"member.add":                         change(CategoryAdmin, memberKeys, membershipKeys),
	"member.set_role":                    change(CategoryAdmin, memberKeys, membershipKeys),
	"member.remove":                      change(CategoryAdmin, memberKeys, membershipKeys),
	"install_superuser.grant":            change(CategoryAdmin, memberKeys),
	"install_superuser.revoke":           change(CategoryAdmin, memberKeys),
	"license.load":                       change(CategoryAdmin),
	"webhook.test":                       change(CategoryAdmin),
	"mcp_client.connect":                 change(CategoryAdmin, grantKeys),
	"mcp_client.disconnect":              change(CategoryAdmin, grantKeys),
	"mcp_client.update":                  change(CategoryAdmin),
	"mcp_client.deny":                    change(CategoryAdmin),
	"outbound_domain.add":                change(CategoryAdmin, domainKeys),
	"outbound_domain.remove":             change(CategoryAdmin, domainKeys),
	"grafana_connection.create":          change(CategoryAdmin, grafanaKeys),
	"grafana_connection.update":          change(CategoryAdmin, grafanaKeys),
	"grafana_connection.delete":          change(CategoryAdmin, grafanaKeys),
	"datasource.create":                  change(CategoryAdmin, sourceKeys),
	"datasource.update":                  change(CategoryAdmin, sourceKeys),
	"datasource.delete":                  change(CategoryAdmin, sourceKeys),
	"datasource.audience_change":         change(CategoryAdmin, audienceKeys),
	"datasource.user_groups_change":      change(CategoryAdmin, sourceGroupKeys),
	"datasource.test":                    change(CategoryAdmin, testKeys),
	"grafana_connection.test":            change(CategoryAdmin, connTestKeys),
	"grafana_connection.fetch_dashboard": change(CategoryAdmin, fetchKeys),
	"mcp_source.create":                  change(CategoryAdmin, contextKeys),
	"mcp_source.update":                  change(CategoryAdmin, contextKeys),
	"mcp_source.delete":                  change(CategoryAdmin, contextKeys),
	"mcp_source.discover":                change(CategoryAdmin, probeKeys),
	"mcp_source.approve":                 change(CategoryAdmin, toolKeys),
	"mcp_source.revoke":                  change(CategoryAdmin, toolKeys),
	"public_link.create":                 change(CategoryAdmin, linkKeys),
	"public_link.update":                 change(CategoryAdmin, linkKeys, expiryKeys),
	"public_link.revoke":                 change(CategoryAdmin, linkKeys),
	"access_request.open":                change(CategoryAdmin, accessKeys),
	"access_request.grant":               change(CategoryAdmin, accessKeys),
	"datasource_access.request":          change(CategoryAdmin, dsAccessKeys),
	"datasource_access.grant":            change(CategoryAdmin, dsAccessKeys),
	"datasource_access.decline":          change(CategoryAdmin, dsAccessKeys),
	"datasource_access.cancel":           change(CategoryAdmin, dsAccessKeys),
	"folder.permissions_change":          change(CategoryAdmin, permissionKeys, sharingKeys),
	"team.create":                        change(CategoryAdmin),
	"team.rename":                        change(CategoryAdmin, teamRenameKeys),
	"team.delete":                        change(CategoryAdmin),
	"team.member_add":                    change(CategoryAdmin, memberKeys),
	"team.member_remove":                 change(CategoryAdmin, memberKeys),
	"action.run":                         change(CategoryAdmin),
	"action_approval_rules.update":       change(CategoryAdmin, approvalRuleKeys),

	"server.start":         change(CategorySystem),
	"server.stop":          change(CategorySystem),
	"migration.apply":      change(CategorySystem),
	"provision.apply":      change(CategorySystem),
	"job.run":              change(CategorySystem, jobKeys),
	"webhook.deliver":      access(CategorySystem, deliverKeys),
	"notification.deliver": access(CategorySystem, notificationKeys),
	ActionPrune:            change(CategorySystem, pruneKeys),
	ActionGap:              change(CategorySystem, gapKeys),
}

var foldedActions = []Action{"auth.login_failed", "auth.credential_rejected", "auth.csrf_rejected", "auth.scope_rejected", "auth.workspace_refused"}

var installActions = []Action{
	"auth.login", "auth.login_failed", "auth.credential_rejected", "auth.csrf_rejected", "auth.scope_rejected", "auth.workspace_refused",
	"auth.cli_authorize", "auth.cli_approve", "auth.cli_login", "auth.cli_logout",
	"auth.session_end", "auth.sessions_end_others",
	"workspace.create", "workspace.update", "workspace.suspend", "workspace.resume", "workspace.delete", "workspace.purge",
	"member.add", "member.set_role", "member.remove", "install_superuser.grant", "install_superuser.revoke",
	"license.load", "audit.install_search",
	"user.sign_out_everywhere", "user.provision", "user.identity_change", "user.deactivate", "user.reactivate", "user.remove",
}

func InstallLevel(a Action) bool {
	return slices.Contains(installActions, a)
}

func Lookup(a Action) (Spec, bool) {
	s, ok := catalog[a]
	return s, ok
}

func Actions() []Action {
	return slices.Sorted(maps.Keys(catalog))
}
