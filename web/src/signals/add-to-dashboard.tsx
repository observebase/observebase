import { useId, useState } from "react"
import { useQuery } from "@tanstack/react-query"
import { useNavigate } from "@tanstack/react-router"
import { LayoutDashboardIcon } from "lucide-react"
import { toast } from "sonner"

import { api } from "@/api/client"
import { unwrap } from "@/api/errors"
import { exploreKeys } from "@/api/keys"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from "@/components/ui/popover"
import { Skeleton } from "@/components/ui/skeleton"
import { chatLink } from "@/lib/links"
import { useDebouncedValue } from "@/lib/use-debounced-value"
import {
  describeSubmitError,
  useCreateObservebaseRequest,
} from "@/observebase/queries"

import { languageLabel, type RunResult } from "./result-model"

const searchDelayMs = 250

function revisePrompt(result: RunResult): string {
  return `Add a panel for this ${languageLabel(result.language)} query on datasource ${result.datasource_uid}: ${result.query}`
}

function useEditableDashboards(text: string) {
  return useQuery({
    queryKey: exploreKeys.targets(text),
    queryFn: ({ signal }) =>
      api
        .GET("/dashboards", {
          params: { query: text ? { q: text, limit: 50 } : { limit: 50 } },
          signal,
        })
        .then(unwrap),
    select: (data) =>
      data.dashboards
        .filter((dashboard) => dashboard.permissions.edit)
        .map((dashboard) => ({ id: dashboard.id, title: dashboard.title })),
    staleTime: 15_000,
  })
}

export function AddToDashboard({ result }: { result: RunResult }) {
  const ids = useId()
  const navigate = useNavigate()
  const [open, setOpen] = useState(false)
  const [text, setText] = useState("")
  const trimmed = text.trim()
  const search = useDebouncedValue(trimmed, trimmed, searchDelayMs)
  const dashboards = useEditableDashboards(search)
  const create = useCreateObservebaseRequest()

  async function pick(dashboardId: string) {
    try {
      const request = await create.mutateAsync({
        kind: "revise",
        dashboardId,
        prompt: revisePrompt(result),
        datasourceUids: [result.datasource_uid],
      })
      setOpen(false)
      await navigate(chatLink(request.chat_id ?? request.id))
    } catch (cause) {
      toast.error(describeSubmitError(cause).message)
    }
  }

  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger
        render={<Button type="button" variant="ghost" size="sm" />}
      >
        <LayoutDashboardIcon aria-hidden="true" />
        Add to a dashboard
      </PopoverTrigger>
      <PopoverContent align="start" className="w-72">
        <Label htmlFor={`${ids}-search`}>Search dashboards</Label>
        <Input
          id={`${ids}-search`}
          value={text}
          autoComplete="off"
          onChange={(event) => setText(event.target.value)}
        />
        {dashboards.data === undefined ? (
          <div aria-busy="true" className="flex flex-col gap-2">
            <Skeleton className="h-5" />
            <Skeleton className="h-5" />
          </div>
        ) : dashboards.data.length === 0 ? (
          <p className="text-13 text-muted-foreground">
            No dashboard you can edit matches.
          </p>
        ) : (
          <ul className="m-0 flex max-h-56 list-none flex-col overflow-auto p-0">
            {dashboards.data.map((dashboard) => (
              <li key={dashboard.id}>
                <Button
                  type="button"
                  variant="ghost"
                  size="sm"
                  disabled={create.isPending}
                  className="w-full justify-start"
                  onClick={() => void pick(dashboard.id)}
                >
                  <span className="truncate">{dashboard.title}</span>
                </Button>
              </li>
            ))}
          </ul>
        )}
      </PopoverContent>
    </Popover>
  )
}
