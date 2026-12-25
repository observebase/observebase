import { useInfiniteQuery } from "@tanstack/react-query"
import { useNavigate } from "@tanstack/react-router"
import { toast } from "sonner"

import { loadProblemText } from "@/api/errors"
import { EmptyState } from "@/components/empty-state"
import { LoadProblem } from "@/components/load-problem"
import { PageHeader } from "@/components/page-header"
import { Skeleton } from "@/components/ui/skeleton"
import { couldNotLoad } from "@/lib/copy"
import { useDocumentTitle } from "@/lib/document-title"
import { knowledgeLink, knowledgeProposalLink } from "@/lib/links"

import { KnowledgeForm } from "./knowledge-form"
import {
  knowledgeListQuery,
  useCreateKnowledge,
  useSuggestKnowledge,
  type KnowledgeContent,
} from "./queries"

const blank: KnowledgeContent = {
  kind: "runbook",
  title: "",
  services: [],
  body: "",
}

export function NewKnowledgePage() {
  const navigate = useNavigate()
  const query = useInfiniteQuery(knowledgeListQuery({}))
  const create = useCreateKnowledge()
  const suggest = useSuggestKnowledge()
  const may = query.data?.pages[0]
  const title = may?.can_create === false ? "Suggest an entry" : "New entry"
  useDocumentTitle(`${title} - Knowledge - Observebase`)
  const cancel = () => void navigate({ to: "/knowledge" })

  if (may === undefined) {
    return query.isError ? (
      <LoadProblem
        title={couldNotLoad("this page")}
        detail={loadProblemText(query.error)}
        retrying={query.isFetching}
        onRetry={() => void query.refetch()}
      />
    ) : (
      <Skeleton aria-busy="true" className="h-72 rounded-card" />
    )
  }
  if (!may.can_create && !may.can_suggest) {
    return (
      <>
        <PageHeader title={title} />
        <EmptyState framed title="You can read knowledge but not add to it.">
          Ask an Admin for the Commenter role to suggest entries.
        </EmptyState>
      </>
    )
  }
  return (
    <>
      <PageHeader title={title} />
      {may.can_create ? (
        <KnowledgeForm
          start={blank}
          suggesting={false}
          submitLabel="Add entry"
          submit={(content) => create.mutateAsync(content)}
          onSaved={(entry) => {
            toast.success(`Added ${entry.title}`)
            void navigate({ ...knowledgeLink(entry.id), replace: true })
          }}
          onCancel={cancel}
        />
      ) : (
        <KnowledgeForm
          start={blank}
          suggesting
          submitLabel="Suggest entry"
          submit={(content, summary) =>
            suggest.mutateAsync({
              ...content,
              ...(summary === "" ? {} : { summary }),
            })
          }
          onSaved={(proposal) => {
            toast.success("Sent for review")
            void navigate({
              ...knowledgeProposalLink(proposal.id),
              replace: true,
            })
          }}
          onCancel={cancel}
        />
      )}
    </>
  )
}
