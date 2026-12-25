import { useInfiniteQuery } from "@tanstack/react-query"

import { loadProblemText } from "@/api/errors"
import { LoadProblem } from "@/components/load-problem"
import { Count } from "@/components/ui/count"
import { couldNotLoad } from "@/lib/copy"

import { RowList, ShowMore, SuggestionRow } from "./knowledge-rows"
import { waitingKnowledgeQuery } from "./queries"

export function WaitingSuggestions({ knowledgeId }: { knowledgeId?: string }) {
  const query = useInfiniteQuery(waitingKnowledgeQuery(knowledgeId))
  if (query.isError && query.data === undefined) {
    return (
      <LoadProblem
        title={couldNotLoad("the suggestions")}
        detail={loadProblemText(query.error)}
        retrying={query.isFetching}
        onRetry={() => void query.refetch()}
      />
    )
  }
  const waiting = query.data?.pages.flatMap((page) => page.proposals) ?? []
  if (waiting.length === 0) return null
  return (
    <section aria-label="Waiting for review" className="flex flex-col gap-2">
      <h2 className="text-sm font-semibold">
        Waiting for review
        <Count value={waiting.length} more={query.hasNextPage} />
      </h2>
      <RowList label="Suggestions waiting for review">
        {waiting.map((proposal) => (
          <li key={proposal.id}>
            <SuggestionRow proposal={proposal} />
          </li>
        ))}
      </RowList>
      <ShowMore query={query} />
    </section>
  )
}
