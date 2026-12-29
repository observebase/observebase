import { useState } from "react"
import { Link } from "@tanstack/react-router"

import { ApiError, sentence, loadProblemText } from "@/api/errors"
import { LoadProblem } from "@/components/load-problem"
import { Alert, AlertDescription } from "@/components/ui/alert"
import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select"
import { Skeleton } from "@/components/ui/skeleton"
import { couldNotLoad } from "@/lib/copy"

import {
  clientText,
  clientTextAtStart,
  remoteWarning,
  returnUrl,
} from "./consent-text"
import {
  useAnswerConnection,
  useConnectionRequest,
  useMyWorkspaces,
  useWorkspaceMode,
  type Answer,
  type ConnectionRequest,
  type MemberWorkspace,
} from "./queries"

const unopenableText =
  "Observebase got an address back that this page will not open. Start connecting again from your agent."

function isGone(error: unknown): boolean {
  return error instanceof ApiError && error.status === 404
}

function isOtherBrowser(error: unknown): boolean {
  return error instanceof ApiError && error.code === "browser_mismatch"
}

function activeOf(workspaces: MemberWorkspace[] | undefined) {
  return (workspaces ?? []).filter((each) => each.state === "active")
}

function onlySlug(choices: MemberWorkspace[]): string | null {
  return choices.length === 1 ? (choices[0]?.slug ?? null) : null
}

function workspaceName(choices: MemberWorkspace[], slug: string): string {
  return choices.find((each) => each.slug === slug)?.name ?? slug
}

function useWorkspaceRequest(requestId: string) {
  const asked = useConnectionRequest(requestId)
  const mode = useWorkspaceMode()
  const named = asked.data?.workspace ?? null
  const picks = mode.data === "multi" && asked.isSuccess && named === null
  const workspaces = useMyWorkspaces(mode.data === "multi")
  const choices = activeOf(workspaces.data)
  const [picked, setPicked] = useState<string | null>(null)
  const chosen = named ?? (picks ? (picked ?? onlySlug(choices)) : null)
  const request = useConnectionRequest(requestId, chosen)
  const loads = [asked, mode, request, ...(picks ? [workspaces] : [])]
  const workspace: WorkspaceChoice =
    named === null
      ? picks
        ? { choices, chosen, onPick: setPicked }
        : null
      : { named: workspaceName(choices, named) }
  return {
    request: request.data ?? asked.data,
    workspace,
    chosen,
    failed: loads.find((each) => each.isError),
    waiting: mode.isPending || (picks && workspaces.isPending),
  }
}

export function ConsentPage({ requestId }: { requestId: string }) {
  return (
    <main className="flex flex-1 flex-col items-center justify-center p-6">
      <div className="w-full max-w-[480px] rounded-card border bg-background p-6">
        <Connection requestId={requestId} />
      </div>
    </main>
  )
}

function Connection({ requestId }: { requestId: string }) {
  const { request, workspace, chosen, failed, waiting } =
    useWorkspaceRequest(requestId)
  const answer = useAnswerConnection(requestId)
  const [unopenable, setUnopenable] = useState(false)

  function respond(choice: Answer) {
    setUnopenable(false)
    answer.mutate(
      { answer: choice, slug: chosen },
      {
        onSuccess: (redirectTo) => {
          const target = returnUrl(redirectTo)
          if (target === null) setUnopenable(true)
          else window.location.assign(target)
        },
      }
    )
  }

  if (isOtherBrowser(failed?.error) || isOtherBrowser(answer.error)) {
    return <OtherBrowser />
  }
  if (isGone(failed?.error) || isGone(answer.error)) return <Gone />
  if (failed) {
    return (
      <LoadProblem
        title={couldNotLoad("this request")}
        detail={loadProblemText(failed.error)}
        retrying={failed.isFetching}
        onRetry={() => void failed.refetch()}
      />
    )
  }
  if (request === undefined || waiting) return <Pending />
  return (
    <Consent
      request={request}
      workspace={workspace}
      busy={answer.isPending || answer.isSuccess}
      answered={
        answer.isSuccess && !unopenable ? answer.variables.answer : null
      }
      problem={unopenable ? unopenableText : null}
      error={answer.error}
      onAnswer={respond}
    />
  )
}

function Gone() {
  return (
    <div className="flex flex-col gap-2">
      <h1 className="text-lg font-semibold tracking-tight">
        This request is no longer open
      </h1>
      <p className="text-sm text-muted-foreground">
        This request expired or was already answered. Start connecting again
        from your agent.
      </p>
      <Link
        to="/"
        className="text-sm underline underline-offset-4 hover:text-foreground"
      >
        Go to Observebase
      </Link>
    </div>
  )
}

function OtherBrowser() {
  return (
    <div className="flex flex-col gap-2">
      <h1 className="text-lg font-semibold tracking-tight">
        This connection was started in another browser
      </h1>
      <p className="text-sm text-muted-foreground">
        Only the browser your agent opened can approve a connection. If someone
        sent you this link, do not connect it. To connect your own agent, start
        connecting from it and approve in the browser it opens.
      </p>
      <Link
        to="/"
        className="text-sm underline underline-offset-4 hover:text-foreground"
      >
        Go to Observebase
      </Link>
    </div>
  )
}

function Pending() {
  return (
    <div
      className="flex flex-col gap-3"
      role="status"
      aria-label="Loading request"
    >
      <Skeleton className="h-6 w-3/4" />
      <Skeleton className="h-4 w-full" />
      <Skeleton className="h-4 w-5/6" />
    </div>
  )
}

type WorkspaceChoice =
  | { named: string }
  | {
      choices: MemberWorkspace[]
      chosen: string | null
      onPick: (slug: string) => void
    }
  | null

type ConsentProps = {
  request: ConnectionRequest
  workspace: WorkspaceChoice
  busy: boolean
  answered: Answer | null
  problem: string | null
  error: unknown
  onAnswer: (choice: Answer) => void
}

function Consent({
  request,
  workspace,
  busy,
  answered,
  problem,
  error,
  onAnswer,
}: ConsentProps) {
  const { client, user } = request
  const start = clientTextAtStart(client.name)
  return (
    <div className="flex flex-col gap-4">
      <div className="flex flex-wrap items-center gap-2">
        <h1 className="text-lg font-semibold tracking-tight wrap-anywhere">
          {`Connect ${clientText(client.name)} to Observebase`}
        </h1>
        {client.local ? null : <Badge variant="critical">Unverified</Badge>}
      </div>
      <WorkspaceLine workspace={workspace} />
      <p className="text-sm wrap-anywhere">
        {`Acts as you, ${user.name} (${user.email}), with your access`}
      </p>
      {client.local ? (
        <Alert>
          <AlertDescription>
            {`${start} receives this approval on this computer. Approve only if you just started connecting it yourself: any program on this computer can ask under any name.`}
          </AlertDescription>
        </Alert>
      ) : (
        <Alert variant="destructive">
          <AlertDescription>
            {remoteWarning(client.name, client.redirect_host)}
          </AlertDescription>
        </Alert>
      )}
      {request.replaces_grant ? (
        <p className="text-sm">
          You connected this client before. Approving replaces that connection.
        </p>
      ) : null}
      <AnswerProblem error={error} problem={problem} />
      <div className="flex justify-end gap-2">
        <Button
          variant="outline"
          disabled={busy}
          onClick={() => onAnswer("deny")}
        >
          Deny
        </Button>
        <Button
          disabled={busy || unpicked(workspace)}
          onClick={() => onAnswer("approve")}
        >
          Approve
        </Button>
      </div>
      {answered === null ? null : (
        <p role="status" className="text-xs text-muted-foreground">
          {`${answered === "approve" ? "Approved" : "Denied"}. Returning to ${client.redirect_host}.`}
        </p>
      )}
    </div>
  )
}

function unpicked(workspace: WorkspaceChoice): boolean {
  return (
    workspace !== null && "choices" in workspace && workspace.chosen === null
  )
}

function WorkspaceLine({ workspace }: { workspace: WorkspaceChoice }) {
  if (workspace === null) return null
  if ("named" in workspace) {
    return (
      <p className="text-sm wrap-anywhere">{`Workspace: ${workspace.named}`}</p>
    )
  }
  if (workspace.choices.length === 0) {
    return (
      <Alert variant="destructive">
        <AlertDescription>
          You are not a member of any active workspace, so you cannot approve
          this connection.
        </AlertDescription>
      </Alert>
    )
  }
  return (
    <div className="flex flex-col gap-2 text-sm">
      <Select
        items={workspace.choices.map((each) => ({
          value: each.slug,
          label: each.name,
        }))}
        value={workspace.chosen}
        onValueChange={(next: string | null) => {
          if (next !== null) workspace.onPick(next)
        }}
      >
        <SelectTrigger aria-label="Workspace" className="w-full">
          <SelectValue placeholder="Choose a workspace" />
        </SelectTrigger>
        <SelectContent alignItemWithTrigger={false} align="start">
          {workspace.choices.map((each) => (
            <SelectItem key={each.slug} value={each.slug}>
              {each.name}
            </SelectItem>
          ))}
        </SelectContent>
      </Select>
    </div>
  )
}

function AnswerProblem({
  error,
  problem,
}: {
  error: unknown
  problem: string | null
}) {
  if (problem !== null) {
    return (
      <Alert variant="destructive">
        <AlertDescription>{problem}</AlertDescription>
      </Alert>
    )
  }
  if (error === null || error === undefined) return null
  if (error instanceof ApiError && error.code === "too_many_grants") {
    return (
      <Alert variant="destructive">
        <AlertDescription>
          <p>{sentence(error.message)}</p>
          <Link
            to="/preferences"
            hash="connected-agents"
            className="underline underline-offset-3"
          >
            Open Preferences
          </Link>
        </AlertDescription>
      </Alert>
    )
  }
  return (
    <Alert variant="destructive">
      <AlertDescription>{loadProblemText(error)}</AlertDescription>
    </Alert>
  )
}
