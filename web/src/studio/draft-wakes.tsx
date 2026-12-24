import { useState } from "react"
import { useIsFetching, useQuery, useQueryClient } from "@tanstack/react-query"
import { CalendarIcon, GaugeIcon, ZapIcon } from "lucide-react"

import { loadProblemText } from "@/api/errors"
import { customAgentKeys } from "@/api/keys"
import { Button } from "@/components/ui/button"
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select"
import { Skeleton } from "@/components/ui/skeleton"

import {
  BacktestChart,
  BacktestNotes,
  backtestSummary,
} from "./backtest-result"
import { triggerEdit } from "./draft-edit"
import { EditButton, type EditControls } from "./draft-rows"
import { TriggerEditor } from "./draft-trigger-editor"
import { draftBacktestQuery, type CustomAgentDraft } from "./queries"
import { Muted } from "./section"
import { triggerSentence } from "./trigger-text"
import type { CreateTrigger } from "./triggers"

const windows = [
  { value: "86400", label: "Last 24 hours" },
  { value: "604800", label: "Last 7 days" },
  { value: "2592000", label: "Last 30 days" },
]

const defaultWindow = "604800"

const kindIcon = {
  event: ZapIcon,
  rule: GaugeIcon,
  schedule: CalendarIcon,
}

function TriggerBacktest({
  trigger,
  index,
  draft,
  label,
  windowSeconds,
  edit,
}: {
  trigger: CreateTrigger
  index: number
  draft: CustomAgentDraft
  label: string
  windowSeconds: number
  edit: EditControls | undefined
}) {
  const query = useQuery(
    draftBacktestQuery(
      {
        trigger,
        datasource_uids: draft.datasource_uids,
        cost_cap_usd: draft.cost_cap_usd,
      },
      windowSeconds
    )
  )
  const Icon = kindIcon[trigger.kind]
  const editing =
    edit !== undefined && edit.active !== null && "trigger" in edit.active
      ? edit.active.trigger === index
      : false
  return (
    <li className="flex flex-col gap-2 border-t pt-3 pb-1">
      {edit !== undefined && editing ? (
        <div className="-mx-2 rounded-card bg-muted p-2 text-13">
          <TriggerEditor
            trigger={trigger}
            datasourceUids={draft.datasource_uids}
            busy={edit.frozen}
            problem={edit.problem}
            onCancel={edit.cancel}
            onDone={(next) =>
              edit.commit(
                next === null ? null : triggerEdit(draft.triggers, index, next)
              )
            }
          />
        </div>
      ) : (
        <div className="flex items-center gap-2 text-13">
          <Icon
            aria-hidden="true"
            className="size-4 flex-none text-muted-foreground"
          />
          <span className="min-w-0 flex-1">{label}</span>
          <span
            role="status"
            className="text-xs whitespace-nowrap text-muted-foreground"
          >
            {query.data === undefined ? null : backtestSummary(query.data)}
          </span>
          {edit === undefined ? null : (
            <EditButton
              label="Edit trigger"
              disabled={edit.frozen}
              onClick={() => edit.open({ trigger: index })}
            />
          )}
        </div>
      )}
      {query.data !== undefined ? (
        <>
          <BacktestNotes result={query.data} />
          {query.data.kind === "rule" ? (
            <BacktestChart result={query.data} />
          ) : null}
        </>
      ) : query.isError ? (
        <Muted>
          Could not replay this trigger: {loadProblemText(query.error)}
        </Muted>
      ) : (
        <Skeleton aria-busy="true" className="h-16 rounded-card" />
      )}
    </li>
  )
}

export function WakesOn({
  draft,
  folderTitle,
  edit,
}: {
  draft: CustomAgentDraft | null
  folderTitle: (id: string) => string
  edit: EditControls | undefined
}) {
  const queryClient = useQueryClient()
  const [picked, setPicked] = useState(defaultWindow)
  const [applied, setApplied] = useState(defaultWindow)
  const replaying =
    useIsFetching({ queryKey: customAgentKeys.draftBacktests }) > 0

  function backtest() {
    void queryClient.invalidateQueries({
      queryKey: customAgentKeys.draftBacktests,
      refetchType: picked === applied ? "active" : "none",
    })
    setApplied(picked)
  }

  return (
    <section aria-labelledby="draft-wakes-on" className="flex flex-col">
      <div className="flex items-center gap-2 pt-3 pb-2">
        <h3 id="draft-wakes-on" className="flex-1 text-13 font-semibold">
          Wakes on
        </h3>
        {draft === null || draft.triggers.length === 0 ? null : (
          <>
            <Select
              items={windows}
              value={picked}
              onValueChange={(next: string | null) =>
                setPicked(next ?? defaultWindow)
              }
            >
              <SelectTrigger aria-label="Backtest range" className="w-36">
                <SelectValue />
              </SelectTrigger>
              <SelectContent alignItemWithTrigger={false} align="end">
                {windows.map((item) => (
                  <SelectItem key={item.value} value={item.value}>
                    {item.label}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
            <Button
              variant="outline"
              disabled={replaying || (edit?.frozen ?? false)}
              aria-busy={replaying}
              onClick={backtest}
            >
              Backtest
            </Button>
          </>
        )}
      </div>
      {draft === null || draft.triggers.length === 0 ? (
        <p className="border-t py-2.5 text-13 text-muted-foreground">
          {draft === null ? "No triggers yet" : "No triggers"}
        </p>
      ) : (
        <ul className="flex flex-col">
          {draft.triggers.map((trigger, index) => (
            <TriggerBacktest
              key={`${index}:${JSON.stringify(trigger)}`}
              trigger={trigger}
              index={index}
              draft={draft}
              label={triggerSentence(trigger, folderTitle)}
              windowSeconds={Number(applied)}
              edit={edit}
            />
          ))}
        </ul>
      )}
    </section>
  )
}
