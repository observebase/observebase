import { useEffect, useId, useRef, useState, type RefObject } from "react"
import { useQuery, useQueryClient } from "@tanstack/react-query"
import { useRouteContext } from "@tanstack/react-router"
import { LoaderCircleIcon } from "lucide-react"
import { toast } from "sonner"

import { loadProblemText, problemText } from "@/api/errors"
import { instanceQuery } from "@/api/instance"
import { agentKeys } from "@/api/keys"
import { useServerOffers } from "@/api/me"
import { unannouncedPollMs } from "@/api/poll"
import { LoadProblem } from "@/components/load-problem"
import { Button } from "@/components/ui/button"
import { Skeleton } from "@/components/ui/skeleton"
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs"
import { couldNotLoad } from "@/lib/copy"
import { roleAtLeast } from "@/lib/roles"
import { useLiveInvalidation } from "@/live/use-live-invalidation"
import { CodeSnippet } from "@/service-accounts/code-snippet"
import { SidePanel } from "@/shell/side-panel"
import { a2aCreateBody, a2aProblems, blankA2AForm } from "@/studio/a2a"
import { A2ACardSummary } from "@/studio/a2a-card"
import { A2AFormFields } from "@/studio/a2a-form"
import { useAddA2AAgent, type CustomAgent } from "@/studio/queries"

import { connectClients, isNewConnection } from "./connect-clients"
import { connectedQuery, type ConnectedRow } from "./queries"

export type ConnectKind = "mcp" | "a2a"

type Props = {
  onClose: () => void
  trigger?: RefObject<HTMLElement | null>
  start?: ConnectKind
}

const memberPollMs = 10_000

function grantIds(rows: readonly ConnectedRow[] | undefined) {
  return rows?.map((row) => row.grant_id)
}

function useNewConnection(waiting: boolean, hearsOfConnections: boolean) {
  const queryClient = useQueryClient()
  useLiveInvalidation(["mcp_client.connected"], [agentKeys.connectedEvery()])
  const [baseline, setBaseline] = useState<string[] | null>(null)
  const agents = useQuery({
    ...connectedQuery(),
    refetchInterval: (query) => {
      const ids = grantIds(query.state.data)
      if (
        !waiting ||
        (baseline !== null &&
          ids !== undefined &&
          isNewConnection(baseline, ids) !== null)
      )
        return false
      return hearsOfConnections ? unannouncedPollMs : memberPollMs
    },
  })
  const ids = grantIds(agents.data)
  if (baseline === null && ids !== undefined) setBaseline(ids)
  const addedId =
    baseline === null || ids === undefined
      ? null
      : isNewConnection(baseline, ids)
  useEffect(() => {
    if (addedId !== null) {
      void queryClient.invalidateQueries({ queryKey: agentKeys.all })
    }
  }, [addedId, queryClient])
  return addedId === null
    ? undefined
    : agents.data?.find((row) => row.grant_id === addedId)
}

function McpConnect({ added }: { added: ConnectedRow | undefined }) {
  const client = connectClients[0]
  const instance = useQuery(instanceQuery())
  return (
    <>
      <p className="text-13 font-medium">{client.label}</p>
      {instance.isPending ? (
        <Skeleton className="h-20 w-full" />
      ) : instance.data === undefined ? (
        <LoadProblem
          title={couldNotLoad("the server address")}
          detail={loadProblemText(instance.error)}
          retrying={instance.isFetching}
          onRetry={() => void instance.refetch()}
        />
      ) : (
        <CodeSnippet
          code={client.snippet(instance.data.mcp_url)}
          label={`${client.label} connect command`}
        />
      )}
      <p
        role="status"
        className="flex items-center gap-2 text-13 text-muted-foreground"
      >
        {added === undefined ? (
          <>
            <LoaderCircleIcon
              aria-hidden="true"
              className="size-3.5 motion-safe:animate-spin"
            />
            Waiting for {client.label} to connect
          </>
        ) : (
          <>Connected: {added.client_name}</>
        )}
      </p>
    </>
  )
}

function KindTabs({
  kind,
  onKindChange,
}: {
  kind: ConnectKind
  onKindChange: (kind: ConnectKind) => void
}) {
  return (
    <Tabs
      value={kind}
      onValueChange={(next: ConnectKind) => onKindChange(next)}
    >
      <TabsList aria-label="Kind of agent">
        <TabsTrigger value="mcp">MCP client</TabsTrigger>
        <TabsTrigger value="a2a">A2A agent</TabsTrigger>
      </TabsList>
    </Tabs>
  )
}

function A2AConnect({
  formId,
  isAdmin,
  add,
  added,
  onAdded,
}: {
  formId: string
  isAdmin: boolean
  add: ReturnType<typeof useAddA2AAgent>
  added: CustomAgent | null
  onAdded: (agent: CustomAgent) => void
}) {
  const firstInput = useRef<HTMLInputElement>(null)
  if (!isAdmin) {
    return (
      <p className="text-13 text-muted-foreground">
        Only an Admin adds an A2A agent.
      </p>
    )
  }
  if (added !== null) return <A2ACardSummary agent={added} />
  return (
    <A2AFormFields
      formId={formId}
      initial={blankA2AForm}
      firstInputRef={firstInput}
      readsCard
      serverError={add.isError ? problemText(add.error, a2aProblems) : null}
      onSubmit={(form) => {
        if (add.isPending) return
        add.mutate(a2aCreateBody(form), {
          onSuccess: (agent) => {
            toast.success(`Added ${agent.name}`)
            onAdded(agent)
          },
        })
      }}
    />
  )
}

export function ConnectPanel({ onClose, trigger, start = "mcp" }: Props) {
  const { principal } = useRouteContext({ from: "/_authed" })
  const { studio: offersA2A, mcp_server: offersMcp } = useServerOffers()
  const [picked, setKind] = useState<ConnectKind>(start)
  const kind = offersA2A && (picked === "a2a" || !offersMcp) ? "a2a" : "mcp"
  const formId = useId()
  const add = useAddA2AAgent()
  const [addedA2A, setAddedA2A] = useState<CustomAgent | null>(null)
  const isAdmin = roleAtLeast(principal.role, "admin")
  const added = useNewConnection(kind === "mcp", isAdmin)
  const adding = kind === "a2a" && isAdmin && addedA2A === null
  const pending = add.isPending

  function footer() {
    if (kind === "mcp") {
      return added === undefined ? undefined : (
        <Button onClick={onClose}>Done</Button>
      )
    }
    if (!adding) {
      return addedA2A === null ? undefined : (
        <Button onClick={onClose}>Done</Button>
      )
    }
    return (
      <>
        <Button variant="outline" onClick={onClose} disabled={pending}>
          Cancel
        </Button>
        <Button
          type="submit"
          form={formId}
          disabled={pending}
          aria-busy={pending}
        >
          {pending ? (
            <LoaderCircleIcon
              aria-hidden="true"
              className="motion-safe:animate-spin"
            />
          ) : null}
          Add agent
        </Button>
      </>
    )
  }

  return (
    <SidePanel
      title="Connect an agent"
      kind="connect-agent"
      onClose={onClose}
      closeDisabled={pending}
      trigger={trigger}
      footer={footer()}
    >
      {offersA2A && offersMcp ? (
        <KindTabs kind={kind} onKindChange={setKind} />
      ) : null}
      {kind === "mcp" ? (
        <McpConnect added={added} />
      ) : (
        <A2AConnect
          formId={formId}
          isAdmin={isAdmin}
          add={add}
          added={addedA2A}
          onAdded={setAddedA2A}
        />
      )}
    </SidePanel>
  )
}
