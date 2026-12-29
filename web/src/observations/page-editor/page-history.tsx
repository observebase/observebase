import { useEffect, useId, useMemo, useState, type ReactNode } from "react"
import { useInfiniteQuery } from "@tanstack/react-query"
import { toast } from "sonner"

import { dayLabel, withDayBreaks } from "@/activity/day-label"
import { useToday } from "@/activity/timeline-list"
import { loadProblemText } from "@/api/errors"
import { AuthorMark } from "@/components/author-mark"
import { LoadProblem } from "@/components/load-problem"
import { Button } from "@/components/ui/button"
import { Skeleton } from "@/components/ui/skeleton"
import { actingLine, markOf } from "@/lib/author"
import { couldNotLoad } from "@/lib/copy"
import { formatDate } from "@/lib/date-format"
import { cn } from "@/lib/utils"
import { SidePanel } from "@/shell/side-panel"

import {
  canReturnTo,
  pageHistoryQuery,
  restoreProblemText,
  useRestoreBlock,
  useRestorePage,
  type BlockVersion,
} from "../page-history-queries"
import {
  changeTexts,
  momentsOf,
  needsOlder,
  pageAt,
  type Moment,
} from "../page-moments"
import type { Observation } from "../queries"
import { PageThen } from "./page-then"

const noVersions: readonly BlockVersion[] = []

function clockTime(at: string): string {
  return formatDate(Date.parse(at), "HH:mm")
}

function whoText({ author }: Moment): string {
  const acting = actingLine(author)
  return acting === null ? author.label : `${author.label}, ${acting}`
}

type Props = {
  observation: Observation
  canRestore: boolean
  onClose: () => void
}

function useVersions(observation: Observation) {
  const history = useInfiniteQuery({
    ...pageHistoryQuery(observation.id),
    refetchOnMount: "always",
  })
  const {
    hasNextPage,
    isFetchingNextPage,
    isFetchNextPageError,
    fetchNextPage,
  } = history
  const versions = useMemo(
    () => history.data?.pages.flatMap((page) => page.versions) ?? noVersions,
    [history.data]
  )
  const moments = useMemo(() => momentsOf(versions), [versions])
  const [chosenKey, setChosenKey] = useState<string | null>(null)
  const chosen =
    moments.find(({ key }) => key === chosenKey) ?? moments[0] ?? null
  const blocks = useMemo(() => observation.blocks ?? [], [observation.blocks])
  const isPartial =
    chosen !== null && hasNextPage && needsOlder(versions, blocks, chosen)
  useEffect(() => {
    if (isPartial && !isFetchingNextPage && !isFetchNextPageError) {
      void fetchNextPage()
    }
  }, [isPartial, isFetchingNextPage, isFetchNextPageError, fetchNextPage])
  const page = useMemo(
    () =>
      chosen === null || isPartial ? null : pageAt(versions, blocks, chosen),
    [chosen, isPartial, versions, blocks]
  )
  return { history, versions, moments, chosen, choose: setChosenKey, page }
}

function ShownVersion({ moment }: { moment: Moment }) {
  return (
    <div
      role="status"
      className="flex flex-wrap items-center gap-x-3 gap-y-1 rounded-control bg-muted px-3 py-2 text-13"
    >
      <span className="font-medium">
        {`${moment.author.label}'s version from ${clockTime(moment.at)}`}
      </span>
      <span className="text-muted-foreground">
        Green was added and red was removed
      </span>
    </div>
  )
}

export default function PageHistory({
  observation,
  canRestore,
  onClose,
}: Props) {
  const { history, versions, moments, chosen, choose, page } =
    useVersions(observation)
  const { hasNextPage, isFetchingNextPage, fetchNextPage } = history
  const isEmpty = history.isSuccess && moments.length === 0
  const problem = history.isError ? (
    <LoadProblem
      title={couldNotLoad("the version history")}
      detail={loadProblemText(history.error)}
      retrying={history.isFetching}
      onRetry={() =>
        void (history.isFetchNextPageError
          ? fetchNextPage()
          : history.refetch())
      }
    />
  ) : null

  return (
    <>
      {chosen === null ? null : <ShownVersion moment={chosen} />}
      {page === null && !isEmpty ? (
        (problem ?? (
          <div aria-busy="true" className="flex flex-col gap-6">
            <Skeleton className="h-24 rounded-card" />
            <Skeleton className="h-40 rounded-card" />
          </div>
        ))
      ) : (
        <PageThen observation={observation} page={page ?? []} />
      )}
      <SidePanel
        title="Version history"
        panelKey="page-history"
        kind="page-history"
        initialWidth={380}
        onClose={onClose}
      >
        {history.isPending ? (
          <Skeleton aria-busy="true" className="h-24 rounded-card" />
        ) : null}
        {isEmpty ? (
          <p className="text-13 text-muted-foreground">No changes yet</p>
        ) : null}
        {chosen === null ? null : (
          <Moments
            observationId={observation.id}
            versions={versions}
            moments={moments}
            chosen={chosen}
            onChoose={choose}
            restore={
              canRestore && history.data !== undefined ? (
                <RestoreButtons
                  observation={observation}
                  versions={versions}
                  moment={chosen}
                  isNow={chosen === moments[0]}
                  updatedAt={history.data.pages[0]?.updated_at ?? ""}
                  onRestored={onClose}
                />
              ) : null
            }
          />
        )}
        {hasNextPage ? (
          <Button
            variant="outline"
            size="sm"
            className="self-center"
            disabled={isFetchingNextPage}
            focusableWhenDisabled
            aria-busy={isFetchingNextPage}
            onClick={() => void fetchNextPage()}
          >
            Show older versions
          </Button>
        ) : null}
      </SidePanel>
    </>
  )
}

function Moments({
  observationId,
  versions,
  moments,
  chosen,
  onChoose,
  restore,
}: {
  observationId: string
  versions: readonly BlockVersion[]
  moments: readonly Moment[]
  chosen: Moment
  onChoose: (key: string) => void
  restore: ReactNode
}) {
  const today = useToday()
  const rows = withDayBreaks(moments, today)
  return (
    <ol aria-label="Versions" className="flex flex-col gap-1">
      {rows.map((row) =>
        row.kind === "day" ? (
          <li
            key={row.key}
            className="pt-2 pb-1 text-xs font-medium text-muted-foreground first:pt-0"
          >
            {row.label}
          </li>
        ) : (
          <MomentRow
            key={row.entry.key}
            observationId={observationId}
            versions={versions}
            moment={row.entry}
            isChosen={row.entry === chosen}
            onChoose={onChoose}
            restore={restore}
          />
        )
      )}
    </ol>
  )
}

function MomentRow({
  observationId,
  versions,
  moment,
  isChosen,
  onChoose,
  restore,
}: {
  observationId: string
  versions: readonly BlockVersion[]
  moment: Moment
  isChosen: boolean
  onChoose: (key: string) => void
  restore: ReactNode
}) {
  const textId = useId()
  return (
    <li
      className={cn(
        "rounded-control",
        isChosen ? "bg-selection" : "hover:bg-muted"
      )}
    >
      <button
        type="button"
        aria-current={isChosen ? "true" : undefined}
        aria-describedby={textId}
        className="flex w-full items-start gap-2.5 rounded-control p-2 text-left text-13 outline-none focus-visible:ring-2 focus-visible:ring-ring"
        onClick={() => onChoose(moment.key)}
      >
        <AuthorMark mark={markOf(moment.author)} size={24} />
        <span className="flex min-w-0 flex-1 flex-col gap-0.5">
          <span className="flex items-baseline justify-between gap-2">
            <span className="min-w-0 truncate font-medium">
              {whoText(moment)}
            </span>
            <time
              dateTime={moment.at}
              className="flex-none text-xs text-muted-foreground tabular-nums"
            >
              {clockTime(moment.at)}
            </time>
          </span>
          <span id={textId} className="flex flex-col text-muted-foreground">
            {changeTexts(observationId, versions, moment).map(
              ({ version, text }) => (
                <span key={version.block_id} className="wrap-anywhere">
                  {text}
                </span>
              )
            )}
            {moment.suggestedBy === null ? null : (
              <span>Suggested by {moment.suggestedBy.label}</span>
            )}
          </span>
        </span>
      </button>
      {isChosen ? restore : null}
    </li>
  )
}

function RestoreButtons({
  observation,
  versions,
  moment,
  isNow,
  updatedAt,
  onRestored,
}: {
  observation: Observation
  versions: readonly BlockVersion[]
  moment: Moment
  isNow: boolean
  updatedAt: string
  onRestored: () => void
}) {
  const restorePage = useRestorePage(observation.id)
  const restoreBlock = useRestoreBlock(observation.id)
  const isPending = restorePage.isPending || restoreBlock.isPending
  const answers = (done: string) => ({
    onSuccess: () => {
      toast.success(done)
      onRestored()
    },
    onError: (error: unknown) => toast.error(restoreProblemText(error)),
  })
  const latestOf = (id: string) =>
    versions.find((version) => version.block_id === id)
  const onPageOf = (id: string) =>
    observation.blocks?.find((block) => block.id === id)
  const returnable = moment.versions.filter((version) =>
    canReturnTo(version, onPageOf(version.block_id), latestOf(version.block_id))
  )
  if (isNow && returnable.length === 0) {
    return (
      <p className="px-2 pb-2 pl-[42px] text-xs text-muted-foreground">
        This is the page now
      </p>
    )
  }
  return (
    <div className="flex flex-col items-start gap-1.5 px-2 pb-2 pl-[42px]">
      {isNow ? null : (
        <Button
          size="sm"
          focusableWhenDisabled
          disabled={isPending}
          aria-busy={restorePage.isPending}
          onClick={() =>
            restorePage.mutate(
              { at: moment.at, updated_at: updatedAt },
              answers(
                `Page restored: ${dayLabel(moment.at, Date.now())}, ${clockTime(moment.at)}`
              )
            )
          }
        >
          Restore the page to this time
        </Button>
      )}
      {returnable.map((version) => {
        const [change] = changeTexts(observation.id, versions, {
          ...moment,
          versions: [version],
        })
        const text = change?.text ?? ""
        const current =
          onPageOf(version.block_id)?.version ??
          latestOf(version.block_id)?.version
        return current === undefined ? null : (
          <Button
            key={version.block_id}
            variant="outline"
            size="sm"
            focusableWhenDisabled
            disabled={isPending}
            className="max-w-full"
            aria-label={`Restore this block: ${text}`}
            onClick={() =>
              restoreBlock.mutate(
                { target: version, current },
                answers("The block is back to this version")
              )
            }
          >
            <span className="truncate">
              {moment.versions.length === 1
                ? "Restore this block"
                : `Restore this block: ${text}`}
            </span>
          </Button>
        )
      })}
    </div>
  )
}
