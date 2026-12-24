import { useQuery } from "@tanstack/react-query"
import { ChevronRightIcon } from "lucide-react"

import { loadProblemText } from "@/api/errors"
import { instanceQuery } from "@/api/instance"
import { useServerOffers } from "@/api/me"
import { LoadProblem } from "@/components/load-problem"
import { Skeleton } from "@/components/ui/skeleton"
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs"
import { couldNotLoad } from "@/lib/copy"

import { CodeSnippet } from "./code-snippet"
import { claudeSnippet, cliSnippet, openCodeSnippet } from "./snippets"

export function ConnectClients({ open }: { open: boolean }) {
  const query = useQuery(instanceQuery())
  const offersMcp = useServerOffers().mcp_server

  return (
    <details open={open} className="group/disclosure mb-4 rounded-card border">
      <summary className="flex cursor-pointer list-none items-center gap-1.5 rounded-card px-4 py-3 outline-none focus-visible:ring-2 focus-visible:ring-ring [&::-webkit-details-marker]:hidden">
        <ChevronRightIcon
          aria-hidden="true"
          className="size-4 flex-none text-muted-foreground group-open/disclosure:rotate-90 motion-safe:transition-transform"
        />
        <span className="text-sm font-semibold">Connect a client</span>
      </summary>
      <div className="px-4 pb-4">
        {query.isPending ? (
          <Skeleton className="h-24 w-full" />
        ) : query.data === undefined ? (
          <LoadProblem
            title={couldNotLoad("the server address")}
            detail={loadProblemText(query.error)}
            retrying={query.isFetching}
            onRetry={() => void query.refetch()}
          />
        ) : (
          <Tabs
            key={String(offersMcp)}
            defaultValue={offersMcp ? "claude" : "cli"}
          >
            <TabsList activateOnFocus aria-label="Client" className="mb-3">
              {offersMcp ? (
                <>
                  <TabsTrigger value="claude">Claude Code</TabsTrigger>
                  <TabsTrigger value="opencode">OpenCode</TabsTrigger>
                </>
              ) : null}
              <TabsTrigger value="cli">observebase CLI</TabsTrigger>
            </TabsList>
            <TabsContent value="claude">
              <CodeSnippet
                code={claudeSnippet(query.data.mcp_url)}
                label="Claude Code setup"
              />
            </TabsContent>
            <TabsContent value="opencode">
              <CodeSnippet
                code={openCodeSnippet(query.data.mcp_url)}
                label="OpenCode configuration"
              />
            </TabsContent>
            <TabsContent value="cli">
              <CodeSnippet
                code={cliSnippet(query.data.public_url)}
                label="observebase CLI commands"
              />
            </TabsContent>
          </Tabs>
        )}
      </div>
    </details>
  )
}
