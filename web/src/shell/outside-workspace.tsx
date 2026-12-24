import { useQuery } from "@tanstack/react-query"

import { installApi } from "@/api/client"
import { unwrap } from "@/api/errors"
import { myWorkspaceKeys } from "@/api/keys"
import { Button, buttonVariants } from "@/components/ui/button"
import { useDocumentTitle } from "@/lib/document-title"
import { cn } from "@/lib/utils"
import { base } from "@/lib/workspace-base"

import { useSignOut } from "./use-sign-out"

export class OutsideWorkspace extends Error {
  constructor() {
    super("signed in outside this workspace")
    this.name = "OutsideWorkspace"
  }
}

export function OutsideWorkspacePage({
  workspaceBase = base,
}: {
  workspaceBase?: string
}) {
  const named = workspaceBase !== ""
  const title = named
    ? "Workspace not found"
    : "You are not a member of any workspace"
  useDocumentTitle(`${title} - Observebase`)
  const { signOut, pending } = useSignOut()
  const ask = useQuery({
    queryKey: myWorkspaceKeys.list(),
    queryFn: ({ signal }) =>
      installApi.GET("/me/workspaces", { signal }).then(unwrap),
    enabled: !named,
    select: (mine) => mine.ask,
  }).data
  return (
    <main className="flex flex-1 flex-col items-center justify-center gap-4 p-6 text-center">
      <h1 className="text-2xl font-semibold">{title}</h1>
      <p className="max-w-md text-sm text-muted-foreground">
        {named
          ? "This workspace does not exist, or you are not a member of it."
          : "Ask an Admin to invite you to a workspace, then sign in again."}
      </p>
      {ask !== undefined && ask.length > 0 ? (
        <ul aria-label="Admins who can invite you" className="text-sm">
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
      <div className="flex flex-wrap justify-center gap-2">
        {named ? (
          <a href="/" className={cn(buttonVariants({ variant: "outline" }))}>
            Go to your workspace
          </a>
        ) : null}
        <Button
          variant="outline"
          disabled={pending}
          onClick={() => void signOut()}
        >
          Sign out
        </Button>
      </div>
    </main>
  )
}
