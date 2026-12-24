import { useId, useState, type RefObject } from "react"
import { useQuery, useQueryClient } from "@tanstack/react-query"
import { useNavigate } from "@tanstack/react-router"
import { toast } from "sonner"

import { useDebouncedValue } from "@/lib/use-debounced-value"
import { api } from "@/api/client"
import { unwrap } from "@/api/errors"
import { exploreKeys } from "@/api/keys"
import { foldersQuery } from "@/folders/queries"
import { Alert, AlertDescription } from "@/components/ui/alert"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { RadioGroup, RadioGroupItem } from "@/components/ui/radio-group"
import { Skeleton } from "@/components/ui/skeleton"
import { dashboardLink, proposalLink } from "@/lib/links"
import { exploreErrorText } from "@/logs/explore"
import { SidePanel } from "@/shell/side-panel"
import type { DataPanel } from "@/spec"

import { addProblem, type Problem } from "./add-problem"
import { appendPanel } from "./append-panel"
import { blankDashboardSpec } from "./blank-dashboard"
import {
  asDashboardSpec,
  latestDashboardQuery,
  useAddVersion,
  useCreateDashboard,
} from "./queries"
import { saveToast } from "./save-outcome"

type Props = {
  idBase: string
  defaultTitle: string
  summary: string
  panelFor: (slot: { id: string; y: number; title: string }) => DataPanel
  onClose: () => void
  trigger: RefObject<HTMLElement | null>
}

type Target = { id: string; title: string }

const searchDelayMs = 250
const skeletonRows = [0, 1, 2]
const newDashboard = "new-dashboard"

function AddButton({
  target,
  title,
  idBase,
  summary,
  panelFor,
  onAdded,
  onProblem,
}: {
  target: Target
  title: string
  idBase: string
  summary: string
  panelFor: Props["panelFor"]
  onAdded: () => void
  onProblem: (problem: Problem | null) => void
}) {
  const queryClient = useQueryClient()
  const navigate = useNavigate()
  const addVersion = useAddVersion(target.id)
  const [pending, setPending] = useState(false)

  async function add() {
    setPending(true)
    onProblem(null)
    try {
      const latest = await queryClient.query({
        ...latestDashboardQuery(queryClient, target.id),
        staleTime: 0,
      })
      const spec = appendPanel(
        asDashboardSpec(latest.version.spec),
        idBase,
        (slot) => panelFor({ ...slot, title })
      )
      const outcome = await addVersion.mutateAsync({
        spec,
        summary,
        parent_version: latest.version.version,
        propose: false,
      })
      if (outcome.kind === "proposed") {
        toast.success(saveToast(outcome), {
          action: {
            label: "View proposal",
            onClick: () => void navigate(proposalLink(outcome.proposalId)),
          },
        })
      } else {
        toast.success(`Added the panel to ${target.title}`, {
          action: {
            label: "Open dashboard",
            onClick: () =>
              void navigate(dashboardLink(target.id, target.title)),
          },
        })
      }
      onAdded()
    } catch (error) {
      onProblem(addProblem(error))
    } finally {
      setPending(false)
    }
  }

  return (
    <Button
      type="button"
      focusableWhenDisabled
      disabled={pending || title.trim() === ""}
      aria-busy={pending}
      onClick={() => void add()}
    >
      Add panel
    </Button>
  )
}

function CreateButton({
  folderId,
  dashboardTitle,
  title,
  idBase,
  panelFor,
  onAdded,
  onProblem,
}: {
  folderId: string
  dashboardTitle: string
  title: string
  idBase: string
  panelFor: Props["panelFor"]
  onAdded: () => void
  onProblem: (problem: Problem | null) => void
}) {
  const navigate = useNavigate()
  const create = useCreateDashboard()

  async function add() {
    onProblem(null)
    const spec = appendPanel(
      { ...blankDashboardSpec(dashboardTitle), panels: [] },
      idBase,
      (slot) => panelFor({ ...slot, title })
    )
    try {
      const created = await create.mutateAsync({ spec, folderId })
      const { id, title: createdTitle } = created.dashboard
      toast.success(`Created ${createdTitle} in My Dashboards with the panel`, {
        action: {
          label: "Open dashboard",
          onClick: () => void navigate(dashboardLink(id, createdTitle)),
        },
      })
      onAdded()
    } catch (error) {
      onProblem(addProblem(error))
    }
  }

  return (
    <Button
      type="button"
      focusableWhenDisabled
      disabled={
        create.isPending || title.trim() === "" || dashboardTitle.trim() === ""
      }
      aria-busy={create.isPending}
      onClick={() => void add()}
    >
      Add panel
    </Button>
  )
}

export function AddPanelToDashboard({
  idBase,
  defaultTitle,
  summary,
  panelFor,
  onClose,
  trigger,
}: Props) {
  const ids = useId()
  const [searchText, setSearchText] = useState("")
  const [selectedId, setSelectedId] = useState<string | null>(null)
  const [title, setTitle] = useState(defaultTitle)
  const [dashboardTitle, setDashboardTitle] = useState(defaultTitle)
  const [problem, setProblem] = useState<Problem | null>(null)
  const trimmed = searchText.trim()
  const search = useDebouncedValue(trimmed, trimmed, searchDelayMs)
  const targets = useQuery({
    queryKey: exploreKeys.targets(search),
    queryFn: ({ signal }) =>
      api
        .GET("/dashboards", {
          params: { query: search ? { q: search, limit: 50 } : { limit: 50 } },
          signal,
        })
        .then(unwrap),
    select: (data) =>
      data.dashboards
        .filter((dashboard) => dashboard.permissions.edit)
        .map((dashboard) => ({
          id: dashboard.id,
          title: dashboard.title,
          folder: dashboard.folder.title,
        })),
    staleTime: 15_000,
  })
  const selected = targets.data?.find((target) => target.id === selectedId)
  const personal = useQuery({
    ...foldersQuery(),
    select: (folders) =>
      folders.find((folder) => folder.own && folder.permissions.create),
  }).data
  const creating = personal !== undefined && selectedId === newDashboard

  function list() {
    if (targets.isError) {
      return (
        <Alert variant="destructive">
          <AlertDescription className="flex flex-col items-start gap-2">
            {exploreErrorText(targets.error)}
            <Button
              type="button"
              variant="outline"
              size="xs"
              onClick={() => void targets.refetch()}
            >
              Retry
            </Button>
          </AlertDescription>
        </Alert>
      )
    }
    if (targets.data === undefined) {
      return (
        <div aria-busy="true" className="flex flex-col gap-2">
          {skeletonRows.map((row) => (
            <Skeleton key={row} className="h-5" />
          ))}
        </div>
      )
    }
    if (targets.data.length === 0 && personal === undefined) {
      return (
        <p className="text-13 text-muted-foreground">
          No dashboard you can edit matches.
        </p>
      )
    }
    return (
      <RadioGroup
        aria-labelledby={`${ids}-targets`}
        value={selectedId ?? ""}
        onValueChange={(next) => {
          if (typeof next === "string") setSelectedId(next)
        }}
      >
        {targets.data.map((target) => (
          <label key={target.id} className="flex items-center gap-2 text-13">
            <RadioGroupItem value={target.id} />
            <span className="min-w-0 truncate">{target.title}</span>
            <span className="shrink-0 text-muted-foreground">
              {target.folder}
            </span>
          </label>
        ))}
        {targets.data.length === 0 && trimmed !== "" ? (
          <p className="text-13 text-muted-foreground">
            No dashboard you can edit matches.
          </p>
        ) : null}
        {personal === undefined ? null : (
          <label className="flex items-center gap-2 text-13">
            <RadioGroupItem value={newDashboard} />
            <span className="min-w-0 truncate">
              New dashboard in {personal.title}
            </span>
          </label>
        )}
      </RadioGroup>
    )
  }

  return (
    <SidePanel
      title="Add to dashboard"
      onClose={onClose}
      trigger={trigger}
      footer={
        <>
          <Button variant="outline" onClick={onClose}>
            Cancel
          </Button>
          {creating ? (
            <CreateButton
              folderId={personal.id}
              dashboardTitle={dashboardTitle.trim()}
              title={title.trim()}
              idBase={idBase}
              panelFor={panelFor}
              onAdded={onClose}
              onProblem={setProblem}
            />
          ) : selected ? (
            <AddButton
              key={selected.id}
              target={selected}
              title={title.trim()}
              idBase={idBase}
              summary={summary}
              panelFor={panelFor}
              onAdded={onClose}
              onProblem={setProblem}
            />
          ) : (
            <Button type="button" focusableWhenDisabled disabled>
              Add panel
            </Button>
          )}
        </>
      }
    >
      <div className="flex flex-col gap-1.5">
        <Label htmlFor={`${ids}-search`}>Search dashboards</Label>
        <Input
          id={`${ids}-search`}
          value={searchText}
          onChange={(event) => setSearchText(event.target.value)}
          autoComplete="off"
        />
      </div>
      <div className="flex flex-col gap-2">
        <p id={`${ids}-targets`} className="text-13 font-medium">
          Dashboards you can edit
        </p>
        {list()}
      </div>
      {creating ? (
        <div className="flex flex-col gap-1.5">
          <Label htmlFor={`${ids}-dashboard-title`}>Dashboard title</Label>
          <Input
            id={`${ids}-dashboard-title`}
            value={dashboardTitle}
            maxLength={200}
            onChange={(event) => setDashboardTitle(event.target.value)}
          />
        </div>
      ) : null}
      <div className="flex flex-col gap-1.5">
        <Label htmlFor={`${ids}-title`}>Panel title</Label>
        <Input
          id={`${ids}-title`}
          value={title}
          maxLength={200}
          onChange={(event) => setTitle(event.target.value)}
        />
      </div>
      {problem ? (
        <Alert variant="destructive">
          <AlertDescription className="flex flex-col gap-1">
            {problem.lines.map((line) => (
              <p key={line}>{line}</p>
            ))}
          </AlertDescription>
        </Alert>
      ) : null}
    </SidePanel>
  )
}
