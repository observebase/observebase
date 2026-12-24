import { useRef, useState } from "react"
import { useQuery } from "@tanstack/react-query"
import { Link } from "@tanstack/react-router"
import {
  CirclePlayIcon,
  CirclePauseIcon,
  EllipsisIcon,
  PencilIcon,
  Trash2Icon,
  UsersIcon,
} from "lucide-react"
import { toast } from "sonner"

import { ApiError, loadProblemText, problemText } from "@/api/errors"
import { DataGrid, type DataGridColumn } from "@/components/data-grid/data-grid"
import { LoadProblem } from "@/components/load-problem"
import { PageHeader } from "@/components/page-header"
import { Pager } from "@/components/pager"
import { RelativeTime } from "@/components/relative-time"
import { StatusLabel, type StatusTone } from "@/components/status-label"
import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLinkItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu"
import { Skeleton } from "@/components/ui/skeleton"
import { couldNotLoad } from "@/lib/copy"
import { useDocumentTitle } from "@/lib/document-title"
import { defaultPageSize, offsetPageState, searchPageSize } from "@/lib/paging"

import type { ManageListSearch } from "./manage-search"
import {
  useUpdateWorkspace,
  workspaceProblems,
  workspacesPageQuery,
  type Workspace,
} from "./manage-queries"
import {
  CreateWorkspaceButton,
  WorkspaceChangeDialog,
  type PendingChange,
  type WorkspaceChange,
} from "./workspace-dialogs"
import { WorkspaceMark } from "@/workspaces/workspace-mark"

const stateLabels: Record<
  Workspace["state"],
  { tone: StatusTone; label: string }
> = {
  active: { tone: "ok", label: "Active" },
  suspended: { tone: "warning", label: "Suspended" },
  deleting: { tone: "critical", label: "Deleting" },
}

export function WorkspaceState({ state }: { state: Workspace["state"] }) {
  const { tone, label } = stateLabels[state]
  return <StatusLabel tone={tone}>{label}</StatusLabel>
}

export function isRefused(error: unknown): boolean {
  return (
    error instanceof ApiError && (error.status === 403 || error.status === 404)
  )
}

function servesOneWorkspace(error: unknown): boolean {
  return error instanceof ApiError && error.status === 404
}

export function OnlyInstallSuperusers({
  single = false,
}: {
  single?: boolean
}) {
  return (
    <div className="flex flex-col items-center gap-2 py-24 text-center">
      <h1 className="text-xl font-semibold">
        {single
          ? "This server runs one workspace"
          : "Only Superusers manage workspaces"}
      </h1>
    </div>
  )
}

function RowMenu({
  workspace,
  from,
  onChange,
}: {
  workspace: Workspace
  from: string | undefined
  onChange: (kind: WorkspaceChange, trigger: HTMLButtonElement | null) => void
}) {
  const trigger = useRef<HTMLButtonElement>(null)
  const update = useUpdateWorkspace()
  const allowed = new Set(workspace.allowed_actions)
  if (allowed.size === 0) return null

  function resume() {
    update.mutate(
      { id: workspace.id, state: "active" },
      {
        onSuccess: () => toast.success(`Resumed ${workspace.name}`),
        onError: (error) => toast.error(problemText(error, workspaceProblems)),
      }
    )
  }

  return (
    <DropdownMenu>
      <DropdownMenuTrigger
        render={
          <Button
            ref={trigger}
            size="icon-sm"
            className="narrow:size-11"
            aria-label={`More for ${workspace.name}`}
          />
        }
      >
        <EllipsisIcon aria-hidden="true" />
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" className="w-44">
        <DropdownMenuLinkItem
          render={
            <Link
              to="/workspaces/$workspaceId"
              params={{ workspaceId: workspace.id }}
              search={from === undefined ? {} : { from }}
            />
          }
        >
          <UsersIcon aria-hidden="true" />
          Members
        </DropdownMenuLinkItem>
        {allowed.has("rename") ? (
          <DropdownMenuItem onClick={() => onChange("rename", trigger.current)}>
            <PencilIcon aria-hidden="true" />
            Rename
          </DropdownMenuItem>
        ) : null}
        {allowed.has("resume") ? (
          <DropdownMenuItem onClick={resume}>
            <CirclePlayIcon aria-hidden="true" />
            Resume
          </DropdownMenuItem>
        ) : null}
        {allowed.has("suspend") ? (
          <DropdownMenuItem
            onClick={() => onChange("suspend", trigger.current)}
          >
            <CirclePauseIcon aria-hidden="true" />
            Suspend
          </DropdownMenuItem>
        ) : null}
        {allowed.has("delete") ? (
          <>
            <DropdownMenuSeparator />
            <DropdownMenuItem
              variant="destructive"
              onClick={() => onChange("delete", trigger.current)}
            >
              <Trash2Icon aria-hidden="true" />
              Delete
            </DropdownMenuItem>
          </>
        ) : null}
      </DropdownMenuContent>
    </DropdownMenu>
  )
}

function workspaceColumns(
  from: string | undefined,
  onChange: (
    workspace: Workspace,
    kind: WorkspaceChange,
    trigger: HTMLButtonElement | null
  ) => void
): DataGridColumn<Workspace>[] {
  return [
    {
      id: "workspace",
      header: "Workspace",
      minWidth: 220,
      flex: 2,
      autoHeight: true,
      cell: (workspace) => (
        <span className="flex min-w-0 items-center gap-2.5 py-2">
          <WorkspaceMark name={workspace.name} size="md" />
          <span className="flex min-w-0 flex-col leading-[1.3]">
            <span className="font-medium wrap-anywhere">{workspace.name}</span>
            <span className="text-xs text-muted-foreground">
              /w/{workspace.slug}
            </span>
          </span>
          {workspace.first ? <Badge>First workspace</Badge> : null}
        </span>
      ),
    },
    {
      id: "members",
      header: "Members",
      width: 104,
      cell: (workspace) => workspace.member_count,
    },
    {
      id: "state",
      header: "State",
      minWidth: 130,
      cell: (workspace) => <WorkspaceState state={workspace.state} />,
    },
    {
      id: "created",
      header: "Created",
      minWidth: 120,
      cell: (workspace) => (
        <span className="text-muted-foreground">
          <RelativeTime iso={workspace.created_at} />
        </span>
      ),
    },
    {
      id: "actions",
      header: "Actions",
      action: true,
      align: "right",
      width: 72,
      cell: (workspace) => (
        <RowMenu
          workspace={workspace}
          from={from}
          onChange={(kind, trigger) => onChange(workspace, kind, trigger)}
        />
      ),
    },
  ]
}

function workspaceId(workspace: Workspace): string {
  return workspace.id
}

export function ManageWorkspacesPage({ search }: { search: ManageListSearch }) {
  useDocumentTitle("Manage workspaces - Observebase")
  const { from } = search
  const page = search.page ?? 1
  const size = search.page_size ?? defaultPageSize
  const query = useQuery(workspacesPageQuery(page, size))
  const [change, setChange] = useState<PendingChange | null>(null)

  if (query.isPending) {
    return (
      <div className="flex flex-col gap-3" aria-busy="true">
        {[0, 1, 2].map((index) => (
          <Skeleton key={index} className="h-10 w-full" />
        ))}
      </div>
    )
  }
  if (isRefused(query.error)) {
    return <OnlyInstallSuperusers single={servesOneWorkspace(query.error)} />
  }
  if (query.data === undefined) {
    return (
      <LoadProblem
        title={couldNotLoad("workspaces")}
        detail={loadProblemText(query.error)}
        retrying={query.isFetching}
        onRetry={() => void query.refetch()}
      />
    )
  }

  return (
    <>
      <PageHeader title="Workspaces" actions={<CreateWorkspaceButton />} />
      <DataGrid
        label="Workspaces"
        rows={query.data.workspaces}
        columns={workspaceColumns(from, (workspace, kind, trigger) => {
          setChange({ kind, workspace, trigger })
        })}
        rowId={workspaceId}
        pager={
          <Pager
            state={offsetPageState({
              page,
              pageSize: size,
              total: query.data.total_count,
            })}
            noun="workspaces"
            qualifier=""
            busy={query.isFetching}
            navigation={{
              kind: "links",
              search: (nextPage, nextSize) => ({
                ...(from === undefined ? {} : { from }),
                ...(nextPage > 1 ? { page: nextPage } : {}),
                ...(searchPageSize(nextSize) === undefined
                  ? {}
                  : { page_size: nextSize }),
              }),
            }}
          />
        }
      />
      <WorkspaceChangeDialog change={change} onClose={() => setChange(null)} />
    </>
  )
}
