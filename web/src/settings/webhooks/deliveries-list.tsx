import { Pager } from "@/components/pager"
import { RelativeTime } from "@/components/relative-time"
import { StatusLabel } from "@/components/status-label"
import { Skeleton } from "@/components/ui/skeleton"
import { useButtonPaging } from "@/components/use-button-paging"
import { couldNotLoad } from "@/lib/copy"
import { offsetPageState } from "@/lib/paging"
import { SettingsProblem } from "@/settings/settings-card"

import { eventTypeLabel } from "./event-types"
import { useDeliveriesPage } from "./queries"
import { errorText, outcomeTone } from "./status"
import { webhookProblemText } from "./webhook-problems"

type Props = { webhookId: string; pollMs: number }

export function DeliveriesList({ webhookId, pollMs }: Props) {
  const { page, pageSize, navigation } = useButtonPaging()
  const query = useDeliveriesPage(webhookId, page, pageSize, pollMs)
  if (query.isError && query.data === undefined) {
    return (
      <SettingsProblem
        title={couldNotLoad("the delivery attempts")}
        detail={webhookProblemText(query.error)}
        retrying={query.isFetching}
        onRetry={() => void query.refetch()}
      />
    )
  }
  if (query.data === undefined) {
    return <Skeleton className="m-3.5 h-4 w-64" />
  }
  if (query.data.total_count === 0) {
    return (
      <p className="px-3.5 py-3 text-xs text-muted-foreground">
        No attempts in the last 7 days.
      </p>
    )
  }
  const attempts = query.data.deliveries
  return (
    <>
      <ul aria-label="Recent delivery attempts" className="divide-y text-xs">
        {attempts.map((attempt) => (
          <li
            key={attempt.id}
            className="flex flex-wrap items-center gap-x-4 gap-y-1 px-3.5 py-2"
          >
            <span className="w-24 text-muted-foreground">
              <RelativeTime iso={attempt.attempted_at} />
            </span>
            <span className="min-w-32">
              {eventTypeLabel(attempt.event_type)}
            </span>
            <StatusLabel tone={outcomeTone(attempt.outcome)}>
              {attempt.outcome}
            </StatusLabel>
            <span className="text-muted-foreground">
              {attempt.status_code === null ? "no answer" : attempt.status_code}
              {", "}
              {attempt.duration_ms} ms
            </span>
            {attempt.error_code === null ? null : (
              <span className="text-muted-foreground">
                {errorText(attempt.error_code)}
              </span>
            )}
          </li>
        ))}
      </ul>
      <Pager
        state={offsetPageState({
          page,
          pageSize,
          total: query.data.total_count,
        })}
        noun="delivery attempts"
        qualifier=""
        busy={query.isFetching}
        navigation={navigation}
      />
    </>
  )
}
