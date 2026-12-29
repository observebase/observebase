import { useRef, useState, type RefObject } from "react"
import { useQuery } from "@tanstack/react-query"
import {
  CalendarClockIcon,
  EllipsisIcon,
  GaugeIcon,
  ZapIcon,
} from "lucide-react"
import { toast } from "sonner"

import { loadProblemText, problemText } from "@/api/errors"
import { LoadProblem } from "@/components/load-problem"
import { RelativeTime } from "@/components/relative-time"
import { StatusLabel } from "@/components/status-label"
import { Alert, AlertDescription } from "@/components/ui/alert"
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog"
import { Button } from "@/components/ui/button"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu"
import { Skeleton } from "@/components/ui/skeleton"
import { Switch } from "@/components/ui/switch"
import { foldersQuery } from "@/folders/queries"
import { couldNotLoad } from "@/lib/copy"

import type { CustomAgent } from "./queries"
import { Card } from "./section"
import { mayDo } from "./state"
import {
  kindText,
  quietText,
  ruleStateText,
  ruleStateTone,
  triggerSentence,
} from "./trigger-text"
import {
  customAgentTriggersQuery,
  triggerProblems,
  useDeleteTrigger,
  useUpdateTrigger,
  type CustomAgentTrigger,
  type CustomAgentWake,
} from "./triggers"

function LastFiring({ wake }: { wake: CustomAgentWake | null }) {
  if (wake === null) return <>Not fired yet</>
  return (
    <>
      {wake.outcome === "woke" ? "Woke" : "Not woken"}{" "}
      <RelativeTime iso={wake.fired_at} />
      {wake.resolved_at === null ? null : (
        <>
          , back to normal <RelativeTime iso={wake.resolved_at} />
        </>
      )}
    </>
  )
}

function DeleteTriggerDialog({
  agent,
  trigger,
  open,
  onOpenChange,
  returnFocus,
}: {
  agent: CustomAgent
  trigger: CustomAgentTrigger
  open: boolean
  onOpenChange: (open: boolean) => void
  returnFocus: RefObject<HTMLButtonElement | null>
}) {
  const remove = useDeleteTrigger(agent.id)
  const [problem, setProblem] = useState<string | null>(null)

  function changeOpen(next: boolean) {
    if (!next && remove.isPending) return
    onOpenChange(next)
    if (!next) {
      setProblem(null)
      remove.reset()
    }
  }

  function confirm() {
    setProblem(null)
    remove.mutateAsync(trigger.id).then(
      () => {
        onOpenChange(false)
        toast.success("Deleted the trigger")
      },
      (error: unknown) => setProblem(problemText(error, triggerProblems))
    )
  }

  return (
    <AlertDialog open={open} onOpenChange={changeOpen}>
      <AlertDialogContent finalFocus={returnFocus}>
        <AlertDialogHeader>
          <AlertDialogTitle>Delete this trigger?</AlertDialogTitle>
          <AlertDialogDescription>
            The agent stops waking on it, and its wake history goes with it.
            This cannot be undone.
          </AlertDialogDescription>
        </AlertDialogHeader>
        {problem === null ? null : (
          <Alert variant="destructive">
            <AlertDescription>{problem}</AlertDescription>
          </Alert>
        )}
        <AlertDialogFooter>
          <AlertDialogCancel aria-disabled={remove.isPending}>
            Cancel
          </AlertDialogCancel>
          <AlertDialogAction
            variant="destructive"
            disabled={remove.isPending}
            focusableWhenDisabled
            aria-busy={remove.isPending}
            onClick={confirm}
          >
            Delete trigger
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  )
}

const kindIcon = {
  rule: GaugeIcon,
  event: ZapIcon,
  schedule: CalendarClockIcon,
} as const

function TriggerRow({
  agent,
  trigger,
  sentence,
  onEdit,
}: {
  agent: CustomAgent
  trigger: CustomAgentTrigger
  sentence: string
  onEdit: () => void
}) {
  const update = useUpdateTrigger(agent.id)
  const [deleting, setDeleting] = useState(false)
  const menuButton = useRef<HTMLButtonElement>(null)
  const may = mayDo(agent, "update")
  const paused = trigger.state === "paused"
  const status = trigger.rule_status
  const last = trigger.last_firing
  const Icon = kindIcon[trigger.kind]

  return (
    <div className="flex min-h-11 items-center gap-2.5 px-3 py-1.5">
      <span
        aria-hidden="true"
        className="grid size-7 flex-none place-items-center rounded-full bg-muted text-muted-foreground"
      >
        <Icon className="size-3.5" />
      </span>
      <div className="min-w-0 flex-1">
        <p className="text-13 wrap-anywhere">
          <span className="sr-only">{kindText[trigger.kind]}: </span>
          {sentence}
        </p>
        <p className="flex flex-wrap items-center gap-x-1.5 text-xs text-muted-foreground">
          {status === null ? null : (
            <>
              <StatusLabel tone={ruleStateTone[status.state]}>
                {ruleStateText[status.state]}
              </StatusLabel>
              <span aria-hidden="true">·</span>
            </>
          )}
          {paused ? (
            <>
              <span>Paused</span>
              <span aria-hidden="true">·</span>
            </>
          ) : null}
          <span>
            <LastFiring wake={last} />
          </span>
          {trigger.kind === "schedule" &&
          trigger.cooldown_seconds === 0 ? null : (
            <>
              <span aria-hidden="true">·</span>
              <span>{quietText(trigger.cooldown_seconds)}</span>
            </>
          )}
        </p>
        {last !== null &&
        last.outcome === "refused" &&
        last.reason_text !== null ? (
          <p className="text-xs wrap-anywhere text-muted-foreground">
            {last.reason_text}
          </p>
        ) : null}
      </div>
      {may ? (
        <>
          <Switch
            aria-label={`On: ${sentence}`}
            checked={!paused}
            disabled={update.isPending}
            onCheckedChange={(on) =>
              update.mutate(
                {
                  triggerId: trigger.id,
                  body: { state: on ? "active" : "paused" },
                },
                {
                  onError: (error) =>
                    toast.error(problemText(error, triggerProblems)),
                }
              )
            }
          />
          <DropdownMenu>
            <DropdownMenuTrigger
              render={
                <Button
                  ref={menuButton}
                  variant="ghost"
                  size="icon-sm"
                  aria-label={`More for ${sentence}`}
                />
              }
            >
              <EllipsisIcon aria-hidden="true" />
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end" className="w-40">
              <DropdownMenuItem onClick={onEdit}>Edit trigger</DropdownMenuItem>
              <DropdownMenuItem
                variant="destructive"
                onClick={() => setDeleting(true)}
              >
                Delete trigger
              </DropdownMenuItem>
            </DropdownMenuContent>
          </DropdownMenu>
          <DeleteTriggerDialog
            agent={agent}
            trigger={trigger}
            open={deleting}
            onOpenChange={setDeleting}
            returnFocus={menuButton}
          />
        </>
      ) : null}
    </div>
  )
}

export function TriggersCard({
  agent,
  onEdit,
}: {
  agent: CustomAgent
  onEdit: (index: number) => void
}) {
  const query = useQuery(customAgentTriggersQuery(agent.id))
  const folders = useQuery(foldersQuery()).data
  const folderTitle = (id: string) =>
    folders?.find((folder) => folder.id === id)?.title ?? "one folder"
  const triggers = query.data
  return (
    <Card title="Wakes on">
      {triggers === undefined ? (
        query.isError ? (
          <div className="p-4">
            <LoadProblem
              title={couldNotLoad("the triggers")}
              detail={loadProblemText(query.error)}
              retrying={query.isFetching}
              onRetry={() => void query.refetch()}
            />
          </div>
        ) : (
          <Skeleton className="m-4 h-8" />
        )
      ) : triggers.length === 0 ? (
        <p className="px-4 py-3 text-13 text-muted-foreground">
          Nothing wakes it yet
        </p>
      ) : (
        <ul className="flex flex-col divide-y">
          {triggers.map((trigger, index) => (
            <li key={trigger.id}>
              <TriggerRow
                agent={agent}
                trigger={trigger}
                sentence={triggerSentence(trigger, folderTitle)}
                onEdit={() => onEdit(index)}
              />
            </li>
          ))}
        </ul>
      )}
    </Card>
  )
}
