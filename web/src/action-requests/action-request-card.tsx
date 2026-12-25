import { useId, type ReactNode } from "react"
import { toast } from "sonner"

import { problemText } from "@/api/errors"
import { AuthorMark } from "@/components/author-mark"
import { CopyButton } from "@/components/copy-button"
import { RelativeTime } from "@/components/relative-time"
import { StatusLabel } from "@/components/status-label"
import { Alert, AlertDescription } from "@/components/ui/alert"
import { Button } from "@/components/ui/button"
import { actorText, markOf } from "@/lib/author"

import {
  decisionProblems,
  outcomeText,
  ruleText,
  stateViews,
} from "./action-request-text"
import {
  useDecideActionRequest,
  type ActionRequest,
  type Decision,
} from "./queries"

function Verbatim({ label, text }: { label: string; text: string }) {
  return (
    <pre
      aria-label={label}
      role="region"
      className="rounded-card border bg-canvas p-3 font-mono text-13 wrap-anywhere whitespace-pre-wrap"
    >
      <bdo dir="ltr">{text}</bdo>
    </pre>
  )
}

function Part({
  title,
  note,
  action,
  children,
}: {
  title: string
  note?: string | undefined
  action?: ReactNode
  children: ReactNode
}) {
  return (
    <div className="flex min-w-0 flex-col gap-1.5">
      <div className="flex items-center justify-between gap-2">
        <h3 className="text-13 font-medium">{title}</h3>
        {action}
      </div>
      {children}
      {note === undefined ? null : (
        <p className="text-xs text-muted-foreground">{note}</p>
      )}
    </div>
  )
}

function Approvals({ request }: { request: ActionRequest }) {
  const { approvals, approval_rules: rules } = request
  if (rules.length === 0 && approvals.length < 2) return null
  return (
    <Part title="Approvals">
      <ul className="flex flex-col gap-1 text-13">
        {rules.map((rule) => (
          <li key={ruleText(rule)} className="wrap-anywhere">
            {ruleText(rule)}
          </li>
        ))}
        {approvals.map((approval) => (
          <li key={approval.id} className="wrap-anywhere text-muted-foreground">
            {approval.name} <RelativeTime iso={approval.approved_at} />
          </li>
        ))}
      </ul>
    </Part>
  )
}

function Decided({ request }: { request: ActionRequest }) {
  if (request.decided_by === null) return null
  const verb = request.state === "rejected" ? "Rejected" : "Approved"
  return (
    <p className="text-13 text-muted-foreground">
      {verb} by {request.decided_by.name}{" "}
      <RelativeTime iso={request.decided_at} />
    </p>
  )
}

function approvalNote(request: ActionRequest, mayApprove: boolean): string {
  if (request.approval_rules.length > 0)
    return "The call is sent once, as soon as it has every approval it needs."
  return mayApprove
    ? "Approving sends exactly this call, once."
    : "An Editor or an Admin who can see this request can approve it."
}

function DecisionButtons({ request }: { request: ActionRequest }) {
  const decide = useDecideActionRequest(request)
  const mayApprove = request.allowed_actions.includes("approve")
  const mayReject = request.allowed_actions.includes("reject")
  const mayRunNow = request.approval_rules.length === 0

  function send(decision: Decision) {
    if (decide.isPending) return
    decide.mutate(decision, {
      onSuccess: (decided) => {
        if (decided.state === "rejected") toast.success("Rejected the request")
        if (decided.state === "waiting") toast.success("Stored your approval")
      },
    })
  }

  const busy = (decision: Decision) =>
    decide.isPending && decide.variables === decision
  return (
    <div className="flex flex-col gap-2 border-t pt-3">
      {decide.isError ? (
        <Alert variant="destructive">
          <AlertDescription>
            {problemText(decide.error, decisionProblems)}
          </AlertDescription>
        </Alert>
      ) : null}
      {mayApprove || mayReject ? (
        <div className="flex flex-wrap items-center gap-2">
          {mayApprove ? (
            <Button
              disabled={decide.isPending}
              focusableWhenDisabled
              className="narrow:h-11"
              aria-busy={busy("approve") || undefined}
              onClick={() => send("approve")}
            >
              {mayRunNow ? "Approve and run" : "Approve"}
            </Button>
          ) : null}
          {mayReject ? (
            <Button
              variant="outline"
              disabled={decide.isPending}
              focusableWhenDisabled
              className="narrow:h-11"
              aria-busy={busy("reject") || undefined}
              onClick={() => send("reject")}
            >
              Reject
            </Button>
          ) : null}
        </div>
      ) : null}
      <p className="text-xs text-muted-foreground">
        {approvalNote(request, mayApprove)}
      </p>
    </div>
  )
}

export function ActionRequestCard({ request }: { request: ActionRequest }) {
  const titleId = useId()
  const view = stateViews[request.state]
  const outcome = outcomeText(request)
  return (
    <section
      aria-labelledby={titleId}
      className="flex min-w-0 flex-col gap-4 rounded-card border px-4 py-3.5"
    >
      <div className="flex flex-col gap-1">
        <div className="flex flex-wrap items-start justify-between gap-x-3 gap-y-1">
          <h2
            id={titleId}
            className="min-w-0 font-mono text-sm font-semibold wrap-anywhere"
          >
            {request.tool}
          </h2>
          <span className="text-13">
            <StatusLabel tone={view.tone}>{view.label}</StatusLabel>
          </span>
        </div>
        <p className="text-13 wrap-anywhere text-muted-foreground">
          On {request.source.name}, {request.source.host}
        </p>
        <p className="flex flex-wrap items-center gap-1.5 text-13 text-muted-foreground">
          <AuthorMark mark={markOf(request.requested_by)} size={20} />
          <span className="min-w-0 wrap-anywhere">
            {actorText(request.requested_by)}
          </span>
          <RelativeTime iso={request.created_at} />
        </p>
      </div>
      {request.destructive ? (
        <p className="text-13">
          <StatusLabel tone="warning">
            The server marks this tool as destructive. It can delete or
            overwrite something.
          </StatusLabel>
        </p>
      ) : null}
      <Part
        title="Arguments"
        action={
          <CopyButton
            text={request.arguments}
            label="Copy arguments"
            size="icon-sm"
            className="narrow:size-11"
          />
        }
      >
        <Verbatim label="Arguments" text={request.arguments} />
      </Part>
      {request.reason === "" ? null : (
        <Part title="Reason the agent gave">
          <p className="text-13 wrap-anywhere whitespace-pre-wrap">
            {request.reason}
          </p>
        </Part>
      )}
      <Approvals request={request} />
      <div className="flex flex-col gap-1">
        <Decided request={request} />
        {outcome === null ? null : <p className="text-13">{outcome}</p>}
        {request.state === "waiting" ? (
          <p className="text-13 text-muted-foreground">
            Expires: <RelativeTime iso={request.expires_at} />
          </p>
        ) : null}
      </div>
      {request.result === null || request.result === "" ? null : (
        <Part
          title="Answer of the server"
          note={
            request.result_truncated
              ? "The answer was longer. Only its start is kept."
              : undefined
          }
        >
          <Verbatim label="Answer of the server" text={request.result} />
        </Part>
      )}
      {request.state === "waiting" ? (
        <DecisionButtons request={request} />
      ) : null}
    </section>
  )
}
