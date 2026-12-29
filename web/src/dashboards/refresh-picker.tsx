import { useQueryClient } from "@tanstack/react-query"
import { ChevronDownIcon, RefreshCwIcon } from "lucide-react"

import { dashboardKeys } from "@/api/keys"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuLabel,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu"
import { cn } from "@/lib/utils"

import { useSetDashboardSearch } from "./search"
import { autoRefreshTag, refreshChoiceLabel } from "./time-picker-settings"

type AutoRefresh = { value: string; choices: string[] }

type Props = {
  dashboardId: string
  version: number
  auto: AutoRefresh | null
}

const joinedPart =
  "flex h-8 items-center border border-border bg-background text-13 outline-none hover:bg-muted focus-visible:z-10 focus-visible:ring-2 focus-visible:ring-ring aria-expanded:bg-muted"

function useRefreshChoice({ value, choices }: AutoRefresh) {
  const setSearch = useSetDashboardSearch()
  const offered = choices.includes(value) ? choices : [...choices, value]
  const options = offered.map((choice) => ({
    value: choice,
    label: refreshChoiceLabel(choice),
  }))
  return {
    options,
    label: refreshChoiceLabel(value),
    choose: (next: string) =>
      setSearch((state) => ({ ...state, refresh: next }), { replace: true }),
  }
}

function AutoRefreshMenu({ auto }: { auto: AutoRefresh }) {
  const { options, label, choose } = useRefreshChoice(auto)
  return (
    <DropdownMenu>
      <DropdownMenuTrigger
        render={
          <button
            type="button"
            aria-label={`Auto-refresh: ${label}`}
            title={`Auto-refresh: ${label}`}
            className={cn(joinedPart, "-ml-px rounded-r-control px-1")}
          />
        }
      >
        <ChevronDownIcon
          aria-hidden="true"
          className="size-3.5 text-muted-foreground"
        />
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" className="w-auto">
        <DropdownMenuGroup>
          <DropdownMenuLabel>Auto-refresh</DropdownMenuLabel>
          <DropdownMenuRadioGroup
            value={auto.value}
            onValueChange={(next) => {
              if (typeof next === "string") choose(next)
            }}
          >
            {options.map((item) => (
              <DropdownMenuRadioItem
                key={item.value}
                value={item.value}
                closeOnClick
                className="pl-7"
              >
                {item.label}
              </DropdownMenuRadioItem>
            ))}
          </DropdownMenuRadioGroup>
        </DropdownMenuGroup>
      </DropdownMenuContent>
    </DropdownMenu>
  )
}

export function RefreshControl({ dashboardId, version, auto }: Props) {
  const queryClient = useQueryClient()
  const interval = auto === null ? null : autoRefreshTag(auto.value)
  return (
    <div className="flex shrink-0 items-center">
      <button
        type="button"
        aria-label="Refresh now"
        title="Refresh now"
        className={cn(
          joinedPart,
          "gap-1.5 px-2",
          auto === null ? "rounded-control" : "rounded-l-control"
        )}
        onClick={() =>
          void queryClient.invalidateQueries({
            queryKey: dashboardKeys.panels(dashboardId, version),
          })
        }
      >
        <RefreshCwIcon aria-hidden="true" className="size-4" />
        {interval === null ? null : (
          <span className="text-on-primary-container tabular-nums">
            {interval}
          </span>
        )}
      </button>
      {auto === null ? null : <AutoRefreshMenu auto={auto} />}
    </div>
  )
}
