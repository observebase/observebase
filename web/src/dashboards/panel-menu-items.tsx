import {
  ArrowLeftIcon,
  AtSignIcon,
  ChartLineIcon,
  CompassIcon,
  CopyPlusIcon,
  DownloadIcon,
  ExpandIcon,
  ImageIcon,
  InfoIcon,
  Maximize2Icon,
  MessageSquarePlusIcon,
  NotebookTextIcon,
  PencilIcon,
  PinIcon,
  TableIcon,
  Trash2Icon,
} from "lucide-react"
import { useNavigate } from "@tanstack/react-router"
import type { ReactNode } from "react"

import type { Selections } from "@/api/keys"
import { datasourceTypeOf, useDatasources } from "@/datasources/queries"
import { closeInboxIfOpen } from "@/inbox/inbox-panel-store"
import { upperFirst } from "@/lib/text"
import { isEditablePanel } from "@/panel-editor/draft"
import { isRenderable } from "@/panels"
import { shortcutText } from "@/shortcuts/chords"
import { isDataPanel, resolveDatasourceRef, type LayoutPanel } from "@/spec"

import { exploreProblemText, exploreTarget } from "./explore-link"
import {
  askAboutThisPanel,
  commentOnThisPanel,
  editPanelQuery,
  useConversationActions,
} from "./panel-actions"
import type { PanelLayoutActions } from "./panel-layout-actions"
import {
  leaveFocusToOpenedView,
  returnFocusToComposerUntilInput,
} from "./panel-menu-focus"
import { useSetDashboardSearch } from "./search"

export type MenuItem = {
  id: string
  label: string
  icon: ReactNode
  onSelect: () => void
  disabled?: boolean
  reason?: string
  destructive?: boolean
  shortcut?: string | undefined
  opensPopup?: boolean
}

export type BlockMenuHost = {
  onInspect?: (() => void) | undefined
  actions: MenuItem[]
}

export type PanelMenuInput = {
  panel: LayoutPanel
  range: { from: string; to: string }
  selections: Selections
  tableView: boolean
  onToggleTableView: () => void
  idle: boolean
  viewing: boolean
  onCanvas: boolean
  ownerId: string
  onDownloadCsv?: (() => void) | undefined
  onSavePng?: (() => void) | undefined
  downloadsReady?: boolean | undefined
  canComment: boolean
  canEdit: boolean
  canPropose: boolean
  onToggleResponsive?: (() => void) | undefined
  layoutActions?: PanelLayoutActions | undefined
  block?: BlockMenuHost | undefined
  executed?: ((ref: string) => string | undefined) | undefined
}

type SetSearch = ReturnType<typeof useSetDashboardSearch>
type Conversation = ReturnType<typeof useConversationActions>

function whenIdle(label: string, idle: boolean): string {
  return idle ? label : `${label} (finish the layout first)`
}

export function converses({
  block,
  onCanvas,
}: Pick<PanelMenuInput, "block" | "onCanvas">): boolean {
  return block === undefined || onCanvas
}

function commentItem(
  input: PanelMenuInput,
  conversation: Conversation,
  setSearch: SetSearch
): MenuItem | null {
  const { idle, ownerId, onCanvas, block } = input
  const icon = <MessageSquarePlusIcon aria-hidden="true" />
  if (converses(input) && conversation.comment) {
    return {
      id: "comment",
      label: whenIdle("Comment", idle),
      icon,
      disabled: !idle,
      onSelect: () => {
        const place = commentOnThisPanel(setSearch, ownerId, onCanvas)
        if (place === "pane") returnFocusToComposerUntilInput()
        else leaveFocusToOpenedView()
      },
      shortcut: shortcutText("comment"),
    }
  }
  if (block !== undefined) return null
  return {
    id: "comment",
    label: "Comment",
    reason: "Needs Comment access on this folder",
    icon,
    disabled: true,
    onSelect: () => {},
  }
}

function askItem(
  input: PanelMenuInput,
  conversation: Conversation,
  setSearch: SetSearch
): MenuItem | null {
  if (!converses(input) || !conversation.ask) return null
  return {
    id: "ask",
    label: whenIdle("Ask", input.idle),
    icon: <AtSignIcon aria-hidden="true" />,
    disabled: !input.idle,
    onSelect: () => {
      askAboutThisPanel(setSearch, input.ownerId, input.onCanvas)
      leaveFocusToOpenedView()
    },
    shortcut: shortcutText("ask"),
  }
}

function observationItem(
  { panel, block, idle }: PanelMenuInput,
  onAdd: () => void
): MenuItem | null {
  if (block !== undefined || !isDataPanel(panel) || !idle) return null
  return {
    id: "observation",
    label: "Add to observation",
    icon: <NotebookTextIcon aria-hidden="true" />,
    onSelect: () => {
      leaveFocusToOpenedView()
      onAdd()
    },
  }
}

function editItem(
  { panel, block, idle, canEdit, canPropose }: PanelMenuInput,
  setSearch: SetSearch
): MenuItem | null {
  if (block !== undefined || !(canEdit || canPropose)) return null
  if (!isEditablePanel(panel)) return null
  return {
    id: "edit",
    label: whenIdle(canEdit ? "Edit" : "Suggest an edit", idle),
    icon: <PencilIcon aria-hidden="true" />,
    disabled: !idle,
    onSelect: () => {
      leaveFocusToOpenedView()
      editPanelQuery(setSearch, panel.id)
    },
    shortcut: shortcutText("edit"),
  }
}

function tableViewItem({
  panel,
  tableView,
  onToggleTableView,
}: PanelMenuInput): MenuItem | null {
  if (!isDataPanel(panel) || panel.type === "table") return null
  if (!isRenderable(panel.type)) return null
  return {
    id: "table-view",
    label: tableView ? "View as chart" : "View as table",
    icon: tableView ? (
      <ChartLineIcon aria-hidden="true" />
    ) : (
      <TableIcon aria-hidden="true" />
    ),
    onSelect: onToggleTableView,
  }
}

function viewItem(
  { panel, block, idle, viewing }: PanelMenuInput,
  setSearch: SetSearch
): MenuItem | null {
  if (block !== undefined) return null
  if (viewing) {
    return {
      id: "view",
      label: "Back to dashboard",
      icon: <ArrowLeftIcon aria-hidden="true" />,
      onSelect: () =>
        setSearch((state) => ({ ...state, viewPanel: undefined })),
      shortcut: shortcutText("view"),
    }
  }
  return {
    id: "view",
    label: whenIdle("View", idle),
    icon: <ExpandIcon aria-hidden="true" />,
    disabled: !idle,
    onSelect: () => setSearch((state) => ({ ...state, viewPanel: panel.id })),
    shortcut: shortcutText("view"),
  }
}

function inspectItem(
  { panel, block, idle }: PanelMenuInput,
  setSearch: SetSearch
): MenuItem | null {
  const inspectable = block === undefined || block.onInspect !== undefined
  if (!isDataPanel(panel) || !inspectable || !isRenderable(panel.type)) {
    return null
  }
  return {
    id: "inspect",
    label: whenIdle("Inspect", idle),
    icon: <InfoIcon aria-hidden="true" />,
    disabled: !idle,
    onSelect: () => {
      leaveFocusToOpenedView()
      closeInboxIfOpen()
      if (block?.onInspect !== undefined) {
        block.onInspect()
        return
      }
      setSearch((state) => ({
        ...state,
        edit: undefined,
        share: false,
        inspect: panel.id,
        inspectTab: undefined,
      }))
    },
    shortcut: block === undefined ? shortcutText("inspect") : undefined,
  }
}

function exploreItem(
  explore: ReturnType<typeof exploreTarget>,
  navigate: ReturnType<typeof useNavigate>
): MenuItem {
  const icon = <CompassIcon aria-hidden="true" />
  if ("problem" in explore) {
    return {
      id: "explore",
      label: "Open in Explore",
      reason: upperFirst(exploreProblemText(explore.problem)),
      icon,
      disabled: true,
      onSelect: () => {},
    }
  }
  return {
    id: "explore",
    label: explore.opening.label,
    icon,
    disabled: false,
    onSelect: () => {
      leaveFocusToOpenedView()
      void navigate(explore.opening.target)
    },
  }
}

function fileItems({
  onDownloadCsv,
  onSavePng,
  downloadsReady = true,
}: PanelMenuInput): MenuItem[] {
  const items: MenuItem[] = []
  if (onDownloadCsv) {
    items.push({
      id: "csv",
      label: "Download CSV",
      icon: <DownloadIcon aria-hidden="true" />,
      disabled: !downloadsReady,
      onSelect: onDownloadCsv,
    })
  }
  if (onSavePng) {
    items.push({
      id: "png",
      label: "Save as PNG",
      icon: <ImageIcon aria-hidden="true" />,
      disabled: !downloadsReady,
      onSelect: onSavePng,
    })
  }
  return items
}

function layoutItems(
  { panel, onToggleResponsive, layoutActions }: PanelMenuInput,
  onRemove: () => void
): MenuItem[] {
  const items: MenuItem[] = []
  if (onToggleResponsive) {
    const fixed = panel.responsive === false
    items.push({
      id: "responsive",
      label: fixed ? "Make responsive" : "Keep this size",
      icon: fixed ? (
        <Maximize2Icon aria-hidden="true" />
      ) : (
        <PinIcon aria-hidden="true" />
      ),
      onSelect: onToggleResponsive,
    })
  }
  if (layoutActions) {
    items.push(
      {
        id: "duplicate",
        label: "Duplicate",
        icon: <CopyPlusIcon aria-hidden="true" />,
        onSelect: () => layoutActions.duplicate(panel),
      },
      {
        id: "remove",
        label: "Remove",
        icon: <Trash2Icon aria-hidden="true" />,
        destructive: true,
        onSelect: () => {
          leaveFocusToOpenedView()
          onRemove()
        },
      }
    )
  }
  return items
}

function useExploreItem({
  panel,
  range,
  selections,
  executed,
}: PanelMenuInput): MenuItem | null {
  const navigate = useNavigate()
  const datasources = useDatasources().data
  if (!isDataPanel(panel)) return null
  const explore = exploreTarget(
    panel,
    (ref) => resolveDatasourceRef(ref, selections),
    datasources === undefined
      ? undefined
      : (uid) => datasourceTypeOf(datasources, uid),
    range,
    executed
  )
  return exploreItem(explore, navigate)
}

export function usePanelMenuItems(
  input: PanelMenuInput,
  opens: { addToObservation: () => void; remove: () => void }
): MenuItem[] {
  const setSearch = useSetDashboardSearch()
  const conversation = useConversationActions(input.panel, input.canComment)
  const explore = useExploreItem(input)
  const items = [
    commentItem(input, conversation, setSearch),
    askItem(input, conversation, setSearch),
    observationItem(input, opens.addToObservation),
    editItem(input, setSearch),
    tableViewItem(input),
    viewItem(input, setSearch),
    inspectItem(input, setSearch),
    explore,
    ...fileItems(input),
    ...layoutItems(input, opens.remove),
    ...(input.block?.actions ?? []),
  ]
  return items.filter((item) => item !== null)
}
