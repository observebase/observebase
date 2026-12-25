import { useQuery } from "@tanstack/react-query"
import { useRouteContext } from "@tanstack/react-router"
import { LoaderCircleIcon } from "lucide-react"
import { toast } from "sonner"

import { ButtonPager } from "@/components/button-pager"
import { RelativeTime } from "@/components/relative-time"
import { StatusLabel, type StatusTone } from "@/components/status-label"
import { Button } from "@/components/ui/button"
import { Skeleton } from "@/components/ui/skeleton"
import { useButtonPaging } from "@/components/use-button-paging"
import { couldNotLoad } from "@/lib/copy"
import { SettingsCard, SettingsProblem } from "@/settings/settings-card"
import { SettingsSection } from "@/settings/settings-section"

import { mailServerProblemText, notificationErrorText } from "./mail-server"
import { MailServerForm } from "./mail-server-form"
import {
  mailServerQuery,
  useNotificationsPage,
  useTestNotification,
  type Notification,
} from "./queries"

const states: Record<
  Notification["state"],
  { tone: StatusTone; label: string }
> = {
  waiting: { tone: "none", label: "Waiting" },
  sent: { tone: "ok", label: "Sent" },
  failed: { tone: "critical", label: "Failed" },
}

function SendTest() {
  const { principal } = useRouteContext({ from: "/_authed" })
  const test = useTestNotification()
  return (
    <Button
      variant="outline"
      size="sm"
      className="narrow:h-11"
      disabled={test.isPending}
      focusableWhenDisabled
      aria-busy={test.isPending}
      onClick={() =>
        test.mutate(principal.id, {
          onError: (error) => toast.error(mailServerProblemText(error)),
        })
      }
    >
      {test.isPending ? (
        <LoaderCircleIcon
          aria-hidden="true"
          className="motion-safe:animate-spin"
        />
      ) : null}
      Send me a test
    </Button>
  )
}

function NotificationRow({ entry }: { entry: Notification }) {
  const state =
    entry.state === "waiting" && entry.error_code !== null
      ? { tone: "warning" as const, label: "Retrying" }
      : states[entry.state]
  return (
    <li className="flex flex-wrap items-center gap-x-4 gap-y-1 px-4 py-2.5">
      <span className="w-24 text-muted-foreground">
        <RelativeTime iso={entry.created_at} />
      </span>
      <span className="min-w-40 wrap-anywhere">{entry.user.email}</span>
      <StatusLabel tone={state.tone}>{state.label}</StatusLabel>
      {entry.error_code === null ? null : (
        <span className="text-muted-foreground">
          {notificationErrorText(entry.error_code, entry.status_code)}
        </span>
      )}
    </li>
  )
}

function RecentNotifications() {
  const paging = useButtonPaging()
  const query = useNotificationsPage(paging.page, paging.pageSize)
  if (query.data === undefined) {
    return query.isError ? (
      <SettingsProblem
        title={couldNotLoad("the notifications")}
        detail={mailServerProblemText(query.error)}
        retrying={query.isFetching}
        onRetry={() => void query.refetch()}
      />
    ) : (
      <div className="p-4">
        <Skeleton className="h-4 w-64" />
      </div>
    )
  }
  if (query.data.total_count === 0) {
    return (
      <p className="px-4 py-3 text-13 text-muted-foreground">
        No notifications in the last 7 days.
      </p>
    )
  }
  return (
    <div>
      <ul aria-label="Recent notifications" className="divide-y text-xs">
        {query.data.notifications.map((entry) => (
          <NotificationRow key={entry.id} entry={entry} />
        ))}
      </ul>
      <div className="px-4 pb-3">
        <ButtonPager
          paging={paging}
          total={query.data.total_count}
          noun="notifications"
          busy={query.isFetching}
        />
      </div>
    </div>
  )
}

export function NotificationsSettings() {
  const server = useQuery(mailServerQuery())
  const saved = server.data?.mail_server ?? null
  return (
    <SettingsSection title="Notifications">
      <SettingsCard title="Mail server">
        {server.data !== undefined ? (
          <MailServerForm server={saved} />
        ) : server.isError ? (
          <SettingsProblem
            title={couldNotLoad("the mail server")}
            detail={mailServerProblemText(server.error)}
            retrying={server.isFetching}
            onRetry={() => void server.refetch()}
          />
        ) : (
          <div className="p-4">
            <Skeleton className="h-16 w-full" />
          </div>
        )}
      </SettingsCard>
      <SettingsCard
        title="Recent notifications"
        action={saved === null ? null : <SendTest />}
      >
        <RecentNotifications />
      </SettingsCard>
    </SettingsSection>
  )
}
