import { useRef, useState, type RefObject } from "react"
import { useQuery } from "@tanstack/react-query"
import { EllipsisIcon, RotateCcwIcon } from "lucide-react"
import { toast } from "sonner"

import { loadProblemText, problemText } from "@/api/errors"
import { AuthorMark } from "@/components/author-mark"
import { DataGrid, type DataGridColumn } from "@/components/data-grid/data-grid"
import { EmptyState } from "@/components/empty-state"
import { FilterToolbar } from "@/components/filter-toolbar"
import { LoadProblem } from "@/components/load-problem"
import { Pager } from "@/components/pager"
import { RelativeTime } from "@/components/relative-time"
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
import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu"
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select"
import { Skeleton } from "@/components/ui/skeleton"
import { actorText, markOf } from "@/lib/author"
import { couldNotLoad } from "@/lib/copy"
import { offsetPageState, pagingOf, pagingSearch } from "@/lib/paging"
import { folderLabel } from "@/saved-searches/folder-label"

import {
  trashPageQuery,
  trashProblems,
  usePurgeTrashItem,
  useRestoreTrashItem,
} from "./queries"
import {
  emptyTrashTitle,
  purgeDescription,
  restoreTarget,
  trashItemTitle,
  trashKinds,
  trashKindsText,
  trashKindText,
  type TrashItem,
  type TrashSearch,
} from "./trash-items"

type Props = {
  search: TrashSearch
  onSearch: (next: TrashSearch) => void
}

const all = "all"

export function TrashList({ search, onSearch }: Props) {
  const { page, pageSize } = pagingOf(search)
  const query = useQuery(trashPageQuery(search.kind, page, pageSize))
  return (
    <>
      <FilterToolbar label="Trash filters">
        <KindSelect
          value={search.kind}
          onChange={(kind) => onSearch({ page_size: search.page_size, kind })}
        />
      </FilterToolbar>
      {query.data === undefined ? (
        query.isError ? (
          <LoadProblem
            title={couldNotLoad("the trash")}
            detail={loadProblemText(query.error)}
            retrying={query.isFetching}
            onRetry={() => void query.refetch()}
          />
        ) : (
          <Skeleton aria-busy="true" className="h-28 rounded-card" />
        )
      ) : query.data.total_count === 0 ? (
        <EmptyState framed title={emptyTrashTitle(search.kind)}>
          When you delete a dashboard, an observation or an RCA revision, it
          waits here until the server deletes it for good, so you can restore
          it.
        </EmptyState>
      ) : (
        <DataGrid
          label="Trash"
          rows={query.data.items}
          columns={columns}
          rowId={trashRowId}
          pager={
            <Pager
              state={offsetPageState({
                page,
                pageSize,
                total: query.data.total_count,
              })}
              noun="items"
              qualifier=""
              busy={query.isFetching}
              navigation={{
                kind: "links",
                search: (nextPage, nextSize) => ({
                  ...search,
                  ...pagingSearch(nextPage, nextSize),
                }),
              }}
            />
          }
        />
      )}
    </>
  )
}

function trashRowId(item: TrashItem): string {
  return `${item.kind}:${item.id}`
}

const columns: DataGridColumn<TrashItem>[] = [
  {
    id: "title",
    header: "Title",
    minWidth: 220,
    flex: 2,
    cell: (item) => (
      <span className="flex min-w-0 items-center gap-2">
        <span className="truncate font-medium">{trashItemTitle(item)}</span>
        <Badge>{trashKindText[item.kind]}</Badge>
      </span>
    ),
  },
  {
    id: "folder",
    header: "Folder",
    minWidth: 140,
    flex: 1,
    cell: (item) => (
      <span className="truncate">{folderLabel(item.folder)}</span>
    ),
  },
  {
    id: "deleted-by",
    header: "Deleted by",
    width: 180,
    cell: (item) => (
      <span className="inline-flex min-w-0 items-center gap-1.5">
        <AuthorMark mark={markOf(item.deleted_by)} size={20} />
        <span className="truncate">{actorText(item.deleted_by)}</span>
      </span>
    ),
  },
  {
    id: "deleted-at",
    header: "Deleted",
    width: 120,
    cell: (item) => <RelativeTime iso={item.deleted_at} />,
  },
  {
    id: "purge-at",
    header: "Deleted for good",
    width: 150,
    cell: (item) => <RelativeTime iso={item.purge_at} />,
  },
  {
    id: "actions",
    header: "Actions",
    action: true,
    align: "right",
    width: 140,
    cell: (item) => <RowActions item={item} />,
  },
]

function RowActions({ item }: { item: TrashItem }) {
  const restore = useRestoreTrashItem()
  const trigger = useRef<HTMLButtonElement>(null)
  const [purging, setPurging] = useState(false)
  const target = restoreTarget(item)
  const title = trashItemTitle(item)
  return (
    <span className="inline-flex items-center gap-0.5">
      {target === null ? null : (
        <Button
          variant="ghost"
          size="sm"
          disabled={restore.isPending}
          aria-label={`Restore ${title}`}
          onClick={() =>
            restore.mutate(target, {
              onSuccess: () => toast.success(`Restored ${title}`),
              onError: (error) =>
                toast.error(
                  `${title} could not be restored: ${problemText(error, trashProblems)}`
                ),
            })
          }
        >
          <RotateCcwIcon aria-hidden="true" />
          Restore
        </Button>
      )}
      <DropdownMenu>
        <DropdownMenuTrigger
          render={
            <Button
              ref={trigger}
              variant="ghost"
              size="icon-sm"
              aria-label={`More for ${title}`}
            />
          }
        >
          <EllipsisIcon aria-hidden="true" />
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end" className="min-w-max">
          <DropdownMenuItem
            variant="destructive"
            onClick={() => setPurging(true)}
          >
            Delete permanently
          </DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>
      <PurgeDialog
        item={item}
        open={purging}
        onOpenChange={setPurging}
        returnFocus={trigger}
      />
    </span>
  )
}

function PurgeDialog({
  item,
  open,
  onOpenChange,
  returnFocus,
}: {
  item: TrashItem
  open: boolean
  onOpenChange: (open: boolean) => void
  returnFocus: RefObject<HTMLButtonElement | null>
}) {
  const purge = usePurgeTrashItem()
  const [problem, setProblem] = useState<string | null>(null)
  const title = trashItemTitle(item)

  function changeOpen(next: boolean) {
    if (!next && purge.isPending) return
    onOpenChange(next)
    if (!next) {
      setProblem(null)
      purge.reset()
    }
  }

  function confirm() {
    setProblem(null)
    purge.mutateAsync(item).then(
      () => {
        toast.success(`Deleted ${title} for good`)
        onOpenChange(false)
      },
      (error: unknown) => setProblem(problemText(error, trashProblems))
    )
  }

  return (
    <AlertDialog open={open} onOpenChange={changeOpen}>
      <AlertDialogContent finalFocus={returnFocus}>
        <AlertDialogHeader>
          <AlertDialogTitle className="wrap-anywhere">
            Delete {title} permanently?
          </AlertDialogTitle>
          <AlertDialogDescription>
            {purgeDescription(item.kind)}
          </AlertDialogDescription>
        </AlertDialogHeader>
        {problem === null ? null : (
          <Alert variant="destructive">
            <AlertDescription>{problem}</AlertDescription>
          </Alert>
        )}
        <AlertDialogFooter>
          <AlertDialogCancel aria-disabled={purge.isPending}>
            Cancel
          </AlertDialogCancel>
          <AlertDialogAction
            variant="destructive"
            disabled={purge.isPending}
            focusableWhenDisabled
            aria-busy={purge.isPending}
            onClick={confirm}
          >
            Delete permanently
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  )
}

function KindSelect({
  value,
  onChange,
}: {
  value: TrashSearch["kind"]
  onChange: (next: TrashSearch["kind"]) => void
}) {
  const items = [
    { value: all, label: "Kind: all" },
    ...trashKinds.map((kind) => ({
      value: kind,
      label: `Kind: ${trashKindsText[kind]}`,
    })),
  ]
  return (
    <Select
      items={items}
      value={value ?? all}
      onValueChange={(next) => {
        if (next === null) return
        onChange(trashKinds.find((kind) => kind === next))
      }}
    >
      <SelectTrigger aria-label="Kind" className="w-auto min-w-36">
        <SelectValue />
      </SelectTrigger>
      <SelectContent alignItemWithTrigger={false} align="start">
        {items.map((item) => (
          <SelectItem key={item.value} value={item.value}>
            {item.label}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  )
}
