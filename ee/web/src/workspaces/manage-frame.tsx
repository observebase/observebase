import type { ReactNode } from "react"
import { useQuery } from "@tanstack/react-query"
import { ArrowLeftIcon } from "lucide-react"

import { Wordmark } from "@/components/brand/wordmark"

import { myWorkspacesQuery, workspaceHome } from "@/workspaces/queries"

function BackLink({ from }: { from: string | undefined }) {
  const came = useQuery({
    ...myWorkspacesQuery(),
    select: (mine) =>
      mine.workspaces.find(
        (workspace) => workspace.slug === from && workspace.state === "active"
      ),
  }).data
  return (
    <a
      href={came === undefined ? "/" : workspaceHome(came.slug)}
      className="inline-flex h-8 items-center gap-1.5 rounded-control px-2.5 text-13 text-foreground no-underline outline-none hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring narrow:h-11"
    >
      <ArrowLeftIcon aria-hidden="true" className="size-4" strokeWidth={1.8} />
      {came === undefined ? "Back to your workspace" : `Back to ${came.name}`}
    </a>
  )
}

export function ManageFrame({
  from,
  children,
}: {
  from: string | undefined
  children: ReactNode
}) {
  return (
    <div className="flex min-h-svh flex-col bg-background">
      <header className="flex h-14 flex-none items-center gap-3 border-b px-6 narrow:px-3">
        <a
          href="/"
          aria-label="Observebase home"
          className="flex h-8 items-center rounded-control no-underline outline-none focus-visible:ring-2 focus-visible:ring-ring"
        >
          <Wordmark size={17} />
        </a>
        <span aria-hidden="true" className="h-5 w-px bg-border narrow:hidden" />
        <span className="text-sm font-medium narrow:hidden">
          Manage workspaces
        </span>
        <span className="flex-1" />
        <BackLink from={from} />
      </header>
      <main className="mx-auto w-full max-w-[1104px] flex-1 px-6 pt-6 pb-8 narrow:px-3">
        {children}
      </main>
    </div>
  )
}
