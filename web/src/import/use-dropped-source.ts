import { useEffect, useEffectEvent, useState } from "react"

import { isEditableTarget } from "@/lib/shortcuts"

function hasFiles(event: DragEvent): boolean {
  return event.dataTransfer?.types.includes("Files") === true
}

export function useDroppedSource(
  onFile: (file: File) => void,
  onText: (text: string) => void
): boolean {
  const [dragging, setDragging] = useState(false)
  const acceptFile = useEffectEvent(onFile)
  const acceptText = useEffectEvent(onText)

  useEffect(() => {
    let depth = 0
    const enter = (event: DragEvent) => {
      if (!hasFiles(event)) return
      depth += 1
      setDragging(true)
    }
    const leave = (event: DragEvent) => {
      if (!hasFiles(event)) return
      depth = Math.max(0, depth - 1)
      if (depth === 0) setDragging(false)
    }
    const over = (event: DragEvent) => {
      if (hasFiles(event)) event.preventDefault()
    }
    const drop = (event: DragEvent) => {
      if (!hasFiles(event)) return
      event.preventDefault()
      depth = 0
      setDragging(false)
      const file = event.dataTransfer?.files[0]
      if (file) acceptFile(file)
    }
    const paste = (event: ClipboardEvent) => {
      if (isEditableTarget(event.target)) return
      const text = event.clipboardData?.getData("text/plain") ?? ""
      if (text.trim().startsWith("{")) acceptText(text)
    }
    window.addEventListener("dragenter", enter)
    window.addEventListener("dragleave", leave)
    window.addEventListener("dragover", over)
    window.addEventListener("drop", drop)
    window.addEventListener("paste", paste)
    return () => {
      window.removeEventListener("dragenter", enter)
      window.removeEventListener("dragleave", leave)
      window.removeEventListener("dragover", over)
      window.removeEventListener("drop", drop)
      window.removeEventListener("paste", paste)
    }
  }, [])

  return dragging
}
