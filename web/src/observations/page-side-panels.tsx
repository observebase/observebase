import {
  useCallback,
  useMemo,
  useRef,
  useState,
  type ComponentProps,
  type RefObject,
} from "react"

import { RcaPanel } from "@/rca/rca-panel"

import {
  BlockEditorDock,
  type BlockEditRequest,
  type ReplaceGuard,
} from "./block-editor"
import { BlockInspectDock, useBlockInspectState } from "./blocks/block-inspect"
import { PageRangeContext } from "./blocks/block-data"
import { MovePanel } from "./move-panel"
import { PanelPicker } from "./panel-picker"
import type { Block, ObservationEnvelope } from "./queries"
import { mustMoveToPublish } from "./use-page-access"

export type RcaControl = {
  open: boolean
  onOpenChange: (open: boolean) => void
}

export type PageSidePanels = ReturnType<typeof useSidePanels>

export function useSidePanels(blocks: readonly Block[], rca: RcaControl) {
  const [moving, setMoving] = useState(false)
  const [picking, setPicking] = useState(false)
  const [editing, setEditing] = useState<BlockEditRequest | null>(null)
  const [editorKey, setEditorKey] = useState(0)
  const replaceGuardRef = useRef<ReplaceGuard | null>(null)
  const inspect = useBlockInspectState(blocks)
  const closeInspect = inspect.close
  const setRcaOpen = rca.onOpenChange

  const replaceEditor = useCallback((replace: () => void) => {
    if (replaceGuardRef.current === null) replace()
    else replaceGuardRef.current(replace)
  }, [])
  const openEditor = useCallback(
    (request: BlockEditRequest) => {
      if (
        request.kind === "edit" &&
        editing?.kind === "edit" &&
        editing.blockId === request.blockId
      ) {
        return
      }
      replaceEditor(() => {
        setPicking(false)
        setEditing(request)
        setEditorKey((key) => key + 1)
      })
    },
    [editing, replaceEditor]
  )
  const closeEditor = useCallback(() => setEditing(null), [])
  const closeEditorAndPicker = useCallback(() => {
    setEditing(null)
    setPicking(false)
  }, [])
  const closeAllButRca = useCallback(() => {
    closeEditorAndPicker()
    setMoving(false)
    closeInspect()
  }, [closeEditorAndPicker, closeInspect])
  const replaceAll = useCallback(
    (replace: () => void) =>
      replaceEditor(() => {
        closeAllButRca()
        setRcaOpen(false)
        replace()
      }),
    [replaceEditor, closeAllButRca, setRcaOpen]
  )
  const openPicker = useCallback(
    () =>
      replaceEditor(() => {
        setEditing(null)
        setPicking(true)
      }),
    [replaceEditor]
  )

  const coversInspect = rca.open || moving || picking || editing !== null
  return {
    moving,
    setMoving,
    picking,
    setPicking,
    editing,
    editorKey,
    replaceGuardRef,
    inspect,
    coversInspect,
    isAnyOpen: coversInspect || inspect.block !== undefined,
    replaceEditor,
    openEditor,
    closeEditor,
    closeEditorAndPicker,
    closeAllButRca,
    replaceAll,
    openPicker,
  }
}

export function SidePanels({
  envelope,
  blocks,
  panels,
  rca,
  trigger,
  findPlace,
  onAdded,
  onShowBlock,
}: {
  envelope: ObservationEnvelope
  blocks: readonly Block[]
  panels: PageSidePanels
  rca: RcaControl
  trigger: RefObject<HTMLButtonElement | null>
  findPlace: NonNullable<ComponentProps<typeof PanelPicker>["place"]>
  onAdded: (blockId: string) => void
  onShowBlock: (blockId: string) => void
}) {
  const { observation, permissions, folder } = envelope
  const canWrite = observation.allowed_actions.includes("update")
  const place = canWrite ? { place: findPlace } : {}
  const pageRange = useMemo(
    () => ({ from: observation.from, to: observation.to }),
    [observation.from, observation.to]
  )
  const { inspect, closeEditor, setMoving } = panels
  const closeInspect = inspect.close
  const savedFromEditor = useCallback(
    (blockId: string) => {
      closeEditor()
      closeInspect()
      onAdded(blockId)
    },
    [closeEditor, closeInspect, onAdded]
  )
  return (
    <>
      {panels.picking ? (
        <PanelPicker
          observation={observation}
          verb={canWrite ? "Add" : "Suggest"}
          {...place}
          onPicked={onAdded}
          onClose={() => panels.setPicking(false)}
        />
      ) : null}
      {panels.editing !== null ? (
        <PageRangeContext value={pageRange}>
          <BlockEditorDock
            key={panels.editorKey}
            hidden={rca.open || panels.moving}
            observation={observation}
            blocks={blocks}
            request={panels.editing}
            canEdit={permissions.edit}
            {...place}
            onClose={closeEditor}
            onSaved={savedFromEditor}
            replaceGuardRef={panels.replaceGuardRef}
          />
        </PageRangeContext>
      ) : null}
      {inspect.block !== undefined && !panels.coversInspect ? (
        <BlockInspectDock
          block={inspect.block}
          tab={inspect.tab}
          target={inspect.target}
          onTabChange={inspect.setTab}
          onClose={inspect.close}
        />
      ) : null}
      {rca.open ? (
        <RcaPanel
          observation={observation}
          trigger={trigger}
          blocks={blocks}
          onShowBlock={onShowBlock}
          onClose={() => rca.onOpenChange(false)}
          personal={folder.personal}
          {...(mustMoveToPublish(envelope)
            ? {
                privateFolder: () => {
                  rca.onOpenChange(false)
                  setMoving(true)
                },
              }
            : {})}
        />
      ) : null}
      {panels.moving ? (
        <MovePanel
          observation={observation}
          confined={envelope.confined}
          trigger={trigger}
          onClose={() => setMoving(false)}
        />
      ) : null}
    </>
  )
}
