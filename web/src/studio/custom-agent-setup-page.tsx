import { useState } from "react"
import { useQuery } from "@tanstack/react-query"
import { Link, useRouteContext } from "@tanstack/react-router"
import { BotIcon, FileIcon, PauseIcon, PlayIcon } from "lucide-react"
import { toast } from "sonner"

import { RunWaitSelect } from "@/agents/run-wait-select"
import { problemText } from "@/api/errors"
import { AuthorMark } from "@/components/author-mark"
import { RelativeTime } from "@/components/relative-time"
import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { datasourcesQuery } from "@/datasources/queries"
import { foldersQuery } from "@/folders/queries"
import { markOfAuthor } from "@/lib/author"
import { observationLink } from "@/lib/links"
import { roleAtLeast } from "@/lib/roles"
import { cn } from "@/lib/utils"
import { TopRowActions } from "@/shell/top-row-actions"
import {
  TopRowTitle,
  topRowCrumbClass,
  topRowTitleClass,
} from "@/shell/top-row-title"

import {
  customAgentProblems,
  usePauseCustomAgent,
  useResumeCustomAgent,
  type CustomAgent,
} from "./queries"
import {
  authKindText,
  roleText,
  writeModeText,
  type A2AConnection,
} from "./a2a"
import { A2ACardSummary } from "./a2a-card"
import { EditA2AButton } from "./a2a-edit"
import { ModifyButton, type ModifyRequest } from "./modify-panel"
import { RunNowButton } from "./run-now-button"
import { AgentHistory } from "./agent-history"
import { AgentDeleted } from "./agent-deleted"
import { CustomAgentGate } from "./custom-agent-gate"
import { spentShare } from "@/agents/agent-rows"

import { DeleteAgentMenu } from "./delete-agent"
import { Card, CardRow, Muted, Section } from "./section"
import {
  mayDo,
  monthText,
  runLimitText,
  customAgentLink,
  CustomAgentStatus,
} from "./state"
import { TriggersCard } from "./triggers-section"

function Chips({
  items,
  none,
  mono = false,
}: {
  items: readonly string[]
  none: string
  mono?: boolean
}) {
  if (items.length === 0) {
    return <span className="text-muted-foreground">{none}</span>
  }
  return items.map((item) => (
    <Badge key={item} className={cn("text-foreground", mono && "font-mono")}>
      {item}
    </Badge>
  ))
}

function A2AActions({ agent }: { agent: CustomAgent }) {
  const pause = usePauseCustomAgent()
  const resume = useResumeCustomAgent()
  const fail = (error: unknown) =>
    toast.error(problemText(error, customAgentProblems))
  return (
    <>
      <CustomAgentStatus state={agent.state} />
      {mayDo(agent, "update") ? <EditA2AButton agent={agent} /> : null}
      {mayDo(agent, "pause") ? (
        <Button
          variant="outline"
          disabled={pause.isPending}
          onClick={() => pause.mutate(agent.id, { onError: fail })}
        >
          <PauseIcon aria-hidden="true" />
          Pause
        </Button>
      ) : null}
      {mayDo(agent, "resume") ? (
        <Button
          variant="outline"
          disabled={resume.isPending}
          onClick={() => resume.mutate(agent.id, { onError: fail })}
        >
          <PlayIcon aria-hidden="true" />
          Resume
        </Button>
      ) : null}
      {mayDo(agent, "run") ? <RunNowButton agent={agent} /> : null}
      {mayDo(agent, "delete") ? <DeleteAgentMenu agent={agent} /> : null}
    </>
  )
}

function ScopedActions({
  agent,
  modify,
  onModifyChange,
}: {
  agent: CustomAgent
  modify: ModifyRequest | null
  onModifyChange: (modify: ModifyRequest | null) => void
}) {
  return (
    <>
      {mayDo(agent, "update") ? (
        <ModifyButton
          agent={agent}
          request={modify}
          onRequestChange={onModifyChange}
        />
      ) : null}
      {mayDo(agent, "delete") ? <DeleteAgentMenu agent={agent} /> : null}
    </>
  )
}

function A2ABody({ agent, a2a }: { agent: CustomAgent; a2a: A2AConnection }) {
  const { principal } = useRouteContext({ from: "/_authed" })
  return (
    <div className="flex max-w-3xl flex-col gap-6">
      <A2ACardSummary agent={agent} />
      <Section title="Agent card">
        <p className="font-mono text-13 wrap-anywhere">{a2a.card_url}</p>
      </Section>
      <Section title="Sign-in">
        <Muted>
          {authKindText(a2a.auth_kind)}
          {a2a.secret_set ? ", with a stored secret" : ""}
        </Muted>
      </Section>
      <Section title="Role">
        <Muted>{roleText(a2a.role)}</Muted>
      </Section>
      <Section title="Its changes">
        <Muted>{writeModeText(a2a.write_mode)}</Muted>
      </Section>
      {roleAtLeast(principal.role, "admin") ? (
        <Section title="Runs it has not taken">
          <RunWaitSelect
            kind="a2a"
            name={agent.name}
            matches={(row) => row.id === agent.id}
          />
        </Section>
      ) : null}
      <Section title="Network">
        <Muted>
          {a2a.allow_private
            ? "It may be reached at a private address or over plain http."
            : "It is reached only at a public https address."}
        </Muted>
      </Section>
      <Section title="Owner">
        <Muted>
          Added by {agent.owner.name} <RelativeTime iso={agent.created_at} />.
        </Muted>
      </Section>
    </div>
  )
}

function ScopedBody({
  agent,
  modifying,
  onEditTrigger,
}: {
  agent: CustomAgent
  modifying: boolean
  onEditTrigger: (index: number) => void
}) {
  return (
    <div
      className={cn(
        "mx-auto w-full",
        modifying ? "max-w-[820px]" : "max-w-[1180px]"
      )}
    >
      <Facts agent={agent} />
      <div
        className={cn(
          "grid items-start gap-8",
          !modifying && "grid-cols-[minmax(0,1fr)_320px] narrow:grid-cols-1"
        )}
      >
        <Setup agent={agent} onEditTrigger={onEditTrigger} />
        {modifying ? null : <AgentHistory agent={agent} />}
      </div>
    </div>
  )
}

function modelText(agent: Pick<CustomAgent, "model" | "effort">): string {
  const model = agent.model ?? "Default model"
  return agent.effort === null ? model : `${model} · ${agent.effort} effort`
}

function Facts({ agent }: { agent: CustomAgent }) {
  return (
    <div className="mb-3 flex flex-wrap items-center gap-x-3 gap-y-1 text-13 text-muted-foreground">
      <span
        aria-hidden="true"
        className="grid size-5 flex-none place-items-center rounded-full bg-primary-container text-on-primary-container"
      >
        <BotIcon className="size-3" />
      </span>
      <CustomAgentStatus state={agent.state} />
      <span className="inline-flex items-center gap-1.5">
        <AuthorMark mark={markOfAuthor(agent.owner)} size={20} />
        Acts as {agent.owner.name}
      </span>
      <span>Version {agent.version}</span>
    </div>
  )
}

function Setup({
  agent,
  onEditTrigger,
}: {
  agent: CustomAgent
  onEditTrigger: (index: number) => void
}) {
  const datasources = useQuery(datasourcesQuery()).data
  const folders = useQuery(foldersQuery()).data
  const datasourceNames = agent.datasource_uids.map(
    (uid) => datasources?.find((d) => d.uid === uid)?.name ?? uid
  )
  const folderNames = agent.folder_ids.map(
    (id) => folders?.find((f) => f.id === id)?.title ?? id
  )
  const tell = [...agent.tell.users, ...agent.tell.teams].map(
    (p) => p.name || "Unavailable"
  )
  const spentPart =
    agent.monthly_cap_usd === null
      ? null
      : spentShare(agent.spent_this_month_usd, agent.monthly_cap_usd)
  return (
    <div className="flex flex-col gap-4">
      <TriggersCard agent={agent} onEdit={onEditTrigger} />
      <Card title="Instructions">
        <p className="px-4 pt-3 pb-3.5 text-13/relaxed whitespace-pre-wrap">
          {agent.instructions}
        </p>
      </Card>
      <Card title="Access and limits">
        <CardRow label="Datasources">
          <Chips
            items={datasourceNames}
            none="Every datasource its owner can read"
          />
        </CardRow>
        <CardRow label="Folders">
          <Chips items={folderNames} none="Every folder its owner can read" />
        </CardRow>
        <CardRow label="Tools">
          <Chips items={agent.tools} mono none="Default tools" />
        </CardRow>
        <CardRow label="Tell">
          <Chips items={tell} none="Nobody" />
        </CardRow>
        <CardRow label="Model">{modelText(agent)}</CardRow>
        <CardRow label="Budget">
          <span>{runLimitText(agent.cost_cap_usd)}</span>
          <span aria-hidden="true" className="text-muted-foreground">
            ·
          </span>
          <span className="flex w-full max-w-36 flex-col gap-1">
            <span className="text-xs whitespace-nowrap">
              {monthText(agent.spent_this_month_usd, agent.monthly_cap_usd)}
            </span>
            {spentPart === null ? null : (
              <span
                aria-hidden="true"
                className="h-1 overflow-hidden rounded-full bg-muted"
              >
                <span
                  className="block h-full bg-primary"
                  style={{ width: `${spentPart}%` }}
                />
              </span>
            )}
          </span>
        </CardRow>
        <CardRow label="Writes to">
          {agent.observation_id === null ? (
            <span className="text-muted-foreground">Not written yet</span>
          ) : (
            <Link
              {...observationLink(agent.observation_id)}
              className="inline-flex items-center gap-1.5 underline underline-offset-3"
            >
              <FileIcon aria-hidden="true" className="size-3.5" />
              {agent.name}
            </Link>
          )}
        </CardRow>
      </Card>
    </div>
  )
}

function SetupTitle({ agent }: { agent: CustomAgent }) {
  return (
    <TopRowTitle>
      <Link
        {...customAgentLink(agent.id)}
        className={cn(
          topRowCrumbClass,
          "text-muted-foreground no-underline hover:text-foreground"
        )}
      >
        {agent.name}
      </Link>
      <span aria-hidden="true" className="shrink-0 text-muted-foreground">
        /
      </span>
      <span aria-current="page" className={topRowTitleClass}>
        Setup
      </span>
    </TopRowTitle>
  )
}

function SetupBody({ agent }: { agent: CustomAgent }) {
  const [modify, setModify] = useState<ModifyRequest | null>(null)
  return (
    <>
      <SetupTitle agent={agent} />
      <h1 className="sr-only">Setup of {agent.name}</h1>
      <TopRowActions>
        {agent.a2a === null ? (
          <ScopedActions
            agent={agent}
            modify={modify}
            onModifyChange={setModify}
          />
        ) : (
          <A2AActions agent={agent} />
        )}
      </TopRowActions>
      {agent.a2a === null ? (
        <ScopedBody
          agent={agent}
          modifying={modify !== null}
          onEditTrigger={(index) =>
            setModify((current) => ({
              key: (current?.key ?? 0) + 1,
              intent: { trigger: index },
            }))
          }
        />
      ) : (
        <A2ABody agent={agent} a2a={agent.a2a} />
      )}
    </>
  )
}

export function CustomAgentSetupPage({ id }: { id: string }) {
  return (
    <CustomAgentGate id={id}>
      {(agent) =>
        agent.deleted_at === undefined ? (
          <SetupBody agent={agent} />
        ) : (
          <AgentDeleted kept />
        )
      }
    </CustomAgentGate>
  )
}
