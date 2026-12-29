import { useState } from "react"
import { Link } from "@tanstack/react-router"

import { ApiError, loadProblemText } from "@/api/errors"
import { LoadProblem } from "@/components/load-problem"
import { Alert, AlertDescription } from "@/components/ui/alert"
import { Button } from "@/components/ui/button"
import { Skeleton } from "@/components/ui/skeleton"
import { couldNotLoad } from "@/lib/copy"

import { computerText, loopbackUrl } from "./loopback"
import {
  useAnswerCLILogin,
  useCLILoginRequest,
  type CLIAnswer,
  type CLILoginRequest,
} from "./queries"

const unopenableText =
  "Observebase got an address back that this page will not open. Run observebase login --browser again."

function isGone(error: unknown): boolean {
  return error instanceof ApiError && error.status === 404
}

function isOtherBrowser(error: unknown): boolean {
  return error instanceof ApiError && error.code === "browser_mismatch"
}

export function CLILoginPage({ requestId }: { requestId: string }) {
  return (
    <main className="flex flex-1 flex-col items-center justify-center p-6">
      <div className="w-full max-w-[480px] rounded-card border bg-background p-6">
        <CLILogin requestId={requestId} />
      </div>
    </main>
  )
}

function CLILogin({ requestId }: { requestId: string }) {
  const request = useCLILoginRequest(requestId)
  const answer = useAnswerCLILogin(requestId)
  const [unopenable, setUnopenable] = useState(false)

  function respond(choice: CLIAnswer) {
    setUnopenable(false)
    answer.mutate(choice, {
      onSuccess: (redirectTo) => {
        const target = loopbackUrl(redirectTo)
        if (target === null) setUnopenable(true)
        else window.location.assign(target)
      },
    })
  }

  if (isOtherBrowser(request.error) || isOtherBrowser(answer.error)) {
    return <OtherBrowser />
  }
  if (isGone(request.error) || isGone(answer.error)) return <Gone />
  if (request.isError) {
    return (
      <LoadProblem
        title={couldNotLoad("this sign-in")}
        detail={loadProblemText(request.error)}
        retrying={request.isFetching}
        onRetry={() => void request.refetch()}
      />
    )
  }
  if (request.isPending) return <Pending />
  return (
    <Ask
      request={request.data}
      busy={answer.isPending || answer.isSuccess}
      answered={answer.isSuccess && !unopenable ? answer.variables : null}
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
        This sign-in is no longer open
      </h1>
      <p className="text-sm text-muted-foreground">
        It expired or was already answered. Run{" "}
        <code className="rounded-chip bg-muted px-1 py-px font-mono text-xs whitespace-nowrap">
          observebase login --browser
        </code>{" "}
        again.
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
        This sign-in was started in another browser
      </h1>
      <p className="text-sm text-muted-foreground">
        Only the browser the CLI opened can allow it. If someone sent you this
        link, do not allow it. To sign your own CLI in, run{" "}
        <code className="rounded-chip bg-muted px-1 py-px font-mono text-xs whitespace-nowrap">
          observebase login --browser
        </code>{" "}
        and answer in the browser it opens.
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
      aria-label="Loading sign-in"
    >
      <Skeleton className="h-6 w-3/4" />
      <Skeleton className="h-4 w-full" />
      <Skeleton className="h-4 w-5/6" />
    </div>
  )
}

const accessText: Record<
  CLILoginRequest["access"],
  { name: string; text: string }
> = {
  read: {
    name: "This sign-in only reads.",
    text: "It sees what you can see and changes nothing.",
  },
  write: {
    name: "This sign-in can make changes.",
    text: "It reads and changes what you can. Creating keys, approving agents and saving credentials stay in your browser. With it, a Superuser can also manage this server, including its users.",
  },
}

type AskProps = {
  request: CLILoginRequest
  busy: boolean
  answered: CLIAnswer | null
  problem: string | null
  error: unknown
  onAnswer: (choice: CLIAnswer) => void
}

function Ask({ request, busy, answered, problem, error, onAnswer }: AskProps) {
  const { user } = request
  const granted = accessText[request.access]
  return (
    <div className="flex flex-col gap-4">
      <h1 className="text-lg font-semibold tracking-tight wrap-anywhere">
        Sign in the observebase CLI
      </h1>
      <div className="flex flex-col gap-2 text-sm wrap-anywhere">
        <p>
          {`Allow the observebase CLI on ${computerText(request.label)} to act as you, ${user.name} (${user.email})?`}
        </p>
        <p>
          <strong className="font-medium">{granted.name}</strong> {granted.text}
        </p>
        <p>{`After you answer, your browser returns to ${request.redirect_host}.`}</p>
      </div>
      <Alert>
        <AlertDescription>
          Allow only a sign-in you just started yourself with observebase login
          --browser: any program on this computer can start one under any name.
        </AlertDescription>
      </Alert>
      {problem !== null || (error !== null && error !== undefined) ? (
        <Alert variant="destructive">
          <AlertDescription>
            {problem ?? loadProblemText(error)}
          </AlertDescription>
        </Alert>
      ) : null}
      <div className="flex justify-end gap-2">
        <Button
          variant="outline"
          disabled={busy}
          onClick={() => onAnswer("deny")}
        >
          Cancel
        </Button>
        <Button disabled={busy} onClick={() => onAnswer("approve")}>
          Allow
        </Button>
      </div>
      {answered === null ? null : (
        <p role="status" className="text-xs text-muted-foreground">
          {answered === "approve"
            ? "Allowed. Return to your terminal."
            : "Cancelled. Return to your terminal."}
        </p>
      )}
    </div>
  )
}
