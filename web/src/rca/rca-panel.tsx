import { useId, useState, type RefObject } from "react"
import { useQuery, type UseQueryResult } from "@tanstack/react-query"
import { LoaderCircleIcon } from "lucide-react"
import { toast } from "sonner"

import { loadProblemText } from "@/api/errors"
import { useServerOffers } from "@/api/me"
import { LoadProblem } from "@/components/load-problem"
import { RelativeTime } from "@/components/relative-time"
import { Alert, AlertAction, AlertDescription } from "@/components/ui/alert"
import { Button } from "@/components/ui/button"
import { Skeleton } from "@/components/ui/skeleton"
import { couldNotLoad } from "@/lib/copy"
import type { Block, Observation } from "@/observations/queries"
import { cn } from "@/lib/utils"
import { SidePanel } from "@/shell/side-panel"

import { publishProblem, type PublishProblem } from "./publish-problem"
import { linkFormBlock, RcaLinks } from "./rca-links"
import { RevisionActions } from "./revision-actions"
import { unwrittenSections } from "./unwritten-sections"
import { rcasQuery, usePublishRca, type RcaSummary } from "./queries"
import { actorText } from "@/lib/author"

type Props = {
  observation: Observation
  onClose: () => void
  trigger: RefObject<HTMLElement | null>
  personal: boolean
  privateFolder?: (() => void) | undefined
  blocks?: readonly Block[]
  onShowBlock?: ((blockId: string) => void) | undefined
}

function PublishForm({
  blocks,
  next,
  publishing,
  problem,
  onPublish,
  onShowBlock,
}: {
  blocks: readonly Block[]
  next: number
  publishing: boolean
  problem: PublishProblem | null
  onPublish: () => void
  onShowBlock: ((blockId: string) => void) | undefined
}) {
  const unwritten = unwrittenSections(blocks)
  const failedBlockId = problem?.blockId
  return (
    <div className="flex flex-col gap-2">
      {unwritten.length === 0 ? null : (
        <Alert>
          <AlertDescription>
            Nobody has written these sections yet: {unwritten.join(", ")}. You
            can still publish.
          </AlertDescription>
        </Alert>
      )}
      <div>
        <Button
          focusableWhenDisabled
          disabled={publishing}
          aria-busy={publishing}
          onClick={onPublish}
        >
          {publishing ? (
            <LoaderCircleIcon
              aria-hidden="true"
              className="size-3.5 motion-safe:animate-spin"
            />
          ) : null}
          {publishing ? "Publishing" : `Publish revision ${next}`}
        </Button>
      </div>
      {problem === null ? null : (
        <Alert variant="destructive">
          <AlertDescription>{problem.text}</AlertDescription>
          {failedBlockId === undefined || onShowBlock === undefined ? null : (
            <AlertAction>
              <Button
                variant="outline"
                size="sm"
                onClick={() => onShowBlock(failedBlockId)}
              >
                Show block
              </Button>
            </AlertAction>
          )}
        </Alert>
      )}
    </div>
  )
}

function RevisionList({
  revisions,
  selected,
  onSelect,
}: {
  revisions: UseQueryResult<RcaSummary[]>
  selected: number | null
  onSelect: (revision: number | null) => void
}) {
  const list = revisions.data
  if (list === undefined) {
    return revisions.isError ? (
      <LoadProblem
        title={couldNotLoad("revisions")}
        detail={loadProblemText(revisions.error)}
        retrying={revisions.isFetching}
        onRetry={() => void revisions.refetch()}
      />
    ) : (
      <Skeleton className="h-16 w-full animate-none motion-safe:animate-pulse" />
    )
  }
  if (list.length === 0) {
    return <p className="text-13 text-muted-foreground">Not published yet.</p>
  }
  return (
    <ul className="rounded-card border">
      {list.map((rca) => (
        <RevisionRow
          key={rca.id}
          rca={rca}
          selected={selected === rca.revision}
          onSelect={() =>
            onSelect(selected === rca.revision ? null : rca.revision)
          }
        />
      ))}
    </ul>
  )
}

export function RcaPanel({
  observation,
  onClose,
  trigger,
  personal,
  privateFolder,
  blocks = [],
  onShowBlock,
}: Props) {
  const headingId = useId()
  const offersPublicLinks = useServerOffers().public_links
  const revisions = useQuery(rcasQuery(observation.id))
  const publish = usePublishRca(observation.id)
  const [selected, setSelected] = useState<number | null>(null)
  const [problem, setProblem] = useState<PublishProblem | null>(null)
  const canPublish = observation.allowed_actions.includes("publish")
  const list = revisions.data
  const chosen =
    selected === null
      ? undefined
      : list?.find((rca) => rca.revision === selected)

  function submit() {
    if (publish.isPending) return
    setProblem(null)
    publish.mutate(undefined, {
      onSuccess: ({ rca }) => {
        toast.success(`Published revision ${rca.revision}`)
        setSelected(rca.revision)
      },
      onError: (error) => setProblem(publishProblem(error, blocks)),
    })
  }

  return (
    <SidePanel
      title={canPublish ? "Publish as RCA" : "RCA revisions"}
      trigger={trigger}
      closeDisabled={publish.isPending}
      onClose={onClose}
    >
      {canPublish ? (
        list === undefined ? null : (
          <PublishForm
            blocks={blocks}
            next={(list[0]?.revision ?? 0) + 1}
            publishing={publish.isPending}
            problem={problem}
            onPublish={submit}
            onShowBlock={
              onShowBlock === undefined
                ? undefined
                : (blockId) => {
                    onShowBlock(blockId)
                    onClose()
                  }
            }
          />
        )
      ) : privateFolder !== undefined ? (
        <div className="flex flex-col items-start gap-2">
          <p className="text-13 text-muted-foreground">
            Only you can open this observation. Move it to a shared folder to
            publish it as an RCA.
          </p>
          <Button variant="outline" onClick={privateFolder}>
            Move to folder
          </Button>
        </div>
      ) : null}
      <section aria-labelledby={headingId} className="flex flex-col gap-2">
        <h3 id={headingId} className="text-13 font-semibold">
          Revisions
        </h3>
        <RevisionList
          revisions={revisions}
          selected={selected}
          onSelect={setSelected}
        />
      </section>
      {chosen === undefined ? null : (
        <RevisionActions
          key={`actions-${chosen.revision}`}
          observationId={observation.id}
          rca={chosen}
          canPublish={canPublish}
          onWithdrawn={() => setSelected(null)}
        />
      )}
      {chosen === undefined || !offersPublicLinks ? null : (
        <section
          aria-label={`Public links of revision ${chosen.revision}`}
          className="flex flex-col gap-2"
        >
          <h3 className="text-13 font-semibold">
            Public links, revision {chosen.revision}
          </h3>
          <RcaLinks
            key={chosen.revision}
            observationId={observation.id}
            revision={chosen.revision}
            form={linkFormBlock(chosen, { personal, canPublish })}
          />
        </section>
      )}
    </SidePanel>
  )
}

function RevisionRow({
  rca,
  selected,
  onSelect,
}: {
  rca: RcaSummary
  selected: boolean
  onSelect: () => void
}) {
  return (
    <li className="border-b last:border-b-0">
      <button
        type="button"
        aria-pressed={selected}
        onClick={onSelect}
        className={cn(
          "flex w-full items-baseline justify-between gap-3 px-3 py-2 text-left text-13 outline-none first:rounded-t-card last:rounded-b-card hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring",
          selected && "bg-muted"
        )}
      >
        <span className="font-medium">Revision {rca.revision}</span>
        <span className="min-w-0 truncate text-xs text-muted-foreground">
          {actorText(rca.created_by)}, <RelativeTime iso={rca.created_at} />
        </span>
      </button>
    </li>
  )
}
