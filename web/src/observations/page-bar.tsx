import { useEffect, type ReactNode } from "react"
import { useNavigate } from "@tanstack/react-router"
import {
  AtSignIcon,
  ChartLineIcon,
  ChevronDownIcon,
  GaugeIcon,
  ListIcon,
  LogsIcon,
  PlusIcon,
  RouteIcon,
  TypeIcon,
} from "lucide-react"

import { Button } from "@/components/ui/button"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSub,
  DropdownMenuSubContent,
  DropdownMenuSubTrigger,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu"
import { CanvasTools, useCanvasTool } from "@/dashboards/canvas-tools"
import { HeldDraft } from "@/dashboards/held-draft"
import { useNarrow } from "@/lib/use-narrow"
import { useAgentInfo } from "@/observebase/queries"

import { addPanelTriggerId } from "./block-editor"
import { blockTitle } from "./block-rows"
import { forgetPlace, keepPlace } from "./kept-place"
import type { Block, FindPlace } from "./queries"

export type BarItem = { label: string; icon: ReactNode; onSelect: () => void }

export type PanelSources = {
  onNewQuery: (() => void) | null
  onFromDashboard: () => void
}

const noItems: readonly BarItem[] = []

const buttonClass = "h-8 rounded-[10px] narrow:h-11 narrow:min-w-11"

function Label({ children }: { children: string }) {
  return <span className="narrow:sr-only">{children}</span>
}

function PanelMenu({
  sources: { onNewQuery, onFromDashboard },
  freezable,
  freezing,
  onFreeze,
}: {
  sources: PanelSources
  freezable: readonly Block[]
  freezing: boolean
  onFreeze: (block: Block) => void
}) {
  return (
    <DropdownMenu>
      <DropdownMenuTrigger
        render={
          <Button
            id={addPanelTriggerId}
            variant="ghost"
            size="sm"
            className={buttonClass}
          />
        }
      >
        <ChartLineIcon aria-hidden="true" />
        <Label>Panel</Label>
        <ChevronDownIcon aria-hidden="true" className="narrow:hidden" />
      </DropdownMenuTrigger>
      <DropdownMenuContent side="top" align="start" className="w-72">
        <DropdownMenuItem
          disabled={onNewQuery === null}
          onClick={() => onNewQuery?.()}
        >
          <Described
            label="New query"
            text="Write a query or describe the chart"
          />
        </DropdownMenuItem>
        <DropdownMenuItem onClick={onFromDashboard}>
          <Described
            label="From a dashboard"
            text="Copy a panel you already have"
          />
        </DropdownMenuItem>
        <DropdownMenuSub>
          <DropdownMenuSubTrigger disabled={freezable.length === 0 || freezing}>
            <Described
              label="Snapshot"
              text="Freeze a panel on this page as it is now"
            />
          </DropdownMenuSubTrigger>
          <DropdownMenuSubContent className="max-w-72 min-w-48">
            {freezable.map((block) => (
              <DropdownMenuItem key={block.id} onClick={() => onFreeze(block)}>
                <span className="truncate">{blockTitle(block)}</span>
              </DropdownMenuItem>
            ))}
          </DropdownMenuSubContent>
        </DropdownMenuSub>
      </DropdownMenuContent>
    </DropdownMenu>
  )
}

function Described({ label, text }: { label: string; text: string }) {
  return (
    <span className="flex min-w-0 flex-col gap-0.5">
      <span>{label}</span>
      <span className="text-xs text-muted-foreground">{text}</span>
    </span>
  )
}

function BarMenu({
  label,
  icon,
  items,
}: {
  label: string
  icon: ReactNode
  items: readonly BarItem[]
}) {
  return (
    <DropdownMenu>
      <DropdownMenuTrigger
        render={
          <Button
            variant="ghost"
            size="sm"
            className={buttonClass}
            aria-label={label}
            title={label}
          />
        }
      >
        {icon}
        <ChevronDownIcon aria-hidden="true" className="narrow:hidden" />
      </DropdownMenuTrigger>
      <DropdownMenuContent side="top" align="start" className="min-w-48">
        {items.map((item) => (
          <DropdownMenuItem key={item.label} onClick={item.onSelect}>
            {item.icon}
            {item.label}
          </DropdownMenuItem>
        ))}
      </DropdownMenuContent>
    </DropdownMenu>
  )
}

function Divider() {
  return <span aria-hidden="true" className="mx-1 h-5 w-px bg-border" />
}

function Bar({ label, children }: { label: string; children: ReactNode }) {
  return (
    <>
      <HeldDraft />
      <div className="pointer-events-none sticky bottom-6 z-20 mt-auto flex justify-center pt-6 narrow:bottom-3">
        <div
          role="toolbar"
          aria-label={label}
          className="pointer-events-auto flex items-center gap-0.5 rounded-[14px] border border-border bg-popover p-1 text-popover-foreground shadow-lg"
        >
          {children}
        </div>
      </div>
    </>
  )
}

function AskButton({ onAsk }: { onAsk: () => void }) {
  const narrow = useNarrow()
  return (
    <Button
      variant="ghost"
      size="sm"
      className={buttonClass}
      aria-label="Ask Observer"
      onClick={onAsk}
    >
      <AtSignIcon aria-hidden="true" />
      {narrow ? "Ask" : "Ask Observer"}
    </Button>
  )
}

function usePointing(): boolean {
  useEffect(() => () => useCanvasTool.getState().setTool("select"), [])
  return useCanvasTool((state) => state.tool !== "select")
}

export function AskBar({ onAsk }: { onAsk: () => void }) {
  const mayAsk = useAgentInfo().data?.available === true
  const pointing = usePointing()
  if (pointing) {
    return <CanvasTools permissions={{ comment: true, edit: false }} idle />
  }
  return mayAsk ? (
    <Bar label="Ask about the page">
      <AskButton onAsk={onAsk} />
    </Bar>
  ) : (
    <HeldDraft />
  )
}

export type PageBarProps = {
  observationId: string
  blocks: readonly Block[]
  panels: PanelSources
  freezing: boolean
  onFreeze: (block: Block) => void
  onText?: () => void
  lists?: readonly BarItem[]
  pieces?: readonly BarItem[]
  onAsk: () => void
  canComment: boolean
  arranging: boolean
  place?: FindPlace
}

export function PageBar({
  observationId,
  blocks,
  panels,
  freezing,
  onFreeze,
  onText,
  lists = noItems,
  pieces = noItems,
  onAsk,
  canComment,
  arranging,
  place,
}: PageBarProps) {
  const navigate = useNavigate()
  const narrow = useNarrow()
  const mayAsk = useAgentInfo().data?.available === true && canComment
  const pointing = usePointing()
  useEffect(forgetPlace, [])

  if (pointing) {
    return (
      <CanvasTools
        permissions={{ comment: canComment, edit: false }}
        idle={!arranging}
      />
    )
  }
  async function leaveFor(to: "/logs" | "/traces" | "/explore/metrics") {
    keepPlace(observationId, await place?.())
    await navigate({ to, search: { observation: observationId } })
  }
  const open = (to: Parameters<typeof leaveFor>[0]) => () => void leaveFor(to)
  const more: readonly BarItem[] = [
    ...(narrow ? lists : noItems),
    ...pieces,
    {
      label: "Metrics",
      icon: <GaugeIcon aria-hidden="true" />,
      onSelect: open("/explore/metrics"),
    },
  ]
  return (
    <Bar label="Add to the page">
      {onText === undefined ? null : (
        <Button
          variant="ghost"
          size="sm"
          className={buttonClass}
          onClick={onText}
        >
          <TypeIcon aria-hidden="true" />
          <Label>Text</Label>
        </Button>
      )}
      <PanelMenu
        sources={panels}
        freezable={blocks.filter(
          (block) => block.kind === "panel" && block.state === "live"
        )}
        freezing={freezing}
        onFreeze={onFreeze}
      />
      <Button
        variant="ghost"
        size="sm"
        className={buttonClass}
        onClick={open("/logs")}
      >
        <LogsIcon aria-hidden="true" />
        <Label>Logs</Label>
      </Button>
      <Button
        variant="ghost"
        size="sm"
        className={buttonClass}
        onClick={open("/traces")}
      >
        <RouteIcon aria-hidden="true" />
        <Label>Trace</Label>
      </Button>
      <Divider />
      {lists.length === 0 || narrow ? null : (
        <BarMenu
          label="Lists"
          icon={<ListIcon aria-hidden="true" />}
          items={lists}
        />
      )}
      <BarMenu
        label="More blocks"
        icon={<PlusIcon aria-hidden="true" />}
        items={more}
      />
      {mayAsk ? (
        <>
          <Divider />
          <AskButton onAsk={onAsk} />
        </>
      ) : null}
    </Bar>
  )
}
