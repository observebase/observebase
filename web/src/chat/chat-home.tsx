import { roleAtLeast } from "@/lib/roles"
import { useState, type ReactNode } from "react"
import { useQuery, useQueryClient } from "@tanstack/react-query"
import { useNavigate, useRouteContext } from "@tanstack/react-router"

import { useServerOffers } from "@/api/me"
import { FirstSetup } from "@/scope/first-setup"
import { ScopeBar } from "@/scope/scope-bar"
import { draftOf, turnScopeOf, type ScopeDraft } from "@/scope/scope"
import { scopePlaceholder } from "./start-model"
import { agentZone } from "@/lib/preferences"
import { useNarrow } from "@/lib/use-narrow"

import { ComposerDock } from "@/components/composer-dock"
import { Composer } from "@/conversation/composer"
import { ungated } from "@/conversation/delivery"
import { useComposer } from "@/conversation/use-composer"
import { latestDashboardQuery } from "@/dashboards/queries"
import { DashboardsSection } from "@/home/dashboards-section"
import {
  noDatasourcePlaceholder,
  useNoAddedDatasource,
  useNoDatasource,
} from "@/home/no-datasources"
import { askLink } from "@/lib/links"
import { SavedPrompts } from "@/prompts/saved-prompts"
import { dashboardTitlesQuery } from "@/shell/palette-queries"

import type { AskKind } from "./ask-search"
import { AgentOffNote } from "./no-agent-note"
import { useOpenSentTurn } from "./open-sent"
import { RecentChats } from "./recent-chats"
import { useExamples } from "./use-examples"

type Props = {
  initialPrompt?: string | undefined
  dashboardId?: string | undefined
  kind?: AskKind | undefined
  notice?: ReactNode
}

function HomeComposer({
  initialPrompt,
  kind,
  about,
  scope,
  disabled,
  onRemoveDashboard,
}: {
  initialPrompt?: string | undefined
  kind: AskKind | undefined
  about: { id: string; title: string } | undefined
  scope: ScopeDraft
  disabled: boolean
  onRemoveDashboard: () => void
}) {
  const noDatasource = useNoDatasource()
  const narrow = useNarrow()
  const contextChips =
    about === undefined
      ? []
      : [
          {
            id: "dashboard",
            label: `Dashboard: ${about.title}`,
            onRemove: onRemoveDashboard,
            covers: { kind: "dashboard" as const, id: about.id },
          },
        ]
  const model = useComposer({
    subject: about === undefined ? null : { kind: "dashboard", id: about.id },
    place: { kind: "chat", chatId: null },
    scope: turnScopeOf(scope),
    contextChips,
    gate: ungated,
    initialText: initialPrompt,
    initialCommand: kind,
    onSent: useOpenSentTurn(),
  })
  return (
    <Composer
      model={model}
      size="full"
      rows={3}
      disabled={disabled || noDatasource}
      contextChips={contextChips}
      placeholder={
        noDatasource ? noDatasourcePlaceholder : scopePlaceholder(scope, narrow)
      }
      autoFocus
      promptPicker
    />
  )
}

function useAskedDashboard(dashboardId: string | undefined) {
  const dashboards = useQuery(dashboardTitlesQuery())
  const queryClient = useQueryClient()

  const listed = dashboards.data?.find(
    (dashboard) => dashboard.id === dashboardId
  )
  const lookup = useQuery({
    ...latestDashboardQuery(queryClient, dashboardId ?? ""),
    enabled:
      dashboardId !== undefined &&
      !dashboards.isPending &&
      listed === undefined,
    retry: false,
  })
  const found =
    listed ??
    (lookup.data === undefined
      ? undefined
      : {
          id: lookup.data.dashboard.id,
          title: lookup.data.dashboard.title,
          canComment: lookup.data.dashboard.permissions.comment,
        })
  const about = found?.canComment === true ? found : undefined
  const unaskable = found?.canComment === false ? found : undefined
  const resolving =
    dashboardId !== undefined &&
    found === undefined &&
    (dashboards.isPending || lookup.isLoading)
  return { about, unaskable, resolving }
}

export function ChatHome({ initialPrompt, dashboardId, kind, notice }: Props) {
  const { principal } = useRouteContext({ from: "/_authed" })
  const [scope, setScope] = useState(() => draftOf(null, agentZone(undefined)))
  const { agentOff } = useExamples()
  const builtinOff = !useServerOffers().builtin_agent
  const noDatasource = useNoDatasource()
  const noneAdded = useNoAddedDatasource()
  const navigate = useNavigate()
  const { about, unaskable, resolving } = useAskedDashboard(dashboardId)

  return (
    <div className="flex min-h-full w-full flex-col items-center">
      <div className="flex w-full max-w-[820px] flex-1 flex-col gap-7 pb-8 narrow:gap-5">
        <div className="-mt-1 narrow:-mt-[5px]">
          <ScopeBar
            value={scope}
            onChange={setScope}
            editable={!noDatasource}
            admin={roleAtLeast(principal.role, "admin")}
          />
        </div>
        <div className="flex flex-col gap-1.5 pt-[38px] narrow:pt-3">
          <h1 className="text-[28px] font-semibold tracking-[-0.01em] narrow:text-[24px]">
            What do you want to see?
          </h1>
        </div>
        {notice}
        {builtinOff ? <AgentOffNote /> : null}
        {agentOff ? <DashboardsSection /> : null}
        {noneAdded ? <FirstSetup /> : null}
        <RecentChats />
        <SavedPrompts />
      </div>
      <ComposerDock>
        {unaskable === undefined ? null : (
          <p className="pb-1.5 text-center text-xs text-muted-foreground">
            You cannot ask about {unaskable.title}, because you cannot comment
            on it; this message asks without it.
          </p>
        )}
        <HomeComposer
          key={`${kind ?? ""}:${initialPrompt ?? ""}`}
          initialPrompt={initialPrompt}
          kind={kind}
          about={about}
          scope={scope}
          disabled={resolving}
          onRemoveDashboard={() =>
            void navigate({ ...askLink(initialPrompt ?? ""), replace: true })
          }
        />
      </ComposerDock>
    </div>
  )
}
