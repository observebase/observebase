import {
  useContext,
  useId,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from "react"
import {
  CalendarClockIcon,
  PencilIcon,
  PinIcon,
  PinOffIcon,
} from "lucide-react"
import { toast } from "sonner"

import type { Selections } from "@/api/keys"
import { PanelChrome } from "@/dashboards/panel-chrome"
import { PanelContainer } from "@/dashboards/panel-container"
import type { VariableState } from "@/dashboards/use-variables"
import { VariableBox } from "@/dashboards/variable-controls/variable-box"
import { VariablesBar } from "@/dashboards/variables-bar"
import type { BlockMenuHost, MenuItem } from "@/dashboards/panel-menu"
import type { PanelSource } from "@/dashboards/panel-source"
import { TimeRangeControl } from "@/dashboards/time-range-picker"
import { useDatasources } from "@/datasources/queries"
import { useMeasuredWidth } from "@/lib/use-measured-width"
import { createSharedCursor } from "@/panels/shared-cursor"
import { useUpdateBlock, type Block } from "@/observations/queries"
import { isDataPanel, isRowPanel, panelTitle, type LayoutPanel } from "@/spec"
import type { TextField } from "@/message-field/text-field"

import { useBlockEditor } from "../block-editor"
import { blockWriteProblem } from "../errors"
import { blockVariableStates, variableCaption } from "../panel-input"
import { BlockByline } from "./block-byline"
import {
  blockPanelId,
  datasourceUidOf,
  PageRangeContext,
  panelBlockBody,
  pinnedBody,
  resolveBlockRange,
  type BlockWindow,
  type PanelBlockBody,
} from "./block-data"
import { useBlockInspect } from "./block-inspect"

const unreadablePanel: LayoutPanel = {
  id: blockPanelId,
  type: "text",
  title: "Panel",
  content: "",
  gridPos: { x: 0, y: 0, w: 24, h: 8 },
}

const noAnnotations: never[] = []

const noUnverified = new Map<string, string>()

function ignore() {}

type Props = {
  block: Block
  height: number
  onCanvas: boolean
  actions: readonly MenuItem[]
}

function RangeCaption({
  datasource,
  range,
  variables,
}: {
  datasource: string | undefined
  range: BlockWindow
  variables: string
}) {
  const live = range.refreshMs !== null
  return (
    <span className="flex min-w-0 items-center gap-1.5 text-xs text-muted-foreground">
      <span
        aria-hidden="true"
        className={
          live
            ? "size-1.5 flex-none rounded-full bg-status-ok"
            : "size-1.5 flex-none rounded-full bg-muted-foreground"
        }
      />
      <span className="truncate">
        {[datasource ?? "", range.caption, variables]
          .filter((part) => part !== "")
          .join(", ")}
      </span>
    </span>
  )
}

function StoredVariable({ state }: { state: VariableState }) {
  const id = useId()
  return (
    <VariableBox variable={state.variable} id={id}>
      <output id={id} className="flex items-center px-[9px]">
        {state.selected.length === 0 ? "None" : state.selected.join(", ")}
      </output>
    </VariableBox>
  )
}

function StoredVariables({ states }: { states: VariableState[] }) {
  const shown = states.filter((state) => state.variable.hide !== "variable")
  if (shown.length === 0) return null
  return (
    <div className="flex flex-wrap items-center gap-2 pr-2.5 pb-2.5 pl-4">
      {shown.map((state) => (
        <StoredVariable key={state.variable.name} state={state} />
      ))}
    </div>
  )
}

function BlockFrame({
  block,
  caption,
  children,
}: {
  block: Block
  caption?: ReactNode
  children: ReactNode
}) {
  return (
    <div className="flex w-full flex-col gap-2">
      {children}
      <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-1 px-0.5">
        {caption ?? <span />}
        <BlockByline block={block} />
      </div>
    </div>
  )
}

function useWindowPin(
  block: Block,
  range: ReturnType<typeof resolveBlockRange>,
  onChooseWindow: () => void
) {
  const update = useUpdateBlock(block.observation_id)
  const canPin = block.allowed_actions.includes("update")

  function write(change: { body?: Block["body"]; follow_page?: boolean }) {
    if (update.isPending) return
    update.mutate(
      { blockId: block.id, version: block.version, ...change },
      { onError: (error) => toast.error(blockWriteProblem(error).text) }
    )
  }

  function pin(from: string, to: string) {
    const next = pinnedBody(block.body, from, to, Date.now())
    if (next !== null) write({ body: next })
  }

  const chooseWindow: MenuItem = {
    id: "pin-window",
    label: "Pin to a window",
    icon: <CalendarClockIcon aria-hidden="true" />,
    disabled: update.isPending,
    opensPopup: true,
    onSelect: onChooseWindow,
  }
  const whenPinned: MenuItem[] = [
    chooseWindow,
    {
      id: "follow",
      label: "Follow the page",
      icon: <PinOffIcon aria-hidden="true" />,
      disabled: update.isPending,
      onSelect: () => write({ follow_page: true }),
    },
  ]
  const whenFollowing: MenuItem[] = [
    {
      id: "pin-now",
      label: "Pin to this window",
      icon: <PinIcon aria-hidden="true" />,
      disabled: update.isPending,
      onSelect: () => pin(range.from, range.to),
    },
    chooseWindow,
  ]
  const offered = range.pinned ? whenPinned : whenFollowing
  return { canPin, pin, pinActions: canPin ? offered : [] }
}

function useDatasourceName(panel: PanelBlockBody["panel"]): string | undefined {
  const datasources = useDatasources()
  const uid = isDataPanel(panel) ? datasourceUidOf(panel) : undefined
  if (uid === undefined) return undefined
  return datasources.data?.find((entry) => entry.uid === uid)?.name ?? uid
}

function ReadablePanelBlock({
  block,
  body,
  height,
  onCanvas,
  actions,
}: Props & { body: PanelBlockBody }) {
  const { panel } = body
  const page = useContext(PageRangeContext)
  const range = useMemo(() => resolveBlockRange(page, body), [page, body])
  const variables = useMemo(() => body.variables ?? [], [body.variables])
  const [chosen, setChosen] = useState<Selections>({})
  const { states, fixed, selections } = useMemo(
    () => blockVariableStates(variables, chosen),
    [variables, chosen]
  )
  const { width, mounted, containerRef } = useMeasuredWidth()
  const [cursor] = useState(createSharedCursor)
  const composerRef = useRef<TextField>(null)
  const datasourceName = useDatasourceName(panel)
  const inspect = useBlockInspect()
  const source = useMemo<PanelSource>(
    () => ({
      kind: "block",
      observationId: block.observation_id,
      blockId: block.id,
      version: block.version,
    }),
    [block.observation_id, block.id, block.version]
  )
  const [choosingWindow, setChoosingWindow] = useState(false)
  const { canPin, pin, pinActions } = useWindowPin(block, range, () =>
    setChoosingWindow(true)
  )
  const editor = useBlockEditor()
  const canOpenEditor = editor !== null && (canPin || editor.canSuggest)

  const editActions: MenuItem[] = canOpenEditor
    ? [
        {
          id: "edit-panel",
          label: canPin ? "Edit panel" : "Suggest an edit",
          icon: <PencilIcon aria-hidden="true" />,
          onSelect: () => editor.open({ kind: "edit", blockId: block.id }),
        },
      ]
    : []
  const blockMenu: BlockMenuHost = {
    ...(inspect === null ? {} : { onInspect: () => inspect.open(block.id) }),
    actions: [...editActions, ...pinActions, ...actions],
  }
  if (isRowPanel(panel)) return null
  const layoutPanel = panel

  return (
    <BlockFrame
      block={block}
      caption={
        choosingWindow ? (
          <TimeRangeControl
            value={{ from: range.from, to: range.to }}
            defaultOpen
            onDismiss={() => setChoosingWindow(false)}
            onChange={(next) => {
              setChoosingWindow(false)
              pin(next.from, next.to)
            }}
          />
        ) : (
          <RangeCaption
            datasource={datasourceName}
            range={range}
            variables={variableCaption(selections)}
          />
        )
      }
    >
      <VariablesBar
        states={states}
        unverified={noUnverified}
        onSelect={(name, values) =>
          setChosen((current) => ({ ...current, [name]: values }))
        }
      />
      <StoredVariables states={fixed} />
      <div ref={containerRef} style={{ height }} className="w-full">
        {mounted ? (
          <PanelContainer
            source={source}
            cursor={cursor}
            panel={layoutPanel}
            reused={undefined}
            variables={variables}
            title={panelTitle(layoutPanel)}
            repeatOf={undefined}
            width={width}
            height={height}
            from={range.from}
            to={range.to}
            timezone={undefined}
            rangeFrom={range.from}
            rangeTo={range.to}
            selections={selections}
            selectionsReady
            blockedBy={undefined}
            onRetryBlocked={ignore}
            refreshMs={range.refreshMs}
            mixedDatasources={false}
            editable={false}
            layoutSession={false}
            openComments={0}
            unverifiedReason={undefined}
            highlighted={false}
            editingPanel={false}
            canComment={onCanvas}
            onCanvas={onCanvas}
            canEdit={false}
            canPropose={false}
            focusOnRender={false}
            onFocused={ignore}
            composerRef={composerRef}
            annotations={noAnnotations}
            inspected={inspect?.inspectedId === block.id}
            onInspectTarget={inspect?.publish}
            blockMenu={blockMenu}
            onPinRange={
              canPin
                ? (fromMs, toMs) =>
                    pin(String(Math.round(fromMs)), String(Math.round(toMs)))
                : undefined
            }
          />
        ) : null}
      </div>
    </BlockFrame>
  )
}

export function PanelBlock({ block, height, onCanvas, actions }: Props) {
  const body = useMemo(() => panelBlockBody(block), [block])
  if (body === null) {
    return (
      <BlockFrame block={block}>
        <div style={{ height }} className="w-full">
          <PanelChrome panel={unreadablePanel} state="ready">
            <div className="flex size-full items-center justify-center p-3 text-center text-sm text-muted-foreground">
              This block could not be read.
            </div>
          </PanelChrome>
        </div>
      </BlockFrame>
    )
  }
  return (
    <ReadablePanelBlock
      block={block}
      body={body}
      height={height}
      onCanvas={onCanvas}
      actions={actions}
    />
  )
}
