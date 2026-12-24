import {
  useContext,
  useEffect,
  useId,
  useMemo,
  useRef,
  useState,
  type RefObject,
} from "react"
import { Link } from "@tanstack/react-router"
import {
  CompassIcon,
  CopyIcon,
  EllipsisIcon,
  LayoutDashboardIcon,
  MessageSquareTextIcon,
  NotebookTextIcon,
} from "lucide-react"
import { toast } from "sonner"

import { Button } from "@/components/ui/button"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu"
import { Label } from "@/components/ui/label"
import { Textarea } from "@/components/ui/textarea"
import { exploreTarget } from "@/dashboards/explore-link"
import { datasourceTypeOf, useDatasources } from "@/datasources/queries"
import type { Answer } from "@/answers/queries"
import { SidePanel } from "@/shell/side-panel"
import { resolveDatasourceRef, type DataPanel } from "@/spec"

import type { EvidenceItem } from "./claims-model"
import { RunEvidenceContext, useChatPins } from "./evidence-context"
import {
  askAboutEvidence,
  askQuestionLength,
  firstQueryText,
} from "./evidence-rail-model"
import { PinLines } from "./pin-lines"
import { pinsOf } from "./pin-model"
import { PinPanel } from "./pin-panels"
import { useRailStore } from "./rail-store"

type Open = "dashboard" | "observation" | "ask" | null

export async function copyQuery(text: string) {
  try {
    await navigator.clipboard.writeText(text)
    toast.success("Copied the query")
  } catch {
    toast.error("Could not copy the query")
  }
}

function noSelections(ref: string) {
  return resolveDatasourceRef(ref, {})
}

export function useExploreTarget(panel: DataPanel, item: EvidenceItem) {
  const datasources = useDatasources().data
  return useMemo(() => {
    const explore = exploreTarget(
      panel,
      noSelections,
      datasources === undefined
        ? undefined
        : (uid) => datasourceTypeOf(datasources, uid),
      { from: item.from, to: item.to }
    )
    return "opening" in explore ? explore.opening.target : null
  }, [panel, datasources, item.from, item.to])
}

function AskAboutEvidence({
  item,
  query,
  ask,
  onClose,
  trigger,
}: {
  item: EvidenceItem
  query: string | null
  ask: (prompt: string) => Promise<boolean>
  onClose: () => void
  trigger: RefObject<HTMLElement | null>
}) {
  const ids = useId()
  const [question, setQuestion] = useState("")
  const [pending, setPending] = useState(false)
  const hold = useRailStore((state) => state.hold)
  const release = useRailStore((state) => state.release)

  useEffect(() => {
    hold()
    return release
  }, [hold, release])

  async function send() {
    if (pending || question.trim() === "") return
    setPending(true)
    const sent = await ask(askAboutEvidence(item, query, question))
    setPending(false)
    if (sent) onClose()
  }

  return (
    <SidePanel
      title={`Ask about ${item.label}`}
      trigger={trigger}
      closeDisabled={pending}
      onClose={onClose}
      footer={
        <>
          <Button variant="outline" disabled={pending} onClick={onClose}>
            Cancel
          </Button>
          <Button
            type="button"
            focusableWhenDisabled
            disabled={pending || question.trim() === ""}
            aria-busy={pending}
            onClick={() => void send()}
          >
            Ask
          </Button>
        </>
      }
    >
      <div className="flex flex-col gap-1.5">
        <Label htmlFor={`${ids}-question`}>Your question</Label>
        <Textarea
          id={`${ids}-question`}
          value={question}
          maxLength={askQuestionLength}
          rows={4}
          disabled={pending}
          onChange={(event) => setQuestion(event.target.value)}
          onKeyDown={(event) => {
            if (event.key === "Enter" && (event.metaKey || event.ctrlKey)) {
              event.preventDefault()
              void send()
            }
          }}
        />
      </div>
    </SidePanel>
  )
}

export function EvidenceActions({
  panel,
  item,
  finding,
}: {
  panel: DataPanel
  item: EvidenceItem
  finding: Answer
}) {
  const trigger = useRef<HTMLButtonElement>(null)
  const [open, setOpen] = useState<Open>(null)
  const run = useContext(RunEvidenceContext)
  const chat = useChatPins()
  const query = firstQueryText(panel)
  const explore = useExploreTarget(panel, item)
  const requestId = run?.requestId ?? ""
  const pins = useMemo(
    () => pinsOf(chat?.pins ?? [], requestId, item.id),
    [chat?.pins, requestId, item.id]
  )
  const pinning = chat?.canPin === true
  const ask = chat?.ask ?? null

  return (
    <>
      <DropdownMenu>
        <DropdownMenuTrigger
          render={
            <Button
              ref={trigger}
              size="icon-xs"
              aria-label={`Evidence actions: ${item.label} ${item.title}`}
              className="ml-auto text-muted-foreground"
            />
          }
        >
          <EllipsisIcon aria-hidden="true" />
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end" className="min-w-max">
          <DropdownMenuItem onClick={() => setOpen("dashboard")}>
            <LayoutDashboardIcon aria-hidden="true" />
            {pinning ? "Pin to dashboard…" : "Add to dashboard…"}
          </DropdownMenuItem>
          <DropdownMenuItem onClick={() => setOpen("observation")}>
            <NotebookTextIcon aria-hidden="true" />
            Add to observation…
          </DropdownMenuItem>
          {explore === null ? null : (
            <DropdownMenuItem render={<Link {...explore} />}>
              <CompassIcon aria-hidden="true" />
              Open in Explore
            </DropdownMenuItem>
          )}
          {query === null ? null : (
            <DropdownMenuItem onClick={() => void copyQuery(query)}>
              <CopyIcon aria-hidden="true" />
              Copy query
            </DropdownMenuItem>
          )}
          {ask === null ? null : (
            <DropdownMenuItem onClick={() => setOpen("ask")}>
              <MessageSquareTextIcon aria-hidden="true" />
              Ask about this chart
            </DropdownMenuItem>
          )}
        </DropdownMenuContent>
      </DropdownMenu>
      {pins.length === 0 ? null : (
        <div className="basis-full">
          <PinLines pins={pins} />
        </div>
      )}
      {open === "dashboard" || open === "observation" ? (
        <PinPanel
          where={open}
          panel={panel}
          item={item}
          finding={finding}
          requestId={requestId}
          onClose={() => setOpen(null)}
          trigger={trigger}
        />
      ) : null}
      {open === "ask" && ask !== null ? (
        <AskAboutEvidence
          item={item}
          query={query}
          ask={ask}
          onClose={() => setOpen(null)}
          trigger={trigger}
        />
      ) : null}
    </>
  )
}
