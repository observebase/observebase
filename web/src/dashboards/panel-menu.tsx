import { useRef, useState, type ReactNode } from "react"
import { useNavigate } from "@tanstack/react-router"
import {
  ArrowLeftIcon,
  AtSignIcon,
  ChartLineIcon,
  CompassIcon,
  CopyPlusIcon,
  DownloadIcon,
  EllipsisIcon,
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

import type { Selections } from "@/api/keys"
import { Button } from "@/components/ui/button"
import { useDisabledReason } from "@/components/ui/disabled-reason"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuShortcut,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu"
import { datasourceTypeOf, useDatasources } from "@/datasources/queries"
import { closeInboxIfOpen } from "@/inbox/inbox-panel-store"
import { focusMovedOutOfMenu } from "@/lib/focus"
import { upperFirst } from "@/lib/text"
import { isEditablePanel } from "@/panel-editor/draft"
import { AddToObservationPanel } from "@/observations/add-to-observation-panel"
import { isRenderable } from "@/panels"
import { shortcutText } from "@/shortcuts/chords"
import {
  isDataPanel,
  panelTitle,
  resolveDatasourceRef,
  type LayoutPanel,
  type Variable,
} from "@/spec"
import type { TextFieldRef } from "@/message-field/text-field"

import { exploreProblemText, exploreTarget } from "./explore-link"
import {
  askAboutThisPanel,
  commentOnThisPanel,
  editPanelQuery,
  useConversationActions,
} from "./panel-actions"
import { PanelHoverActions } from "./panel-hover-actions"
import {
  RemovePanelDialog,
  type PanelLayoutActions,
} from "./panel-layout-actions"
import { useSetDashboardSearch } from "./search"

type Props = {
  panel: LayoutPanel
  range: { from: string; to: string }
  selections: Selections
  tableView: boolean
  onToggleTableView: () => void
  idle: boolean
  viewing: boolean
  onCanvas: boolean
  ownerId?: string | undefined
  onDownloadCsv?: (() => void) | undefined
  onSavePng?: (() => void) | undefined
  downloadsReady?: boolean | undefined
  canComment: boolean
  canEdit: boolean
  canPropose: boolean
  onToggleResponsive?: (() => void) | undefined
  layoutActions?: PanelLayoutActions | undefined
  composerRef: TextFieldRef
  inToolbar?: boolean | undefined
  observationVariables?: readonly Variable[] | undefined
  block?: BlockMenuHost | undefined
  executed?: (ref: string) => string | undefined
}

let focusAfterClose: "composer" | "none" | null = null

const userInput = ["pointerdown", "keydown"] as const

function returnFocusToComposerUntilInput() {
  focusAfterClose = "composer"
  function stop() {
    if (focusAfterClose === "composer") focusAfterClose = null
    for (const type of userInput) document.removeEventListener(type, stop, true)
  }
  for (const type of userInput) document.addEventListener(type, stop, true)
}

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

function PanelMenuRow({ item }: { item: MenuItem }) {
  const { props, hint } = useDisabledReason(item.reason ?? null)
  return (
    <DropdownMenuItem
      {...props}
      {...(item.disabled === undefined ? {} : { disabled: item.disabled })}
      {...(item.destructive ? { variant: "destructive" } : {})}
      onClick={() => {
        if (item.opensPopup) focusAfterClose = "none"
        item.onSelect()
      }}
    >
      {item.icon}
      {item.reason === undefined ? (
        item.label
      ) : (
        <span className="flex max-w-56 flex-col">
          <span>{item.label}</span>
          <span aria-hidden="true" className="whitespace-normal">
            {hint}
          </span>
        </span>
      )}
      {item.shortcut ? (
        <DropdownMenuShortcut
          aria-hidden="true"
          className="max-sm:hidden pointer-coarse:hidden"
        >
          {item.shortcut}
        </DropdownMenuShortcut>
      ) : null}
    </DropdownMenuItem>
  )
}

export type BlockMenuHost = {
  onInspect?: (() => void) | undefined
  actions: MenuItem[]
}

export function PanelMenu({
  panel,
  range,
  selections,
  tableView,
  onToggleTableView,
  idle,
  viewing,
  onCanvas,
  ownerId = panel.id,
  onDownloadCsv,
  onSavePng,
  downloadsReady = true,
  canComment,
  canEdit,
  canPropose,
  onToggleResponsive,
  layoutActions,
  composerRef,
  inToolbar = false,
  observationVariables,
  block,
  executed,
}: Props) {
  const setSearch = useSetDashboardSearch()
  const navigate = useNavigate()
  const datasources = useDatasources().data
  const conversation = useConversationActions(panel, canComment)
  const menuButton = useRef<HTMLButtonElement>(null)
  const [addingToObservation, setAddingToObservation] = useState(false)
  const [removing, setRemoving] = useState(false)
  const items: MenuItem[] = []
  const data = isDataPanel(panel)
  const onDashboard = block === undefined
  const converses = onDashboard || onCanvas
  if (converses && conversation.comment) {
    items.push({
      id: "comment",
      label: idle ? "Comment" : "Comment (finish the layout first)",
      icon: <MessageSquarePlusIcon aria-hidden="true" />,
      disabled: !idle,
      onSelect: () => {
        const place = commentOnThisPanel(setSearch, ownerId, onCanvas)
        if (place === "pane") returnFocusToComposerUntilInput()
        else focusAfterClose = "none"
      },
      shortcut: shortcutText("comment"),
    })
  } else if (onDashboard) {
    items.push({
      id: "comment",
      label: "Comment",
      reason: "Needs Comment access on this folder",
      icon: <MessageSquarePlusIcon aria-hidden="true" />,
      disabled: true,
      onSelect: () => {},
    })
  }
  if (converses && conversation.ask) {
    items.push({
      id: "ask",
      label: idle ? "Ask" : "Ask (finish the layout first)",
      icon: <AtSignIcon aria-hidden="true" />,
      disabled: !idle,
      onSelect: () => {
        askAboutThisPanel(setSearch, ownerId, onCanvas)
        focusAfterClose = "none"
      },
      shortcut: shortcutText("ask"),
    })
  }
  if (onDashboard && data && idle) {
    items.push({
      id: "observation",
      label: "Add to observation",
      icon: <NotebookTextIcon aria-hidden="true" />,
      onSelect: () => {
        focusAfterClose = "none"
        setAddingToObservation(true)
      },
    })
  }
  if (onDashboard && (canEdit || canPropose) && isEditablePanel(panel)) {
    const name = canEdit ? "Edit" : "Suggest an edit"
    items.push({
      id: "edit",
      label: idle ? name : `${name} (finish the layout first)`,
      icon: <PencilIcon aria-hidden="true" />,
      disabled: !idle,
      onSelect: () => {
        focusAfterClose = "none"
        editPanelQuery(setSearch, panel.id)
      },
      shortcut: shortcutText("edit"),
    })
  }
  if (data && panel.type !== "table" && isRenderable(panel.type)) {
    items.push({
      id: "table-view",
      label: tableView ? "View as chart" : "View as table",
      icon: tableView ? (
        <ChartLineIcon aria-hidden="true" />
      ) : (
        <TableIcon aria-hidden="true" />
      ),
      onSelect: onToggleTableView,
    })
  }
  if (onDashboard) {
    items.push(
      viewing
        ? {
            id: "view",
            label: "Back to dashboard",
            icon: <ArrowLeftIcon aria-hidden="true" />,
            onSelect: () =>
              setSearch((state) => ({ ...state, viewPanel: undefined })),
            shortcut: shortcutText("view"),
          }
        : {
            id: "view",
            label: idle ? "View" : "View (finish the layout first)",
            icon: <ExpandIcon aria-hidden="true" />,
            disabled: !idle,
            onSelect: () =>
              setSearch((state) => ({ ...state, viewPanel: panel.id })),
            shortcut: shortcutText("view"),
          }
    )
  }
  const inspectable = onDashboard || block.onInspect !== undefined
  if (data && inspectable && isRenderable(panel.type)) {
    items.push({
      id: "inspect",
      label: idle ? "Inspect" : "Inspect (finish the layout first)",
      icon: <InfoIcon aria-hidden="true" />,
      disabled: !idle,
      onSelect: () => {
        focusAfterClose = "none"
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
      shortcut: onDashboard ? shortcutText("inspect") : undefined,
    })
  }
  if (data) {
    const explore = exploreTarget(
      panel,
      (ref) => resolveDatasourceRef(ref, selections),
      datasources === undefined
        ? undefined
        : (uid) => datasourceTypeOf(datasources, uid),
      range,
      executed
    )
    items.push({
      id: "explore",
      label: "problem" in explore ? "Open in Explore" : explore.opening.label,
      ...("problem" in explore
        ? { reason: upperFirst(exploreProblemText(explore.problem)) }
        : {}),
      icon: <CompassIcon aria-hidden="true" />,
      disabled: "problem" in explore,
      onSelect: () => {
        if ("problem" in explore) return
        focusAfterClose = "none"
        void navigate(explore.opening.target)
      },
    })
  }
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
          focusAfterClose = "none"
          setRemoving(true)
        },
      }
    )
  }
  if (block) items.push(...block.actions)
  return (
    <>
      {converses && !inToolbar ? (
        <PanelHoverActions
          panel={panel}
          ownerId={ownerId}
          canComment={canComment}
          idle={idle}
          viewing={viewing}
          onCanvas={onCanvas}
        />
      ) : null}
      <DropdownMenu>
        <DropdownMenuTrigger
          render={
            inToolbar ? (
              <Button
                ref={menuButton}
                size="icon-sm"
                aria-label={`More actions for ${panelTitle(panel)}`}
              />
            ) : (
              <Button
                ref={menuButton}
                variant="ghost"
                className="size-[26px] text-muted-foreground"
                aria-label={`Panel menu: ${panelTitle(panel)}`}
                data-panel-menu={panel.id}
              />
            )
          }
        >
          <EllipsisIcon
            aria-hidden="true"
            className={inToolbar ? "size-4" : "size-3.5"}
          />
        </DropdownMenuTrigger>
        <DropdownMenuContent
          align="end"
          className="min-w-max"
          finalFocus={() => {
            const next = focusAfterClose
            focusAfterClose = null
            if (next === "composer") return composerRef.current ?? true
            if (next === "none") return false
            return !focusMovedOutOfMenu(document.activeElement, document.body)
          }}
        >
          {items.map((item) => (
            <PanelMenuRow key={item.id} item={item} />
          ))}
        </DropdownMenuContent>
      </DropdownMenu>
      {addingToObservation && data ? (
        <AddToObservationPanel
          panel={panel}
          variables={observationVariables}
          from={range.from}
          to={range.to}
          trigger={menuButton}
          onClose={() => setAddingToObservation(false)}
        />
      ) : null}
      {removing && layoutActions ? (
        <RemovePanelDialog
          panel={panel}
          actions={layoutActions}
          onClose={() => setRemoving(false)}
        />
      ) : null}
    </>
  )
}
