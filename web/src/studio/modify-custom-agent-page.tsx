import { useEffect, useRef, useState, type ReactNode } from "react"
import { useQuery, useQueryClient } from "@tanstack/react-query"
import { Link, useLocation, useNavigate } from "@tanstack/react-router"

import { ApiError, loadProblemText, problemText } from "@/api/errors"
import { ComposerDock } from "@/components/composer-dock"
import { EmptyState } from "@/components/empty-state"
import { LoadProblem } from "@/components/load-problem"
import { PageHeader } from "@/components/page-header"
import { Alert, AlertDescription } from "@/components/ui/alert"
import { Button, buttonVariants } from "@/components/ui/button"
import { Skeleton } from "@/components/ui/skeleton"
import { couldNotLoad } from "@/lib/copy"
import { useNarrow } from "@/lib/use-narrow"
import { cn } from "@/lib/utils"
import { SidePanel } from "@/shell/side-panel"

import { ChangeCard } from "./change-card"
import { DescribeComposer } from "./describe-composer"
import { versionConflictCode } from "./describe-state"
import {
  Drafting,
  ObserverSays,
  Request,
  replyText,
} from "./describe-transcript"
import {
  customAgentProblems,
  customAgentQuery,
  useApplyCustomAgentDraft,
  useEditCustomAgentDraft,
  type EditCustomAgentDraft,
  isWholeAgent,
  type CustomAgent,
  type CustomAgentDraft,
} from "./queries"
import { carriedOf, carriedSession } from "./modify-carry"
import { mayDo, customAgentLink, customAgentSetupLink } from "./state"
import { useDescribe, type DescribeSession, type Outcome } from "./use-describe"

export type ModifyIntent = { trigger: number | null }

type BodyProps = {
  agent: CustomAgent
  session: DescribeSession
  variant: "page" | "panel"
  intent?: ModifyIntent
  initialText?: string
  onTextChange?: (text: string) => void
  onApplied: (saved: CustomAgent) => void
  onApplying?: (applying: boolean) => void
}

function useAgentChanges({
  agent,
  session,
  onApplied,
  onApplying,
}: Pick<BodyProps, "agent" | "session" | "onApplied" | "onApplying">) {
  const queryClient = useQueryClient()
  const apply = useApplyCustomAgentDraft(agent.id)
  const editDraft = useEditCustomAgentDraft()
  const [applyProblem, setApplyProblem] = useState<string | null>(null)
  const [composerFocus, setComposerFocus] = useState(0)
  const { latest } = session

  function applyDraft(draft: CustomAgentDraft) {
    setApplyProblem(null)
    onApplying?.(true)
    apply.mutate(draft, {
      onSettled: () => onApplying?.(false),
      onSuccess: (saved) => {
        session.saved()
        onApplied(saved)
      },
      onError: (error) => {
        if (error instanceof ApiError && error.code === versionConflictCode) {
          session.markStale()
          return
        }
        setApplyProblem(problemText(error, customAgentProblems))
      },
    })
  }

  function edit(patch: EditCustomAgentDraft): Promise<string | null> {
    if (latest === null) return Promise.resolve(null)
    setApplyProblem(null)
    return editDraft.mutateAsync({ runId: latest.run_id, edit: patch }).then(
      (made) => {
        session.replaceLatest(made)
        return null
      },
      (error: unknown) => problemText(error, customAgentProblems)
    )
  }

  async function redraft(extra?: string): Promise<Outcome> {
    try {
      const current = await queryClient.query({
        ...customAgentQuery(agent.id),
        staleTime: 0,
      })
      setApplyProblem(null)
      const outcome = await session.redraft(
        {
          agentId: agent.id,
          baseVersion: isWholeAgent(current) ? current.version : agent.version,
        },
        extra
      )
      if (outcome === "drafted") setComposerFocus((count) => count + 1)
      return outcome
    } catch (error) {
      setApplyProblem(problemText(error, customAgentProblems))
      return "failed"
    }
  }

  return {
    apply: applyDraft,
    applying: apply.isPending,
    edit,
    editing: editDraft.isPending,
    redraft,
    composerFocus,
    problem: applyProblem,
    clearProblem: () => setApplyProblem(null),
  }
}

function openingOf(intent: ModifyIntent | undefined): {
  opening?: { trigger: number }
} {
  const trigger = intent?.trigger ?? null
  return trigger === null ? {} : { opening: { trigger } }
}

function StaleNotice({
  agentName,
  pending,
  onRedraft,
}: {
  agentName: string
  pending: boolean
  onRedraft: () => void
}) {
  const redraftButton = useRef<HTMLButtonElement>(null)
  useEffect(() => redraftButton.current?.focus(), [])
  return (
    <Alert variant="destructive">
      <AlertDescription>
        <p>{agentName} changed after this draft was made.</p>
        <Button
          ref={redraftButton}
          variant="outline"
          size="sm"
          className="text-foreground"
          disabled={pending}
          onClick={() => onRedraft()}
        >
          Draft again
        </Button>
      </AlertDescription>
    </Alert>
  )
}

function ModifyColumn({
  agentName,
  session,
  onPage,
  byHand,
  onRedraft,
  children,
}: {
  agentName: string
  session: DescribeSession
  onPage: boolean
  byHand: boolean
  onRedraft: () => void
  children: ReactNode
}) {
  const { turns, latest } = session
  const empty =
    latest === null && !session.pending && !session.restoring && !session.stale
  return (
    <>
      {empty && onPage ? (
        <h2 className="pt-[38px] text-[28px] font-semibold tracking-[-0.01em] narrow:pt-3 narrow:text-[24px]">
          What should change?
        </h2>
      ) : null}
      {turns.map((turn, index) => (
        <div key={turn.draft.number} className="flex flex-col gap-3">
          <Request text={turn.request} />
          <ObserverSays at={turn.at}>
            {replyText(turn.draft, index === 0, turn.backtest)}
          </ObserverSays>
        </div>
      ))}
      {session.resumed === null ? null : <Request text={session.resumed} />}
      {session.stale ? (
        <StaleNotice
          agentName={agentName}
          pending={session.pending}
          onRedraft={onRedraft}
        />
      ) : null}
      {children}
      {empty && byHand ? (
        <div>
          <Button variant="outline" onClick={() => void session.start()}>
            Edit by hand
          </Button>
        </div>
      ) : null}
      {session.pending && !session.starting ? (
        <Drafting what="the change" onCancel={session.cancel} />
      ) : null}
      {session.notice === null ? null : (
        <p role="status" className="text-13 text-muted-foreground">
          {session.notice}
        </p>
      )}
    </>
  )
}

export function ModifyBody({
  agent,
  session,
  variant,
  intent,
  initialText,
  onTextChange,
  onApplied,
  onApplying,
}: BodyProps) {
  const changes = useAgentChanges({
    agent,
    session,
    onApplied,
    ...(onApplying === undefined ? {} : { onApplying }),
  })
  const narrow = useNarrow()
  const { latest } = session

  const started = useRef(false)
  useEffect(() => {
    if (intent === undefined || started.current) return
    started.current = true
    void session.start()
  }, [intent, session])

  const hosted = variant === "page" && !narrow
  const card =
    latest === null || latest.change === undefined ? null : (
      <ChangeCard
        agentName={agent.name}
        draft={latest}
        change={latest.change}
        drafting={session.pending || changes.editing}
        applying={changes.applying}
        stale={session.stale}
        problem={changes.problem}
        headless={hosted}
        {...openingOf(intent)}
        onEdit={changes.edit}
        onApply={() => changes.apply(latest)}
        onDiscard={() => {
          changes.clearProblem()
          session.discard()
        }}
      />
    )

  const column = (
    <ModifyColumn
      agentName={agent.name}
      session={session}
      onPage={variant === "page"}
      byHand={intent === undefined}
      onRedraft={() => void changes.redraft()}
    >
      {hosted ? null : card}
    </ModifyColumn>
  )
  const composer = (
    <DescribeComposer
      revising={latest !== null}
      changing
      pending={session.pending || changes.applying}
      problem={session.problem}
      focusToken={changes.composerFocus}
      {...(initialText === undefined ? {} : { initialText })}
      {...(onTextChange === undefined ? {} : { onTextChange })}
      onSend={(request) => {
        changes.clearProblem()
        return session.stale
          ? changes.redraft(request).then((outcome) => outcome !== "failed")
          : session.ask(request)
      }}
    />
  )

  if (variant === "panel") {
    return (
      <>
        <div className="flex flex-1 flex-col gap-5">{column}</div>
        <div className="sticky -bottom-4 -mx-4 -mb-4 bg-background px-4 pt-2 pb-3">
          {composer}
        </div>
      </>
    )
  }

  return (
    <div className="flex min-h-full w-full flex-col items-center">
      <div className="flex w-full max-w-[820px] flex-1 flex-col gap-5 pb-8">
        {column}
      </div>
      <ComposerDock>{composer}</ComposerDock>
      {hosted && card !== null && latest?.change !== undefined ? (
        <SidePanel
          title={`Modify ${agent.name}`}
          panelKey="agent-draft"
          kind="agent-draft"
          initialWidth={600}
          takesFocus={false}
          description={`Version ${latest.change.from_version} to ${latest.change.to_version} · not applied`}
        >
          {card}
        </SidePanel>
      ) : null}
    </div>
  )
}

function ModifyPage({ agent }: { agent: CustomAgent }) {
  const navigate = useNavigate()
  const state = useLocation({
    select: (location) => carriedOf(location.state),
  })
  const [carried] = useState(() => carriedSession(state, agent))
  const session = useDescribe({
    target: { agentId: agent.id, baseVersion: agent.version },
    carried,
  })
  return (
    <ModifyBody
      agent={agent}
      session={session}
      variant="page"
      initialText={carried?.text ?? ""}
      onApplied={() => void navigate(customAgentSetupLink(agent.id))}
    />
  )
}

export function ModifyCustomAgentPage({ id }: { id: string }) {
  const query = useQuery(customAgentQuery(id))
  const agent = query.data
  if (agent === undefined) {
    if (query.isError) {
      const gone = query.error instanceof ApiError && query.error.status === 404
      return (
        <LoadProblem
          title={
            gone ? "Custom agent not found" : couldNotLoad("this custom agent")
          }
          detail={
            gone
              ? "It does not exist or is not yours to see."
              : loadProblemText(query.error)
          }
          retrying={query.isFetching}
          onRetry={() => void query.refetch()}
        />
      )
    }
    return <Skeleton aria-busy="true" className="h-40 rounded-card" />
  }
  if (!isWholeAgent(agent) || agent.a2a !== null || !mayDo(agent, "update")) {
    return (
      <>
        <PageHeader title={agent.name} />
        <EmptyState
          title="This agent cannot be modified here"
          action={
            <Link
              {...customAgentLink(agent.id)}
              className={cn(buttonVariants({ variant: "outline" }))}
            >
              Back to {agent.name}
            </Link>
          }
        />
      </>
    )
  }
  return (
    <>
      <PageHeader title={`Modify ${agent.name}`} />
      <ModifyPage key={agent.id} agent={agent} />
    </>
  )
}
