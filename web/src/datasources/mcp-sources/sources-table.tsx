import { useMemo, useRef, useState, type Ref, type RefObject } from "react"
import { useQuery } from "@tanstack/react-query"
import { ChevronRightIcon, LoaderCircleIcon, PlusIcon } from "lucide-react"
import { toast } from "sonner"

import { ButtonPager } from "@/components/button-pager"
import { DataGrid, type DataGridColumn } from "@/components/data-grid/data-grid"
import { EmptyState } from "@/components/empty-state"
import { LoadProblem } from "@/components/load-problem"
import { StatusLabel } from "@/components/status-label"
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog"
import { Button } from "@/components/ui/button"
import { Skeleton } from "@/components/ui/skeleton"
import { useButtonPaging } from "@/components/use-button-paging"
import { couldNotLoad } from "@/lib/copy"
import { cn } from "@/lib/utils"

import type { DatasourceType } from "../draft"
import { audienceLabels, contextProblemText, sourceStatus } from "./problems"
import {
  mcpSourcesPageQuery,
  useDeleteMCPSource,
  useDiscoverMCPSource,
  type MCPSource,
} from "./queries"
import { SourcePanel, type SourcePanelMode } from "./source-panel"
import { ToolsList } from "./tools-list"

function sourceId(source: MCPSource): string {
  return source.uid
}

type Props = {
  headingRef?: Ref<HTMLHeadingElement>
  adding: boolean
  addTrigger: RefObject<HTMLElement | null>
  onAdd: (from: HTMLElement) => void
  onAddClose: () => void
  onPickNative: (type: DatasourceType) => void
}

export function McpSourcesSection({
  headingRef,
  adding,
  addTrigger,
  onAdd,
  onAddClose,
  onPickNative,
}: Props) {
  const paging = useButtonPaging()
  const query = useQuery(mcpSourcesPageQuery(paging.page, paging.pageSize))
  const editTrigger = useRef<HTMLElement | null>(null)
  const [panel, setPanel] = useState<SourcePanelMode | null>(null)
  const [openUids, setOpenUids] = useState<readonly string[]>([])
  const [deleting, setDeleting] = useState<MCPSource | null>(null)
  const remove = useDeleteMCPSource()
  const openDetail = useMemo(() => new Set(openUids), [openUids])

  function setOpen(uid: string, open: boolean) {
    setOpenUids((current) =>
      open
        ? current.includes(uid)
          ? current
          : [...current, uid]
        : current.filter((id) => id !== uid)
    )
  }

  function confirmDelete() {
    if (deleting === null) return
    remove.mutateAsync(deleting.uid).then(
      () => {
        toast.success(`Removed ${deleting.name}`)
        setOpen(deleting.uid, false)
        setDeleting(null)
      },
      () => {}
    )
  }

  const columns: DataGridColumn<MCPSource>[] = [
    {
      id: "name",
      header: "Name",
      minWidth: 200,
      flex: 2,
      autoHeight: true,
      cell: (source) => (
        <SourceName
          source={source}
          open={openDetail.has(source.uid)}
          onToggle={() => setOpen(source.uid, !openDetail.has(source.uid))}
        />
      ),
    },
    {
      id: "url",
      header: "URL",
      minWidth: 200,
      flex: 2,
      autoHeight: true,
      cell: (source) => (
        <div className="flex min-w-0 flex-col py-2">
          <span className="font-mono text-xs wrap-anywhere">{source.url}</span>
          {source.provisioned ? (
            <span className="text-xs text-muted-foreground">
              Set by the MCP sources file
            </span>
          ) : null}
          {source.private ? (
            <span className="text-xs text-muted-foreground">
              Private network address allowed
            </span>
          ) : null}
        </div>
      ),
    },
    {
      id: "audience",
      header: "Who can use it",
      minWidth: 120,
      autoHeight: true,
      cell: (source) => (
        <div className="flex flex-col py-2">
          <span>{audienceLabels[source.audience]}</span>
          {source.secret_set ? (
            <span className="text-xs text-muted-foreground">Secret stored</span>
          ) : null}
        </div>
      ),
    },
    {
      id: "health",
      header: "Health",
      minWidth: 170,
      autoHeight: true,
      cell: (source) => {
        const status = sourceStatus(source)
        return (
          <div className="flex flex-col gap-0.5 py-2">
            <div className="flex">
              <StatusLabel tone={status.tone}>{status.label}</StatusLabel>
            </div>
            {source.state === "unreachable" ? (
              <span className="pl-[19px] text-xs text-muted-foreground">
                {status.detail}
              </span>
            ) : null}
          </div>
        )
      },
    },
    {
      id: "approved",
      header: "Approved",
      minWidth: 90,
      cell: (source) => (
        <span className="text-muted-foreground">{source.tools.approved}</span>
      ),
    },
    {
      id: "actions",
      header: "Actions",
      action: true,
      align: "right",
      minWidth: 230,
      flex: 1,
      autoHeight: true,
      cell: (source) => (
        <div className="flex flex-wrap justify-end gap-1.5 py-1.5">
          <DiscoverButton
            source={source}
            onFound={() => setOpen(source.uid, true)}
          />
          <Button
            size="xs"
            variant="outline"
            disabled={source.provisioned}
            aria-label={`Edit ${source.name}`}
            onClick={(event) => {
              editTrigger.current = event.currentTarget
              setPanel({ kind: "edit", source })
            }}
          >
            Edit
          </Button>
          <Button
            size="xs"
            variant="outline"
            disabled={source.provisioned}
            aria-label={`Remove ${source.name}`}
            onClick={() => setDeleting(source)}
          >
            Remove
          </Button>
        </div>
      ),
    },
  ]

  return (
    <section aria-labelledby="mcp-sources-heading" id="mcp-sources">
      <div className="mb-3">
        <h2
          id="mcp-sources-heading"
          ref={headingRef}
          tabIndex={-1}
          className="scroll-mt-4 text-base font-semibold outline-none"
        >
          MCP sources
        </h2>
      </div>
      {query.isError && query.data === undefined ? (
        <LoadProblem
          title={couldNotLoad("the MCP sources")}
          detail={contextProblemText(query.error)}
          retrying={query.isFetching}
          onRetry={() => void query.refetch()}
        />
      ) : query.data === undefined ? (
        <div className="flex flex-col gap-3" aria-busy="true">
          {[0, 1].map((index) => (
            <Skeleton key={index} className="h-5 w-full" />
          ))}
        </div>
      ) : query.data.total_count === 0 ? (
        <EmptyState
          title="No MCP sources yet"
          framed
          action={
            <Button
              variant="outline"
              size="sm"
              onClick={(event) => onAdd(event.currentTarget)}
            >
              <PlusIcon aria-hidden="true" />
              Add MCP source
            </Button>
          }
        />
      ) : (
        <DataGrid
          label="MCP sources"
          rows={query.data.mcp_sources}
          columns={columns}
          pager={
            <ButtonPager
              paging={paging}
              total={query.data.total_count}
              noun="MCP sources"
              busy={query.isFetching}
            />
          }
          rowId={sourceId}
          rowAttributes={(source) => ({ "data-uid": source.uid })}
          highlightedRowId={panel?.kind === "edit" ? panel.source.uid : null}
          detail={{
            open: openDetail,
            render: (source) => (
              <div id={`mcp-tools-${source.uid}`}>
                <ToolsList uid={source.uid} />
              </div>
            ),
          }}
        />
      )}
      {adding ? (
        <SourcePanel
          mode={{ kind: "add" }}
          onClose={onAddClose}
          trigger={addTrigger}
          onAdded={(uid) => setOpen(uid, true)}
          onPickNative={onPickNative}
        />
      ) : null}
      {panel === null ? null : (
        <SourcePanel
          mode={panel}
          onClose={() => setPanel(null)}
          trigger={editTrigger}
        />
      )}
      <AlertDialog
        open={deleting !== null}
        onOpenChange={(open) => {
          if (open || remove.isPending) return
          setDeleting(null)
          remove.reset()
        }}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>Remove {deleting?.name}?</AlertDialogTitle>
          </AlertDialogHeader>
          {remove.isError ? (
            <p role="alert" className="text-13 text-destructive">
              {contextProblemText(remove.error)}
            </p>
          ) : null}
          <AlertDialogFooter>
            <AlertDialogCancel disabled={remove.isPending}>
              Cancel
            </AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              disabled={remove.isPending}
              onClick={(event) => {
                event.preventDefault()
                confirmDelete()
              }}
            >
              Remove source
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </section>
  )
}

function SourceName({
  source,
  open,
  onToggle,
}: {
  source: MCPSource
  open: boolean
  onToggle: () => void
}) {
  return (
    <button
      type="button"
      aria-expanded={open}
      aria-controls={`mcp-tools-${source.uid}`}
      aria-label={`Tools of ${source.name}`}
      onClick={onToggle}
      className="flex size-full min-w-0 cursor-pointer items-start gap-1.5 rounded-control py-1.5 text-left outline-none focus-visible:ring-2 focus-visible:ring-ring"
    >
      <span className="flex size-6 shrink-0 items-center justify-center text-muted-foreground">
        <ChevronRightIcon
          aria-hidden="true"
          className={cn(
            "size-4 motion-safe:transition-transform",
            open && "rotate-90"
          )}
        />
      </span>
      <span className="flex min-w-0 flex-col">
        <span className="min-w-0 font-medium wrap-break-word">
          {source.name}
        </span>
        <span className="font-mono text-xs font-normal wrap-anywhere text-muted-foreground">
          {source.uid}
        </span>
        {source.description === null ? null : (
          <span className="mt-0.5 text-13 font-normal wrap-anywhere">
            {source.description}
          </span>
        )}
      </span>
    </button>
  )
}

function DiscoverButton({
  source,
  onFound,
}: {
  source: MCPSource
  onFound: () => void
}) {
  const discover = useDiscoverMCPSource()

  function run() {
    discover.mutate(source.uid, {
      onSuccess: ({ source: found, tally }) => {
        if (found.failure !== null) {
          toast.error(`${source.name}: ${sourceStatus(found).detail}`)
          return
        }
        onFound()
        const changed =
          tally.changed > 0 ? `, ${tally.changed} changed and stopped` : ""
        toast.success(
          `${source.name}: found ${tally.found} ${tally.found === 1 ? "tool" : "tools"}, ${tally.new} new${changed}`
        )
      },
      onError: (error) => toast.error(contextProblemText(error)),
    })
  }

  return (
    <Button
      size="xs"
      variant="outline"
      disabled={discover.isPending}
      aria-busy={discover.isPending}
      aria-label={`Discover the tools of ${source.name}`}
      onClick={run}
    >
      {discover.isPending ? (
        <LoaderCircleIcon
          aria-hidden="true"
          className="motion-safe:animate-spin"
        />
      ) : null}
      Discover
    </Button>
  )
}
