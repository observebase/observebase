import { useRouteContext } from "@tanstack/react-router"
import { ChevronsUpDownIcon } from "lucide-react"

import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu"
import { RailFlyout } from "@/shell/rail-flyout"
import { useWorkspaces } from "@/workspaces/use-workspaces"
import { WorkspaceMark } from "@/workspaces/workspace-mark"
import { WorkspaceName } from "@/workspaces/workspace-name"

import { WorkspaceList } from "./workspace-list"

function useManagesInstall(): boolean {
  const { principal } = useRouteContext({ from: "/_authed" })
  return principal.manages_install === true
}

export function WorkspaceSwitcher() {
  const { multi, current, all } = useWorkspaces()
  const manage = useManagesInstall()
  if (!multi) return <WorkspaceName />
  const name = current?.name ?? "Workspaces"
  return (
    <DropdownMenu modal={false}>
      <DropdownMenuTrigger
        render={
          <button
            type="button"
            aria-label={`Workspace: ${name}`}
            className="flex h-9 w-full min-w-0 items-center gap-2.5 rounded-control border border-transparent px-2 text-left text-sm font-medium outline-none hover:bg-nav-active focus-visible:ring-2 focus-visible:ring-ring aria-expanded:border-border aria-expanded:bg-nav-active narrow:h-11"
          />
        }
      >
        {current ? <WorkspaceMark name={current.name} /> : null}
        <span className="min-w-0 flex-1 truncate">{name}</span>
        <ChevronsUpDownIcon
          aria-hidden="true"
          className="size-4 flex-none text-muted-foreground"
          strokeWidth={1.8}
        />
      </DropdownMenuTrigger>
      <DropdownMenuContent
        side="bottom"
        align="start"
        aria-label="Workspaces"
        className="w-[272px]"
      >
        <WorkspaceList
          workspaces={all}
          currentSlug={current?.slug ?? null}
          manage={manage}
        />
      </DropdownMenuContent>
    </DropdownMenu>
  )
}

export function RailWorkspaceSwitcher() {
  const { multi, current, all } = useWorkspaces()
  const manage = useManagesInstall()
  if (!multi || current === undefined) return null
  return (
    <RailFlyout
      label={`Workspace: ${current.name}`}
      menuLabel="Workspaces"
      icon={<WorkspaceMark name={current.name} />}
      active={false}
    >
      <WorkspaceList
        workspaces={all}
        currentSlug={current.slug}
        manage={manage}
      />
    </RailFlyout>
  )
}
