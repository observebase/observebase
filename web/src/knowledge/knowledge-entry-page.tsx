import { useState } from "react"
import { useQuery, useQueryClient } from "@tanstack/react-query"
import { Link, useNavigate } from "@tanstack/react-router"
import { toast } from "sonner"

import { ApiError, loadProblemText } from "@/api/errors"
import { AuthorMark } from "@/components/author-mark"
import { BylineName } from "@/components/byline-name"
import { EmptyState } from "@/components/empty-state"
import { LoadProblem } from "@/components/load-problem"
import { PageHeader } from "@/components/page-header"
import { RelativeTime } from "@/components/relative-time"
import { Alert, AlertDescription } from "@/components/ui/alert"
import { Badge } from "@/components/ui/badge"
import { Button, buttonVariants } from "@/components/ui/button"
import { Skeleton } from "@/components/ui/skeleton"
import { actingLine, markOf } from "@/lib/author"
import { couldNotLoad } from "@/lib/copy"
import { useDocumentTitle } from "@/lib/document-title"
import { knowledgeProposalLink } from "@/lib/links"
import { cn } from "@/lib/utils"

import { DeleteKnowledge } from "./delete-knowledge"
import { changesOf, kindText } from "./entry"
import { KnowledgeForm } from "./knowledge-form"
import { KnowledgeText } from "./knowledge-text"
import {
  knowledgeQuery,
  useSuggestKnowledge,
  useUpdateKnowledge,
  type KnowledgeEntry,
} from "./queries"
import { useKnowledgeLive } from "./use-knowledge-live"
import { WaitingSuggestions } from "./waiting-suggestions"

export function KnowledgeNotFound({ what }: { what: string }) {
  return (
    <EmptyState
      framed
      title={`This ${what} does not exist or you cannot see it.`}
      action={
        <Link
          to="/knowledge"
          className={cn(buttonVariants({ variant: "outline" }))}
        >
          Back to Knowledge Base
        </Link>
      }
    />
  )
}

function Meta({ entry }: { entry: KnowledgeEntry }) {
  return (
    <div className="flex flex-col gap-2 text-13">
      <div className="flex flex-wrap items-center gap-2">
        <Badge>{kindText[entry.kind]}</Badge>
        {entry.services.map((service) => (
          <Link
            key={service}
            to="/knowledge"
            search={{ service }}
            className="rounded-control font-medium wrap-anywhere text-foreground underline underline-offset-2 outline-none focus-visible:ring-2 focus-visible:ring-ring"
          >
            {service}
          </Link>
        ))}
      </div>
      <div className="flex flex-wrap items-center gap-x-2 gap-y-1 text-muted-foreground">
        <AuthorMark mark={markOf(entry.author)} size={24} />
        <BylineName
          name={entry.author.label}
          acting={actingLine(entry.author)}
          className="font-medium text-foreground"
        />
        <RelativeTime iso={entry.updated_at} />
        {entry.approved_by === null ? null : (
          <span>Approved by {entry.approved_by}</span>
        )}
        {entry.source_path === null ? null : (
          <span className="wrap-anywhere">
            From the file {entry.source_path}
          </span>
        )}
      </div>
    </div>
  )
}

function useSeenVersion(start: KnowledgeEntry) {
  const queryClient = useQueryClient()
  const [version, setVersion] = useState(start.version)
  function refused(error: unknown): never {
    const latest = queryClient.getQueryData(knowledgeQuery(start.id).queryKey)
    if (
      latest !== undefined &&
      error instanceof ApiError &&
      error.code === "knowledge_changed"
    ) {
      setVersion(latest.version)
    }
    throw error
  }
  return { version, refused }
}

function EditEntry({
  entry,
  start,
  onDone,
}: {
  entry: KnowledgeEntry
  start: KnowledgeEntry
  onDone: () => void
}) {
  const navigate = useNavigate()
  const update = useUpdateKnowledge(entry.id)
  const suggest = useSuggestKnowledge()
  const seen = useSeenVersion(start)
  if (entry.allowed_actions.includes("edit")) {
    return (
      <KnowledgeForm
        start={start}
        suggesting={false}
        submitLabel="Save"
        submit={(content) =>
          update
            .mutateAsync({
              version: seen.version,
              ...changesOf(start, content),
            })
            .catch(seen.refused)
        }
        onSaved={() => {
          toast.success("Saved")
          onDone()
        }}
        onCancel={onDone}
      />
    )
  }
  return (
    <KnowledgeForm
      start={start}
      suggesting
      submitLabel="Suggest change"
      submit={(content, summary) =>
        suggest
          .mutateAsync({
            knowledge_id: entry.id,
            version: seen.version,
            ...changesOf(start, content),
            ...(summary === "" ? {} : { summary }),
          })
          .catch(seen.refused)
      }
      onSaved={(proposal) => {
        toast.success("Sent for review")
        void navigate(knowledgeProposalLink(proposal.id))
      }}
      onCancel={onDone}
    />
  )
}

function LoadedEntry({ entry }: { entry: KnowledgeEntry }) {
  useDocumentTitle(`${entry.title} - Knowledge - Observebase`)
  const [start, setStart] = useState<KnowledgeEntry | null>(null)
  const mayEdit = entry.allowed_actions.includes("edit")
  if (start !== null) {
    return (
      <>
        <PageHeader title={entry.title} />
        <EditEntry entry={entry} start={start} onDone={() => setStart(null)} />
      </>
    )
  }
  return (
    <>
      <PageHeader
        title={entry.title}
        actions={
          <>
            {mayEdit || entry.allowed_actions.includes("suggest") ? (
              <Button
                variant={mayEdit ? "default" : "outline"}
                onClick={() => setStart(entry)}
              >
                {mayEdit ? "Edit" : "Suggest a change"}
              </Button>
            ) : null}
            {entry.allowed_actions.includes("delete") ? (
              <DeleteKnowledge entry={entry} />
            ) : null}
          </>
        }
      />
      <div className="flex flex-col gap-6">
        <Meta entry={entry} />
        {entry.source_gone ? (
          <Alert>
            <AlertDescription>
              This file is gone, so agents no longer get this entry when they
              start. Edit the entry to keep it, or delete it.
            </AlertDescription>
          </Alert>
        ) : null}
        <WaitingSuggestions knowledgeId={entry.id} />
        <KnowledgeText body={entry.body} />
      </div>
    </>
  )
}

export function KnowledgeEntryPage({ knowledgeId }: { knowledgeId: string }) {
  useKnowledgeLive()
  const query = useQuery(knowledgeQuery(knowledgeId))
  if (query.error instanceof ApiError && query.error.status === 404) {
    return <KnowledgeNotFound what="entry" />
  }
  if (query.data !== undefined) return <LoadedEntry entry={query.data} />
  if (query.isError) {
    return (
      <LoadProblem
        title={couldNotLoad("this entry")}
        detail={loadProblemText(query.error)}
        retrying={query.isFetching}
        onRetry={() => void query.refetch()}
      />
    )
  }
  return <Skeleton aria-busy="true" className="h-48 rounded-card" />
}
