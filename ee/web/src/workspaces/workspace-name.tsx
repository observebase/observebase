import { useWorkspaces } from "@/workspaces/use-workspaces"
import { WorkspaceMark } from "@/workspaces/workspace-mark"

export function WorkspaceName() {
  const { isPending, current } = useWorkspaces()
  if (isPending) return <div aria-hidden="true" className="h-9 narrow:h-11" />
  if (current === undefined) return null
  return (
    <div
      role="group"
      aria-label={`Workspace: ${current.name}`}
      className="flex h-9 min-w-0 items-center gap-2.5 px-2 text-sm font-medium narrow:h-11"
    >
      <WorkspaceMark name={current.name} />
      <span className="min-w-0 flex-1 truncate">{current.name}</span>
    </div>
  )
}
