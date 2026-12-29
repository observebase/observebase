import type { RefObject } from "react"

import { AskPins } from "@/comments/ask-pins"
import { CanvasLayer, type useCanvasSurface } from "@/comments/canvas-composer"
import { useCanvasHost } from "@/comments/canvas-host"
import { CanvasPins } from "@/comments/canvas-pins"
import { CanvasSpots } from "@/comments/canvas-spots"
import { pinView } from "@/comments/canvas-target"
import { useAgentInfo } from "@/observebase/queries"
import type { createAnchorLayoutStore } from "@/panels/anchor-layout"
import type { LayoutPanel } from "@/spec"

import { activeTool, useCanvasTool } from "./canvas-tools"
import { conversationActionsFor } from "./panel-actions"
import type { PanelState } from "./panel-chrome"

export function usePanelCanvas(
  panel: LayoutPanel,
  onCanvas: boolean,
  canComment: boolean
) {
  const tool = useCanvasTool((state) => state.tool)
  const agentAvailable = useAgentInfo().data?.available === true
  const host = useCanvasHost()
  const canvas = onCanvas ? host : null
  const pointing =
    canvas === null
      ? "select"
      : activeTool(tool, {
          ...conversationActionsFor(panel, canComment, agentAvailable),
          idle: !canvas.gate.layoutEditing,
        })
  return { canvas, pointing, selectTool: tool === "select" }
}

type PanelCanvas = ReturnType<typeof usePanelCanvas>

export type PanelPlace = {
  ownerId: string
  surfaceId: string
  panelTitle: string
  copy: boolean
  body: { width: number; height: number }
}

export function PanelPins({
  canvas,
  place: { ownerId, surfaceId, panelTitle, copy, body },
  surface,
  state,
  tableView,
}: {
  canvas: PanelCanvas["canvas"]
  place: PanelPlace
  surface: ReturnType<typeof useCanvasSurface>
  state: PanelState
  tableView: boolean
}) {
  if (canvas === null || copy) return null
  const shared = {
    subject: canvas.subject,
    ownerId,
    panelTitle,
    surface,
    body,
    view: pinView(state, tableView),
  }
  return (
    <>
      <CanvasPins {...shared} gateInput={canvas.gate} />
      <AskPins {...shared} surfaceId={surfaceId} />
    </>
  )
}

export function PanelPointerLayers({
  canvas: { canvas, pointing },
  place: { ownerId, surfaceId, panelTitle, copy, body },
  containerRef,
  surfaceRef,
  store,
  shownRange,
  wholePanel,
}: {
  canvas: PanelCanvas
  place: PanelPlace
  containerRef: RefObject<HTMLDivElement | null>
  surfaceRef: RefObject<HTMLElement | null>
  store: ReturnType<typeof createAnchorLayoutStore>
  shownRange: { from: string; to: string }
  wholePanel: boolean
}) {
  return (
    <>
      {pointing !== "select" ? (
        <CanvasLayer
          containerRef={containerRef}
          surfaceRef={surfaceRef}
          store={store}
          surfaceId={surfaceId}
          ownerId={ownerId}
          tool={pointing}
          body={body}
          shownRange={shownRange}
          wholePanel={wholePanel}
        />
      ) : null}
      {canvas !== null ? (
        <CanvasSpots
          owner={{ ownerId, surfaceId, copy }}
          panelTitle={panelTitle}
          surfaceRef={surfaceRef}
        />
      ) : null}
    </>
  )
}
