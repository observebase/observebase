import { useId, useState, type RefObject } from "react"
import { useInfiniteQuery, useQuery } from "@tanstack/react-query"
import { useNavigate } from "@tanstack/react-router"
import { LoaderCircleIcon } from "lucide-react"
import { toast } from "sonner"

import { ApiError, sentence, loadProblemText } from "@/api/errors"
import { Alert, AlertDescription } from "@/components/ui/alert"
import { Button } from "@/components/ui/button"
import {
  Combobox,
  ComboboxContent,
  ComboboxEmpty,
  ComboboxInput,
  ComboboxItem,
  ComboboxList,
} from "@/components/ui/combobox"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { RadioGroup, RadioGroupItem } from "@/components/ui/radio-group"
import { Skeleton } from "@/components/ui/skeleton"
import { foldersQuery, type Folder } from "@/folders/queries"
import { observationLink } from "@/lib/links"
import { SidePanel } from "@/shell/side-panel"
import { panelTitle, type DataPanel, type Variable } from "@/spec"

import { addProblemText, newPanelBody } from "./block-rows"
import { FolderSelect } from "./folder-select"
import { markAdded } from "./just-added"
import { keptPlace } from "./kept-place"
import { blockPanelFrom, blockRange } from "./panel-input"
import {
  observationQuery,
  observationsInfiniteQuery,
  useAddBlockTo,
  useCreateObservation,
  type Observation,
} from "./queries"
import { isOneOf } from "@/lib/parse"

type Props = {
  panel: DataPanel
  variables?: readonly Variable[] | undefined
  from?: string | undefined
  to?: string | undefined
  onClose: () => void
  trigger: RefObject<HTMLElement | null>
  defaultObservationId?: string | undefined
}

const wheres = ["open", "new"] as const

type Where = (typeof wheres)[number]

const maxTitleLength = 200
const emptyListText = "No open observations. Start a new one."
const viewOnlyText =
  "You can only view the open observations, so start a new one."
const hiddenText = "Observations you can only view are not listed."

function mayAddTo(
  observation: Observation,
  folders: readonly Folder[]
): boolean {
  const folder = folders.find((item) => item.id === observation.folder_id)
  return (
    folder !== undefined &&
    (folder.permissions.comment || folder.permissions.edit)
  )
}

function problemText(error: unknown): string {
  if (error instanceof ApiError && error.status === 403) {
    return sentence(error.message)
  }
  return addProblemText(error)
}

function useOpenObservations(defaultObservationId: string | undefined) {
  const list = useInfiniteQuery(observationsInfiniteQuery({ state: "open" }))
  const firstPage = list.data?.pages[0]?.observations
  const listed = firstPage?.some((item) => item.id === defaultObservationId)
  const preset = useQuery({
    ...observationQuery(defaultObservationId ?? ""),
    enabled:
      defaultObservationId !== undefined && firstPage !== undefined && !listed,
  })
  const presetObservation =
    preset.data?.observation.state === "open"
      ? preset.data.observation
      : undefined
  const folders = useQuery(foldersQuery())
  const shown: Observation[] | undefined =
    firstPage === undefined
      ? undefined
      : presetObservation === undefined || listed
        ? firstPage
        : [presetObservation, ...firstPage]
  const items =
    shown === undefined || folders.isError
      ? shown
      : folders.data === undefined
        ? undefined
        : shown.filter((item) => mayAddTo(item, folders.data))
  const hidden =
    shown !== undefined && items !== undefined && items.length < shown.length
  return {
    items,
    hidden,
    error: list.isError ? list.error : null,
    retry: list.refetch,
  }
}

function OpenObservationField({
  id,
  open,
  selected,
  disabled,
  onSelect,
}: {
  id: string
  open: ReturnType<typeof useOpenObservations>
  selected: Observation | null
  disabled: boolean
  onSelect: (id: string | null) => void
}) {
  if (open.error !== null) {
    return (
      <Alert variant="destructive">
        <AlertDescription className="flex flex-col items-start gap-2">
          {loadProblemText(open.error)}
          <Button
            type="button"
            variant="outline"
            size="xs"
            onClick={() => void open.retry()}
          >
            Retry
          </Button>
        </AlertDescription>
      </Alert>
    )
  }
  if (open.items === undefined) {
    return <Skeleton aria-busy="true" className="h-8" />
  }
  return (
    <div className="flex flex-col gap-1.5">
      <Label htmlFor={id}>Observation</Label>
      <Combobox<Observation>
        items={open.items}
        value={selected}
        disabled={disabled}
        itemToStringLabel={(item) => item.title}
        isItemEqualToValue={(item, value) => item.id === value.id}
        onValueChange={(next) => onSelect(next?.id ?? null)}
      >
        <ComboboxInput
          id={id}
          disabled={disabled}
          placeholder="Search observations"
        />
        <ComboboxContent>
          <ComboboxEmpty>No observations found</ComboboxEmpty>
          <ComboboxList>
            {(item: Observation) => (
              <ComboboxItem key={item.id} value={item}>
                <span className="min-w-0 flex-1 truncate">{item.title}</span>
              </ComboboxItem>
            )}
          </ComboboxList>
        </ComboboxContent>
      </Combobox>
      {open.hidden ? (
        <p className="text-xs text-muted-foreground">{hiddenText}</p>
      ) : null}
    </div>
  )
}

function NewObservationFields({
  ids,
  title,
  onTitleChange,
  folderId,
  onFolderChange,
  locked,
}: {
  ids: string
  title: string
  onTitleChange: (title: string) => void
  folderId: string | null
  onFolderChange: (folderId: string | null) => void
  locked: boolean
}) {
  return (
    <>
      <div className="flex flex-col gap-1.5">
        <Label htmlFor={`${ids}-title`}>Title</Label>
        <Input
          id={`${ids}-title`}
          value={title}
          maxLength={maxTitleLength}
          autoComplete="off"
          required
          readOnly={locked}
          onChange={(event) => onTitleChange(event.target.value)}
        />
      </div>
      <div className="flex flex-col gap-1.5">
        <Label htmlFor={`${ids}-folder`}>Folder</Label>
        <FolderSelect
          id={`${ids}-folder`}
          value={folderId}
          disabled={locked}
          onChange={onFolderChange}
        />
      </div>
    </>
  )
}

function AddProblem({
  problem,
  created,
}: {
  problem: string
  created: Observation | null
}) {
  return (
    <Alert variant="destructive">
      <AlertDescription className="flex flex-col gap-1">
        <p>{problem}</p>
        {created === null ? null : (
          <p>{`The observation "${created.title}" was created. Add again to put the panel on it.`}</p>
        )}
      </AlertDescription>
    </Alert>
  )
}

export function AddToObservationPanel({
  panel,
  variables,
  from,
  to,
  onClose,
  trigger,
  defaultObservationId,
}: Props) {
  const ids = useId()
  const navigate = useNavigate()
  const open = useOpenObservations(defaultObservationId)
  const createObservation = useCreateObservation()
  const addBlock = useAddBlockTo()
  const [where, setWhere] = useState<Where>("open")
  const [selectedId, setSelectedId] = useState<string | null>(
    defaultObservationId ?? null
  )
  const [title, setTitle] = useState(() => panelTitle(panel))
  const [folderId, setFolderId] = useState<string | null>(null)
  const [created, setCreated] = useState<Observation | null>(null)
  const [problem, setProblem] = useState<string | null>(null)

  const noOpen = open.items !== undefined && open.items.length === 0
  const mode: Where = noOpen ? "new" : where
  const selected = open.items?.find((item) => item.id === selectedId) ?? null
  const noOpenText = open.hidden ? viewOnlyText : emptyListText
  const pending = createObservation.isPending || addBlock.isPending
  const ready = mode === "open" ? selected !== null : title.trim() !== ""

  function addTo(target: Observation) {
    const returns = target.id === defaultObservationId
    const position = returns ? keptPlace(target.id) : undefined
    const body = newPanelBody(
      blockPanelFrom(panel),
      blockRange(from, to, Date.now()),
      variables
    )
    addBlock.mutate(
      {
        observationId: target.id,
        kind: "panel",
        body,
        ...(position === undefined ? {} : { position }),
      },
      {
        onSuccess: ({ block }) => {
          const verb = block.state === "live" ? "Added to" : "Suggested on"
          const showBlock = () => {
            markAdded(target.id, block.id)
            void navigate(observationLink(target.id))
          }
          toast.success(
            `${verb} ${target.title}`,
            returns ? {} : { action: { label: "Open", onClick: showBlock } }
          )
          onClose()
          if (returns) showBlock()
        },
        onError: (error) => setProblem(problemText(error)),
      }
    )
  }

  function submit() {
    if (pending || !ready) return
    setProblem(null)
    if (mode === "open") {
      if (selected !== null) addTo(selected)
      return
    }
    if (created !== null) {
      addTo(created)
      return
    }
    createObservation.mutate(
      {
        title: title.trim(),
        ...(folderId === null ? {} : { folder_id: folderId }),
      },
      {
        onSuccess: (envelope) => {
          setCreated(envelope.observation)
          addTo(envelope.observation)
        },
        onError: (error) => setProblem(loadProblemText(error)),
      }
    )
  }

  return (
    <SidePanel
      title="Add to observation"
      trigger={trigger}
      closeDisabled={pending}
      onClose={onClose}
      footer={
        <>
          <Button variant="outline" disabled={pending} onClick={onClose}>
            Cancel
          </Button>
          <Button
            type="button"
            focusableWhenDisabled
            disabled={!ready || pending}
            aria-busy={pending}
            onClick={submit}
          >
            {pending ? (
              <LoaderCircleIcon
                aria-hidden="true"
                className="size-3.5 motion-safe:animate-spin"
              />
            ) : null}
            Add
          </Button>
        </>
      }
    >
      <div className="flex flex-col gap-2">
        <p id={`${ids}-where`} className="text-13 font-medium">
          Where
        </p>
        <RadioGroup
          aria-labelledby={`${ids}-where`}
          value={mode}
          disabled={pending || created !== null}
          onValueChange={(next) => {
            if (isOneOf(wheres, next)) setWhere(next)
          }}
        >
          <label className="flex items-center gap-2 text-13">
            <RadioGroupItem value="open" disabled={noOpen} />
            An open observation
          </label>
          <label className="flex items-center gap-2 text-13">
            <RadioGroupItem value="new" />A new observation
          </label>
        </RadioGroup>
        {noOpen ? (
          <p className="text-13 text-muted-foreground">{noOpenText}</p>
        ) : null}
      </div>
      {mode === "open" ? (
        <OpenObservationField
          id={`${ids}-observation`}
          open={open}
          selected={selected}
          disabled={pending}
          onSelect={setSelectedId}
        />
      ) : (
        <NewObservationFields
          ids={ids}
          title={title}
          onTitleChange={setTitle}
          folderId={folderId}
          onFolderChange={setFolderId}
          locked={pending || created !== null}
        />
      )}
      {problem === null ? null : (
        <AddProblem problem={problem} created={created} />
      )}
    </SidePanel>
  )
}
