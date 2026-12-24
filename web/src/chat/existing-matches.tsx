import { Link, useNavigate } from "@tanstack/react-router"
import { toast } from "sonner"

import { chatLink } from "@/lib/links"
import { Button, buttonVariants } from "@/components/ui/button"
import { cn } from "@/lib/utils"
import { RelativeTime } from "@/components/relative-time"
import type { Answer } from "@/answers/queries"
import { dashboardLink, observationLink } from "@/lib/links"
import {
  describeSubmitError,
  useCreateObservebaseRequest,
  type ObservebaseRequest,
} from "@/observebase/queries"

export type ExistingMatch = NonNullable<Answer["existing"]>[number]

const gradeText = {
  same: "Covers this",
  related: "Covers part of it",
} as const

function MatchLink({ match }: { match: ExistingMatch }) {
  return match.kind === "dashboard" ? (
    <Link
      {...dashboardLink(match.id, match.title)}
      className="font-medium underline-offset-2 hover:underline"
    >
      {match.title}
    </Link>
  ) : (
    <Link
      {...observationLink(match.id)}
      className="font-medium underline-offset-2 hover:underline"
    >
      {match.title}
    </Link>
  )
}

function OpenMatch({ match }: { match: ExistingMatch }) {
  const className = cn(buttonVariants({ size: "sm" }))
  return match.kind === "dashboard" ? (
    <Link {...dashboardLink(match.id, match.title)} className={className}>
      Open dashboard
    </Link>
  ) : (
    <Link {...observationLink(match.id)} className={className}>
      Open observation
    </Link>
  )
}

function sameRun(
  request: Pick<ObservebaseRequest, "chat_id" | "scope" | "model" | "effort">
) {
  const { scope } = request
  return {
    ...(request.chat_id === null ? {} : { chatId: request.chat_id }),
    ...(request.model == null ? {} : { model: request.model }),
    ...(request.effort == null ? {} : { effort: request.effort }),
    ...(scope === null
      ? {}
      : {
          datasourceUids: scope.datasource_uids,
          services: scope.services,
          ...(scope.from === null || scope.to === null
            ? {}
            : { from: scope.from, to: scope.to }),
        }),
  }
}

export function ExistingMatches({
  matches,
  prompt,
  request,
}: {
  matches: readonly ExistingMatch[]
  prompt: string | null
  request: Pick<ObservebaseRequest, "chat_id" | "scope" | "model" | "effort">
}) {
  const create = useCreateObservebaseRequest()
  const navigate = useNavigate()
  const busy = create.isPending || create.isSuccess
  const closest = matches.find((match) => match.grade === "same") ?? matches[0]
  if (closest === undefined) return null
  return (
    <div className="flex flex-col gap-2 rounded-card border px-3.5 py-3 text-13">
      <p>
        {matches.some((match) => match.grade === "same")
          ? "This already exists, so nothing new was built."
          : "Something close already exists, so nothing new was built."}
      </p>
      <ul className="flex flex-col gap-1.5">
        {matches.map((match) => (
          <li key={`${match.kind}-${match.id}`} className="flex flex-col">
            <span>
              <MatchLink match={match} />
              <span className="text-muted-foreground">
                {" "}
                {match.kind === "dashboard" ? "Dashboard" : "Observation"},{" "}
                {gradeText[match.grade].toLowerCase()}
              </span>
            </span>
            <span className="text-muted-foreground">
              {match.folder.title}, {match.owner}, changed{" "}
              <RelativeTime iso={match.changed_at} />
              {match.changed_by === "" ? "" : ` by ${match.changed_by}`}
            </span>
          </li>
        ))}
      </ul>
      <div className="flex flex-wrap items-center gap-1.5">
        <OpenMatch match={closest} />
        {prompt === null ? null : (
          <Button
            variant="outline"
            size="sm"
            disabled={busy}
            aria-busy={busy}
            onClick={() =>
              create.mutate(
                {
                  prompt,
                  kind: "ask",
                  buildNew: true,
                  ...sameRun(request),
                },
                {
                  onSuccess: (request) =>
                    void navigate(chatLink(request.chat_id ?? request.id)),
                  onError: (cause) =>
                    toast.error(describeSubmitError(cause).message),
                }
              )
            }
          >
            {busy ? "Building" : "Build a new one anyway"}
          </Button>
        )}
      </div>
    </div>
  )
}
