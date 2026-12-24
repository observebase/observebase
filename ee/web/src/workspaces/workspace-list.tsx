import { CheckIcon, SettingsIcon } from "lucide-react"

import {
  DropdownMenuGroup,
  DropdownMenuLabel,
  DropdownMenuLinkItem,
  DropdownMenuSeparator,
} from "@/components/ui/dropdown-menu"
import { StatusLabel } from "@/components/status-label"
import { roleLabels } from "@/lib/roles"
import { railFlyoutLabelClass } from "@/shell/rail-flyout"

import { workspaceHome, type MemberWorkspace } from "@/workspaces/queries"
import { WorkspaceMark } from "@/workspaces/workspace-mark"

const rowClass =
  "flex min-h-11 items-center gap-2.5 rounded-control px-2 py-1 text-foreground no-underline outline-none data-[highlighted]:bg-muted narrow:min-h-12"

export function WorkspaceList({
  workspaces,
  currentSlug,
  manage,
}: {
  workspaces: readonly MemberWorkspace[]
  currentSlug: string | null
  manage: boolean
}) {
  return (
    <>
      <DropdownMenuGroup>
        <DropdownMenuLabel className={railFlyoutLabelClass}>
          Workspaces
        </DropdownMenuLabel>
        {workspaces.map((workspace) => {
          const current = workspace.slug === currentSlug
          return (
            <DropdownMenuLinkItem
              key={workspace.slug}
              href={workspaceHome(workspace.slug)}
              aria-current={current ? "true" : undefined}
              className={rowClass}
            >
              <WorkspaceMark name={workspace.name} />
              <span className="flex min-w-0 flex-1 flex-col leading-[1.3]">
                <span className="truncate text-sm font-medium">
                  {workspace.name}
                </span>
                <span className="text-xs text-muted-foreground">
                  {roleLabels[workspace.role]}
                </span>
              </span>
              {workspace.state === "suspended" ? (
                <span className="text-xs">
                  <StatusLabel tone="warning">Suspended</StatusLabel>
                </span>
              ) : null}
              {current ? (
                <CheckIcon
                  aria-hidden="true"
                  className="size-4 flex-none text-primary"
                  strokeWidth={1.8}
                />
              ) : null}
            </DropdownMenuLinkItem>
          )
        })}
      </DropdownMenuGroup>
      {manage ? (
        <>
          <DropdownMenuSeparator />
          <DropdownMenuLinkItem
            href={
              currentSlug === null
                ? "/workspaces"
                : `/workspaces?from=${currentSlug}`
            }
            className="h-8 gap-2.5 px-2 text-foreground no-underline narrow:h-11"
          >
            <SettingsIcon
              aria-hidden="true"
              className="size-4 flex-none text-muted-foreground"
              strokeWidth={1.8}
            />
            Manage workspaces
          </DropdownMenuLinkItem>
        </>
      ) : null}
    </>
  )
}
