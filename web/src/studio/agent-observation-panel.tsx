import { useContext, useId, type ReactNode } from "react"
import { createPortal } from "react-dom"
import { useQuery } from "@tanstack/react-query"
import { Link } from "@tanstack/react-router"
import { ExternalLinkIcon, FileIcon, XIcon } from "lucide-react"

import { dayLabel } from "@/activity/day-label"
import { useToday } from "@/activity/timeline-list"
import { clockTime } from "@/chat/message-model"
import type { PanelToggle } from "@/chat/thread/thread-view"
import { DockPanel } from "@/components/dock/dock-panel"
import { EmptyState } from "@/components/empty-state"
import { ScrollPane } from "@/components/scroll-pane"
import { Button, buttonVariants } from "@/components/ui/button"
import { observationLink } from "@/lib/links"
import { cn } from "@/lib/utils"
import { ReadBlock } from "@/observations/block-list"
import { headerBlocks } from "@/observations/finding-header"
import {
  observationQuery,
  useObservationLive,
  type Block,
  type Observation,
} from "@/observations/queries"
import { RequestedBlock } from "@/observations/requested-block"
import { PanelHostContext } from "@/shell/side-panel"

import { customAgentQuery, isWholeAgent, type CustomAgent } from "./queries"
import { useShownObservation } from "./shown-observation"

const panelLabel = "Observation"

function proposedBlocks(observation: Observation | undefined): Block[] {
  return (observation?.blocks ?? []).filter(
    (block) => block.state === "requested"
  )
}

function Memory({ observation }: { observation: Observation }) {
  const today = useToday()
  const all = observation.blocks ?? []
  const headers = headerBlocks(all, observation.findings)
  const proposed = proposedBlocks(observation)
  const kept = all
    .filter((block) => block.state === "live")
    .toSorted((a, b) => a.position - b.position)
  const read = (block: Block) => (
    <ReadBlock block={block} blocks={all} headers={headers} />
  )
  if (all.length === 0 && !observation.summary) {
    return <EmptyState title="Nothing written yet." />
  }
  return (
    <>
      {proposed.length === 0 ? null : (
        <div className="mb-3.5 flex flex-col gap-3">
          {proposed.map((block) => (
            <RequestedBlock
              key={block.id}
              block={block}
              onKept={() => undefined}
              onDiscarded={() => undefined}
            >
              {read(block)}
            </RequestedBlock>
          ))}
          <p className="text-xs text-muted-foreground">
            The agent reads a proposed block only after someone keeps it.
          </p>
        </div>
      )}
      <Pattern summary={observation.summary} />
      {kept.map((block) => (
        <div key={block.id} className="border-t py-3.5">
          <p className="mb-1.5 text-xs text-muted-foreground">
            {dayLabel(block.created_at, today)}, {clockTime(block.created_at)}
          </p>
          {read(block)}
        </div>
      ))}
    </>
  )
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
  observation,
  onClose,
}: {
  agent: CustomAgent
  observation: Observation | undefined
  onClose: () => void
}) {
  const host = useContext(PanelHostContext)
  const headingId = useId()
  if (!host) return null
  return createPortal(
    <DockPanel
      panelKey="observation"
      labelledBy={headingId}
      size={{ kind: "observation", name: "the observation" }}
      stacked="container"
    >
      <header className="flex h-header flex-none items-center gap-2 pr-3 pl-6 narrow:h-header-phone">
        <FileIcon
          aria-hidden="true"
          className="size-4 flex-none text-muted-foreground"
        />
        <h2 id={headingId} className="truncate text-sm font-semibold">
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
        <p className="mb-3.5 text-13 text-muted-foreground">
          What this agent has learned. It reads this page at the start of every
          run.
        </p>
        {observation === undefined ? null : (
          <>
            <Live observation={observation} />
            <Memory observation={observation} />
          </>
        )}
      </ScrollPane>
    </DockPanel>,
    host
  )
}

export function useAgentObservation(customAgentId: string): {
  toggle: PanelToggle | undefined
  panel: ReactNode
} {
  const agent = useQuery(customAgentQuery(customAgentId)).data
  const { agentId: shownFor, show, hide } = useShownObservation()
  const shown = shownFor === customAgentId
  const observationId =
    agent !== undefined && isWholeAgent(agent) ? agent.observation_id : null
  const observation = useQuery({
    ...observationQuery(observationId ?? ""),
    enabled: observationId !== null,
  }).data?.observation
  if (agent === undefined || !isWholeAgent(agent) || observationId === null) {
    return { toggle: undefined, panel: null }
  }
  return {
    toggle: {
      label: panelLabel,
      shown,
      count: proposedBlocks(observation).length,
      onToggle: shown ? hide : () => show(customAgentId),
    },
    panel: shown ? (
      <AgentObservationPanel
        agent={agent}
        observation={observation}
        onClose={hide}
      />
    ) : null,
  }
}
