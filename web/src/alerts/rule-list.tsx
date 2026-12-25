import { useRef, useState } from "react"
import { useQuery } from "@tanstack/react-query"
import { Link, useRouteContext } from "@tanstack/react-router"
import { toast } from "sonner"

import { loadProblemText, problemText } from "@/api/errors"
import { DataGrid, type DataGridColumn } from "@/components/data-grid/data-grid"
import { EmptyState } from "@/components/empty-state"
import { LoadProblem } from "@/components/load-problem"
import { PageHeader } from "@/components/page-header"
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
import { Skeleton } from "@/components/ui/skeleton"
import { couldNotLoad } from "@/lib/copy"
import { dashboardLink } from "@/lib/links"
import { roleAtLeast } from "@/lib/roles"

import { alertRulesQuery, useDeleteAlertRule } from "./queries"
import { RulePanel } from "./rule-panel"
import {
  conditionText,
  problemTexts,
  ruleStatus,
  watchedText,
  type AlertRule,
} from "./rule-view"

export function RuleList() {
  const { principal } = useRouteContext({ from: "/_authed" })
  const editor = roleAtLeast(principal.role, "editor")
  const query = useQuery(alertRulesQuery)
  const rules = query.data?.alert_rules
  const newButton = useRef<HTMLButtonElement>(null)
  const [editing, setEditing] = useState<AlertRule | "new" | null>(null)
  const columns = editor
    ? [...facts, actions((rule) => setEditing(rule))]
    : facts
  return (
    <>
      <PageHeader
        title="Alert rules"
        actions={
          editor ? (
            <Button ref={newButton} onClick={() => setEditing("new")}>
              New rule
            </Button>
          ) : undefined
        }
      />
      {rules === undefined ? (
        query.isError ? (
          <LoadProblem
            title={couldNotLoad("alert rules")}
            detail={loadProblemText(query.error)}
            retrying={query.isFetching}
            onRetry={() => void query.refetch()}
          />
        ) : (
          <Skeleton aria-busy="true" className="h-28 rounded-card" />
        )
      ) : rules.length === 0 ? (
        <EmptyState framed title="No alert rules yet.">
          A rule checks a service or a dashboard panel on a schedule, and opens
          an alert when a value passes its threshold.
        </EmptyState>
      ) : (
        <DataGrid
          label="Alert rules"
          rows={rules}
          columns={columns}
          rowId={(rule) => rule.id}
        />
      )}
      {editing === null ? null : (
        <RulePanel
          key={editing === "new" ? "new" : editing.id}
          rule={editing === "new" ? null : editing}
          trigger={newButton}
          onClose={() => setEditing(null)}
        />
      )}
    </>
  )
}

const facts: DataGridColumn<AlertRule>[] = [
  {
    id: "name",
    header: "Rule",
    minWidth: 220,
    flex: 2,
    autoHeight: true,
    cell: (rule) => (
      <span className="flex min-w-0 flex-col gap-0.5 py-2">
        <span className="font-medium wrap-anywhere">{rule.name}</span>
        {rule.problem === null || rule.state === "paused" ? null : (
          <span className="text-muted-foreground">
            {problemTexts[rule.problem]}
          </span>
        )}
      </span>
    ),
  },
  {
    id: "watches",
    header: "Fires when",
    minWidth: 240,
    flex: 2,
    autoHeight: true,
    cell: (rule) => (
      <span className="py-2 wrap-anywhere">
        {"dashboard_id" in rule.source ? (
          <Link
            {...dashboardLink(rule.source.dashboard_id)}
            className="underline underline-offset-4"
          >
            {watchedText(rule)}
          </Link>
        ) : (
          watchedText(rule)
        )}{" "}
        {conditionText(rule)}
      </span>
    ),
  },
  {
    id: "status",
    header: "Status",
    width: 140,
    status: true,
    cell: (rule) => {
      const status = ruleStatus(rule)
      return <StatusLabel tone={status.tone}>{status.label}</StatusLabel>
    },
  },
  {
    id: "severity",
    header: "Severity",
    width: 120,
    cell: (rule) => rule.severity ?? "",
  },
  {
    id: "checked",
    header: "Checked",
    width: 120,
    cell: (rule) => (
      <span className="whitespace-nowrap text-muted-foreground">
        <RelativeTime iso={rule.checked_at} fallback="Not yet" />
      </span>
    ),
  },
]

function actions(onEdit: (rule: AlertRule) => void): DataGridColumn<AlertRule> {
  return {
    id: "actions",
    header: "Actions",
    action: true,
    align: "right",
    width: 150,
    cell: (rule) => (
      <span className="inline-flex items-center justify-end gap-2">
        <Button
          variant="outline"
          size="xs"
          aria-label={`Edit ${rule.name}`}
          onClick={() => onEdit(rule)}
        >
          Edit
        </Button>
        <DeleteRuleButton rule={rule} />
      </span>
    ),
  }
}

function DeleteRuleButton({ rule }: { rule: AlertRule }) {
  const trigger = useRef<HTMLButtonElement>(null)
  const [open, setOpen] = useState(false)
  const remove = useDeleteAlertRule()

  function changeOpen(next: boolean) {
    if (!next && remove.isPending) return
    setOpen(next)
    if (!next) remove.reset()
  }

  function confirm() {
    remove.mutate(rule.id, {
      onSuccess: () => {
        toast.success(`Deleted ${rule.name}`)
        setOpen(false)
      },
    })
  }

  return (
    <>
      <Button
        ref={trigger}
        variant="outline"
        size="xs"
        aria-label={`Delete ${rule.name}`}
        onClick={() => setOpen(true)}
      >
        Delete
      </Button>
      <AlertDialog open={open} onOpenChange={changeOpen}>
        <AlertDialogContent finalFocus={trigger}>
          <AlertDialogHeader>
            <AlertDialogTitle className="wrap-anywhere">
              Delete {rule.name}?
            </AlertDialogTitle>
            <AlertDialogDescription>
              Its firing alerts are resolved, and past alerts stay in the list.
            </AlertDialogDescription>
          </AlertDialogHeader>
          {remove.isError ? (
            <Alert variant="destructive">
              <AlertDescription>{problemText(remove.error)}</AlertDescription>
            </Alert>
          ) : null}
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
              Delete rule
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </>
  )
}
