import { useQuery } from "@tanstack/react-query"
import { Link } from "@tanstack/react-router"

import { loadProblemText } from "@/api/errors"
import { Button } from "@/components/ui/button"
import {
  Combobox,
  ComboboxContent,
  ComboboxEmpty,
  ComboboxInput,
  ComboboxItem,
  ComboboxList,
} from "@/components/ui/combobox"
import { Skeleton } from "@/components/ui/skeleton"
import {
  useClearHomeDashboard,
  useHomeDashboard,
  useSetHomeDashboard,
} from "@/home/home-dashboard"
import { couldNotLoad } from "@/lib/copy"
import { dashboardLink } from "@/lib/links"
import { dashboardTitlesQuery } from "@/shell/palette-queries"

import { SettingsCard, SettingsProblem, SettingsRow } from "./settings-card"
import { SettingsSection } from "./settings-section"

type DashboardChoice = { id: string; title: string }

function HomeDashboardPicker() {
  const titles = useQuery(dashboardTitlesQuery())
  const set = useSetHomeDashboard()
  return (
    <Combobox
      items={titles.data ?? []}
      disabled={set.isPending}
      itemToStringLabel={(choice: DashboardChoice) => choice.title}
      isItemEqualToValue={(a, b) => a.id === b.id}
      onValueChange={(next) => {
        if (next !== null) set.mutate(next.id)
      }}
    >
      <ComboboxInput
        aria-label="Home dashboard"
        placeholder={
          titles.isPending ? "Loading dashboards" : "Choose a dashboard"
        }
        className="w-72 max-w-full"
      />
      <ComboboxContent align="start" className="min-w-56">
        <ComboboxEmpty>
          {titles.isError
            ? loadProblemText(titles.error)
            : "No dashboards found"}
        </ComboboxEmpty>
        <ComboboxList>
          {(choice: DashboardChoice) => (
            <ComboboxItem key={choice.id} value={choice}>
              {choice.title}
            </ComboboxItem>
          )}
        </ComboboxList>
      </ComboboxContent>
    </Combobox>
  )
}

function HomeDashboardCard() {
  const query = useHomeDashboard()
  const clear = useClearHomeDashboard()
  const home = query.data
  if (query.isError && home === undefined) {
    return (
      <SettingsCard title="Opens after sign-in">
        <SettingsProblem
          title={couldNotLoad("your home dashboard")}
          detail={loadProblemText(query.error)}
          retrying={query.isFetching}
          onRetry={() => void query.refetch()}
        />
      </SettingsCard>
    )
  }
  if (home === undefined) {
    return (
      <SettingsCard title="Opens after sign-in">
        <SettingsRow label="Dashboard">
          <Skeleton className="h-4 w-32" />
        </SettingsRow>
      </SettingsCard>
    )
  }
  return (
    <SettingsCard
      title="Opens after sign-in"
      action={
        home.status === "none" ? null : (
          <Button
            variant="outline"
            size="sm"
            disabled={clear.isPending}
            onClick={() => clear.mutate()}
          >
            Clear
          </Button>
        )
      }
    >
      <SettingsRow label="Dashboard">
        {home.status === "none" ? (
          <HomeDashboardPicker />
        ) : home.dashboard ? (
          <>
            <Link
              {...dashboardLink(home.dashboard.id, home.dashboard.title)}
              className="underline-offset-2 hover:underline"
            >
              {home.dashboard.title}
            </Link>
            <span className="text-muted-foreground">
              {" "}
              in {home.dashboard.folder_title}
            </span>
          </>
        ) : (
          <span className="text-muted-foreground">
            You can no longer view the dashboard
          </span>
        )}
      </SettingsRow>
    </SettingsCard>
  )
}

export function HomeDashboardSection() {
  return (
    <SettingsSection title="Home dashboard">
      <HomeDashboardCard />
    </SettingsSection>
  )
}
