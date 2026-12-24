import { useQuery } from "@tanstack/react-query"

import type { components } from "@/api/schema.gen"
import { Button } from "@/components/ui/button"
import { useDocumentTitle } from "@/lib/document-title"
import { roleLabels } from "@/lib/roles"
import { base, slugOf } from "@/lib/workspace-base"
import {
  myWorkspacesQuery,
  workspaceHome,
  type MemberWorkspace,
} from "@/workspaces/queries"
import { WorkspaceMark } from "@/workspaces/workspace-mark"

import { OutsideWorkspacePage } from "./outside-workspace"
import { useSignOut } from "./use-sign-out"

type InstallSuperuserContact = components["schemas"]["InstallSuperuserContact"]

function SuspendedWorkspacePage({
  workspace,
  others,
  ask,
}: {
  workspace: MemberWorkspace
  others: readonly MemberWorkspace[]
  ask: readonly InstallSuperuserContact[]
}) {
  const title = `${workspace.name} is suspended`
  useDocumentTitle(`${title} - Observebase`)
  const { signOut, pending } = useSignOut()
  return (
    <main className="flex flex-1 flex-col items-center justify-center gap-4 p-6 text-center">
      <h1 className="text-2xl font-semibold wrap-anywhere">{title}</h1>
      {ask.length > 0 ? (
        <ul aria-label="Superusers who can resume it" className="text-sm">
          {ask.map((admin) => (
            <li key={admin.email}>
              {admin.name}{" "}
              <a href={`mailto:${admin.email}`} className="underline">
                {admin.email}
              </a>
            </li>
          ))}
        </ul>
      ) : null}
      {others.length > 0 ? (
        <nav
          aria-label="Your other workspaces"
          className="flex w-full max-w-xs flex-col gap-1 text-left"
        >
          <span className="px-2 text-xs text-muted-foreground">
            Your other workspaces
          </span>
          <ul className="flex flex-col gap-1">
            {others.map((other) => (
              <li key={other.slug}>
                <a
                  href={workspaceHome(other.slug)}
                  className="flex min-h-11 items-center gap-2.5 rounded-control border px-2 py-1 text-foreground no-underline outline-none hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring narrow:min-h-12"
                >
                  <WorkspaceMark name={other.name} />
                  <span className="flex min-w-0 flex-1 flex-col leading-[1.3]">
                    <span className="truncate text-sm font-medium">
                      {other.name}
                    </span>
                    <span className="text-xs text-muted-foreground">
                      {roleLabels[other.role]}
                    </span>
                  </span>
                </a>
              </li>
            ))}
          </ul>
        </nav>
      ) : (
        <Button
          variant="outline"
          disabled={pending}
          onClick={() => void signOut()}
        >
          Sign out
        </Button>
      )}
    </main>
  )
}

export function WorkspaceUnavailablePage({
  workspaceBase = base,
}: {
  workspaceBase?: string
}) {
  const slug = slugOf(workspaceBase)
  const mine = useQuery(myWorkspacesQuery())
  if (mine.isPending) return null
  const workspaces = mine.data?.workspaces ?? []
  const active = workspaces.filter((workspace) => workspace.state === "active")
  const suspended = workspaces.find(
    (workspace) =>
      workspace.state === "suspended" &&
      (slug === null ? active.length === 0 : workspace.slug === slug)
  )
  if (mine.data === undefined || suspended === undefined) {
    return <OutsideWorkspacePage workspaceBase={workspaceBase} />
  }
  return (
    <SuspendedWorkspacePage
      workspace={suspended}
      others={active}
      ask={mine.data.ask}
    />
  )
}
