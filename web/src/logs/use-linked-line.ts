import { useEffect, useMemo, useRef } from "react"

import type { LogSelection, LogsViewModel } from "@/panels/logs/logs-panel"

import { lineId } from "./line-fields"

export function useLinkedLine({
  model,
  phone,
  linkedId,
  selectedKey,
  onSelect,
  onLinkedChange,
}: {
  model: LogsViewModel | null
  phone: boolean
  linkedId: string | undefined
  selectedKey: string | null
  onSelect: (selection: LogSelection | null) => void
  onLinkedChange: (id: string | undefined) => void
}): boolean {
  const linked = useMemo(
    () =>
      model === null || linkedId === undefined
        ? undefined
        : model.entries.find((entry) => lineId(entry) === linkedId),
    [model, linkedId]
  )
  const selectedId = useMemo(() => {
    const entry =
      selectedKey === null
        ? undefined
        : model?.entries.find((candidate) => candidate.key === selectedKey)
    return entry === undefined ? null : lineId(entry)
  }, [model, selectedKey])
  const linkedMissing =
    !phone && model !== null && linkedId !== undefined && linked === undefined
  const opened = useRef<string | undefined>(undefined)
  const hadSelection = useRef(false)

  useEffect(() => {
    if (linkedId === undefined) {
      opened.current = undefined
      return
    }
    if (phone || model === null || linked === undefined) return
    if (opened.current === linkedId) return
    opened.current = linkedId
    const selection = model.selectionFor(linked.key)
    if (selection !== null) onSelect(selection)
  }, [linkedId, phone, model, linked, onSelect])

  useEffect(() => {
    if (phone) return
    if (selectedKey === null) {
      if (!hadSelection.current) return
      hadSelection.current = false
      if (linkedId !== undefined) onLinkedChange(undefined)
      return
    }
    if (selectedId === null) return
    hadSelection.current = true
    if (selectedId !== linkedId) {
      opened.current = selectedId
      onLinkedChange(selectedId)
    }
  }, [phone, selectedKey, selectedId, linkedId, onLinkedChange])

  return linkedMissing
}
