import { useContext, useId, useState, type ReactNode } from "react"
import { createPortal } from "react-dom"
import { useQuery } from "@tanstack/react-query"
import { Link } from "@tanstack/react-router"
import {
  CircleCheckIcon,
  CircleIcon,
  CircleXIcon,
  ExternalLinkIcon,
  FileIcon,
  MoonIcon,
  RefreshCwIcon,
  XIcon,
} from "lucide-react"

import { ApiError } from "@/api/errors"
import { useChatMessages } from "@/chat/chat-messages"
import { DockPanel } from "@/components/dock/dock-panel"
import { EmptyState } from "@/components/empty-state"
import { opensByDefault } from "@/components/dock/card-width"
import { ScrollPane } from "@/components/scroll-pane"
import { Button, buttonVariants } from "@/components/ui/button"
import { observationLink } from "@/lib/links"
import { cn } from "@/lib/utils"
import { ReadBlock } from "@/observations/block-list"
import { headerBlocks } from "@/observations/finding-header"
import { answerOutcome } from "@/observebase/run-words"
import {
  observationQuery,
  useObservationLive,
  type Block,
  type Observation,
} from "@/observations/queries"
import { PanelHostContext } from "@/shell/side-panel"
import type { PanelToggle } from "@/chat/thread/thread-view"

import { customAgentQuery, isWholeAgent, type CustomAgent } from "./queries"
import {
  observationSections,
  sectionRunLink,
  type ObservationSection,
} from "./observation-sections"
import { useRunThreads } from "./use-run-threads"

const panelLabel = "Observation"

const noBlocks: readonly Block[] = []

function SectionMark({ section }: { section: ObservationSection }) {
  if (section.running) {
    return (
      <span
        aria-hidden="true"
        className="size-2 flex-none rounded-full bg-primary motion-safe:animate-pulse"
      />
    )
  }
  switch (section.outcome) {
    case "Finding":
      return (
        <CircleCheckIcon
          aria-hidden="true"
          className="size-3.5 flex-none text-status-ok"
        />
      )
    case answerOutcome(true):
      return (
        <MoonIcon
          aria-hidden="true"
          className="size-3.5 flex-none text-muted-foreground"
        />
      )
    case "Failed":
      return (
        <CircleXIcon
          aria-hidden="true"
          className="size-3.5 flex-none text-status-critical"
        />
      )
    default:
      return (
        <CircleIcon
          aria-hidden="true"
          className="size-3.5 flex-none text-muted-foreground"
        />
      )
  }
}

function Written({
  section,
  blocks,
  all,
  headers,
}: {
  section: ObservationSection
  blocks: readonly Block[]
  all: readonly Block[]
  headers: ReturnType<typeof headerBlocks>
}) {
  if (blocks.length === 0) {
    return (
      <>
        <h3 className="mb-1 text-[15px] leading-[1.35] font-semibold">
          {section.title}
        </h3>
        {section.body === null ? null : (
          <p className="text-sm leading-[1.6]">{section.body}</p>
        )}
      </>
    )
  }
  return (
    <div className="flex flex-col gap-3">
      {blocks.map((block) => (
        <ReadBlock
          key={block.id}
          block={block}
          blocks={all}
          headers={headers}
        />
      ))}
    </div>
  )
}

function Section({
  agentId,
  agentGone,
  section,
  current,
  blocks,
  all,
  headers,
}: {
  agentId: string
  agentGone: boolean
  section: ObservationSection
  current: boolean
  blocks: readonly Block[]
  all: readonly Block[]
  headers: ReturnType<typeof headerBlocks>
}) {
  return (
    <section
      aria-current={current ? "true" : undefined}
      className={cn(
        "border-t py-3.5",
        current && "-mx-3 rounded-card border-t-transparent bg-selection px-3"
      )}
    >
      <div className="mb-1.5 flex items-center gap-2 text-xs text-muted-foreground">
        <SectionMark section={section} />
        <span>
          {section.when} · {section.outcome}
        </span>
        <Link
          {...sectionRunLink(agentId, section, agentGone)}
          className="ml-auto rounded-chip text-muted-foreground outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring"
        >
          Open run
        </Link>
      </div>
      <Written section={section} blocks={blocks} all={all} headers={headers} />
      {section.recurrence === null ? null : (
        <p className="mt-1.5 flex items-center gap-1.5 text-xs text-primary">
          <RefreshCwIcon aria-hidden="true" className="size-3" />
          {section.recurrence}
        </p>
      )}
    </section>
  )
}

function Sections({
  agent,
  agentGone,
  chatId,
  openThreadId,
  observation,
}: {
  agent: CustomAgent
  agentGone: boolean
  chatId: string
  openThreadId: string | undefined
  observation: Observation | undefined
}) {
  const { query, threads } = useRunThreads(agent.id)
  const { messages } = useChatMessages(chatId)
  const sections = observationSections(threads, messages, new Date())
  const all = observation?.blocks ?? noBlocks
  const headers = headerBlocks(all, observation?.findings)
  const loose = all.filter((block) => block.run_id === null)
  const listed = new Set(sections.map((section) => section.runId))
  const trailing = all.filter(
    (block) => block.run_id !== null && !listed.has(block.run_id)
  )
  if (
    query.isSuccess &&
    !query.hasNextPage &&
    observation !== undefined &&
    sections.length === 0 &&
    all.length === 0
  ) {
    return <NothingWritten />
  }
  return (
    <>
      {loose.map((block) => (
        <div key={block.id} className="mb-3.5">
          <ReadBlock block={block} blocks={all} headers={headers} />
        </div>
      ))}
      {sections.map((section) => (
        <Section
          key={section.threadId}
          agentId={agent.id}
          agentGone={agentGone}
          section={section}
          current={section.threadId === openThreadId}
          blocks={all.filter(
            (block) => section.runId !== null && block.run_id === section.runId
          )}
          all={all}
          headers={headers}
        />
      ))}
      {trailing.length === 0 ? null : (
        <div className="flex flex-col gap-3 border-t pt-3.5">
          {trailing.map((block) => (
            <ReadBlock
              key={block.id}
              block={block}
              blocks={all}
              headers={headers}
            />
          ))}
        </div>
      )}
      {query.hasNextPage ? (
        <Button
          type="button"
          variant="ghost"
          size="sm"
          className="self-start"
          disabled={query.isFetchingNextPage}
          focusableWhenDisabled
          onClick={() => void query.fetchNextPage()}
        >
          Earlier runs
        </Button>
      ) : null}
    </>
  )
}

function NothingWritten() {
  return <EmptyState title="Nothing written yet." />
}

function Live({ observation }: { observation: Observation }) {
  useObservationLive(observation)
  return null
}

function Pattern({ summary }: { summary: string | null | undefined }) {
  if (summary === undefined || summary === null || summary === "") return null
  return (
    <div className="mb-3.5 rounded-card bg-muted px-3.5 py-3 text-sm leading-[1.6]">
      <div className="mb-1 text-xs font-medium text-muted-foreground">
        Pattern
      </div>
      {summary}
    </div>
  )
}

function AgentObservationPanel({
  agent,
  agentGone,
  openThreadId,
  onClose,
}: {
  agent: CustomAgent
  agentGone: boolean
  openThreadId: string | undefined
  onClose: () => void
}) {
  const host = useContext(PanelHostContext)
  const headingId = useId()
  const observation = useQuery({
    ...observationQuery(agent.observation_id ?? ""),
    enabled: agent.observation_id !== null,
  }).data?.observation
  if (!host) return null
  return createPortal(
    <DockPanel
      panelKey="observation"
      labelledBy={headingId}
      size={{ kind: "observation", name: "the observation" }}
      stacked="container"
    >
      <header className="flex h-[52px] flex-none items-center gap-2 border-b pr-3 pl-6">
        <FileIcon
          aria-hidden="true"
          className="size-4 flex-none text-muted-foreground"
        />
        <h2 id={headingId} className="truncate text-[15px] font-semibold">
          {agent.name}
        </h2>
        <span className="text-xs text-muted-foreground">{panelLabel}</span>
        <span className="flex-1" />
        {agent.observation_id === null ? null : (
          <Link
            {...observationLink(agent.observation_id)}
            aria-label="Open the observation"
            title="Open the observation"
            className={cn(
              buttonVariants({ variant: "ghost", size: "icon-sm" })
            )}
          >
            <ExternalLinkIcon aria-hidden="true" />
          </Link>
        )}
        <Button
          size="icon-sm"
          variant="ghost"
          aria-label="Hide"
          title="Hide"
          onClick={onClose}
        >
          <XIcon aria-hidden="true" />
        </Button>
      </header>
      <ScrollPane className="flex flex-1 flex-col px-6 pt-4 pb-5">
        {observation === undefined ? null : <Live observation={observation} />}
        <Pattern summary={observation?.summary} />
        {agent.chat_id === null ? (
          observation?.blocks?.length === 0 ? (
            <NothingWritten />
          ) : null
        ) : (
          <Sections
            agent={agent}
            agentGone={agentGone}
            chatId={agent.chat_id}
            openThreadId={openThreadId}
            observation={observation}
          />
        )}
      </ScrollPane>
    </DockPanel>,
    host
  )
}

export function useAgentObservation(
  customAgentId: string,
  openThreadId?: string
): { toggle: PanelToggle | undefined; panel: ReactNode } {
  const query = useQuery(customAgentQuery(customAgentId))
  const agent = query.data
  const agentGone =
    query.error instanceof ApiError && query.error.status === 404
  const [shown, setShown] = useState(() => opensByDefault(window.innerWidth))
  const observed =
    agent !== undefined && isWholeAgent(agent) && agent.observation_id !== null
  return {
    toggle: observed
      ? {
          label: panelLabel,
          shown,
          onToggle: () => setShown((now) => !now),
        }
      : undefined,
    panel:
      shown && observed ? (
        <AgentObservationPanel
          agent={agent}
          agentGone={agentGone}
          openThreadId={openThreadId}
          onClose={() => setShown(false)}
        />
      ) : null,
  }
}
