import { useRef, useState, type ChangeEvent } from "react"
import { CircleAlertIcon, FileJsonIcon } from "lucide-react"

import { Button } from "@/components/ui/button"
import { Textarea } from "@/components/ui/textarea"
import { cn } from "@/lib/utils"

import type { Failure } from "./errors"
import type { Source } from "./queries"

type Props = {
  admin: boolean
  fetching: boolean
  source: Source | null
  hint: string
  dragging: boolean
  error: Failure | null
  onFile: (file: File) => void
  onText: (text: string) => void
  onRetry: () => void
}

function FileTile() {
  return (
    <span
      aria-hidden="true"
      className="grid size-9 flex-none place-items-center rounded-lg border"
    >
      <FileJsonIcon className="size-[18px]" />
    </span>
  )
}

function PasteBox({
  admin,
  draft,
  onDraft,
  onPreview,
  onClose,
}: {
  admin: boolean
  draft: string
  onDraft: (text: string) => void
  onPreview: () => void
  onClose: () => void
}) {
  return (
    <div className="flex flex-col gap-3 p-3.5">
      <Textarea
        autoFocus
        rows={12}
        value={draft}
        aria-label={
          admin ? "Grafana dashboard link or JSON" : "Grafana dashboard JSON"
        }
        placeholder={
          admin ? "Paste a dashboard link or its JSON" : '{ "title": ... }'
        }
        className="field-sizing-fixed max-h-80 overflow-auto font-mono text-xs"
        onChange={(event) => onDraft(event.target.value)}
        onKeyDown={(event) => {
          if (event.key === "Escape") {
            event.stopPropagation()
            onClose()
          }
        }}
      />
      <div className="flex gap-2">
        <Button disabled={draft.trim() === ""} onClick={onPreview}>
          Preview
        </Button>
        <Button variant="outline" className="font-normal" onClick={onClose}>
          Cancel
        </Button>
      </div>
    </div>
  )
}

function ChosenSource({
  source,
  hint,
  pasteLabel,
  onChoose,
  onPaste,
}: {
  source: Source
  hint: string
  pasteLabel: string
  onChoose: () => void
  onPaste: () => void
}) {
  return (
    <div className="flex flex-wrap items-center gap-3 p-3.5">
      <FileTile />
      <span className="flex min-w-[180px] flex-1 flex-col gap-0.5">
        <span
          className={cn(
            "break-all",
            source.pasted ? "text-13" : "font-mono text-13"
          )}
        >
          {source.name}
        </span>
        {hint === "" ? null : (
          <span className="text-xs text-muted-foreground">{hint}</span>
        )}
      </span>
      <Button variant="outline" className="font-normal" onClick={onPaste}>
        {pasteLabel}
      </Button>
      <Button variant="outline" className="font-normal" onClick={onChoose}>
        {source.pasted ? "Choose a file" : "Choose another file"}
      </Button>
    </div>
  )
}

function EmptySource({
  dragging,
  pasteLabel,
  onChoose,
  onPaste,
}: {
  dragging: boolean
  pasteLabel: string
  onChoose: () => void
  onPaste: () => void
}) {
  return (
    <div className="flex flex-col items-center gap-3 px-3.5 py-8 text-center">
      <FileTile />
      <p className="text-sm">
        {dragging
          ? "Drop to preview"
          : "Drop a Grafana dashboard or an exported Spec JSON file here"}
      </p>
      <div className="flex flex-wrap justify-center gap-2">
        <Button variant="outline" className="font-normal" onClick={onChoose}>
          Choose file
        </Button>
        <Button variant="outline" className="font-normal" onClick={onPaste}>
          {pasteLabel}
        </Button>
      </div>
    </div>
  )
}

function SourceProblem({
  error,
  above,
  onRetry,
}: {
  error: Failure
  above: boolean
  onRetry: () => void
}) {
  return (
    <div
      className={cn(
        "flex flex-wrap items-center gap-x-3 gap-y-2 px-3.5",
        above ? "pt-3.5" : "pb-3.5"
      )}
    >
      <p role="alert" className="flex items-start gap-2 text-13">
        <CircleAlertIcon
          aria-hidden="true"
          className="mt-0.5 size-3.5 flex-none text-status-critical"
        />
        {error.message}
      </p>
      {error.retry ? (
        <Button variant="outline" size="sm" onClick={onRetry}>
          Try again
        </Button>
      ) : null}
    </div>
  )
}

export function SourceCard({
  admin,
  fetching,
  source,
  hint,
  dragging,
  error,
  onFile,
  onText,
  onRetry,
}: Props) {
  const input = useRef<HTMLInputElement>(null)
  const sourceId = source?.id ?? 0
  const [pasteOver, setPasteOver] = useState<number | null>(null)
  const [closedOver, setClosedOver] = useState<number | null>(null)
  const [draft, setDraft] = useState("")
  const failedPaste =
    source?.pasted === true && error !== null && draft.trim() !== ""
  const pasting =
    pasteOver === sourceId || (failedPaste && closedOver !== sourceId)

  const choose = () => input.current?.click()
  const onChosen = (event: ChangeEvent<HTMLInputElement>) => {
    const file = event.target.files?.[0]
    event.target.value = ""
    if (file) onFile(file)
  }
  const pasteLabel = admin ? "Paste JSON or a link" : "Paste JSON"

  const problem =
    error === null ? null : (
      <SourceProblem error={error} above={pasting} onRetry={onRetry} />
    )

  return (
    <section
      aria-labelledby="import-source"
      data-dragging={dragging || undefined}
      className={cn(
        "rounded-card border bg-background",
        dragging && "border-dashed border-ring bg-ring/5"
      )}
    >
      <div className="border-b px-3.5 py-3">
        <h2 id="import-source" className="text-sm font-semibold">
          Dashboard JSON
        </h2>
      </div>
      <input
        ref={input}
        type="file"
        accept=".json,application/json"
        aria-label="Grafana dashboard file"
        className="sr-only"
        tabIndex={-1}
        onChange={onChosen}
      />
      {pasting ? problem : null}
      {pasting ? (
        <PasteBox
          admin={admin}
          draft={draft}
          onDraft={setDraft}
          onPreview={() => {
            setPasteOver(null)
            onText(draft)
          }}
          onClose={() => {
            setPasteOver(null)
            setClosedOver(sourceId)
          }}
        />
      ) : source === null ? (
        <EmptySource
          dragging={dragging}
          pasteLabel={pasteLabel}
          onChoose={choose}
          onPaste={() => setPasteOver(sourceId)}
        />
      ) : (
        <ChosenSource
          source={source}
          hint={hint}
          pasteLabel={pasteLabel}
          onChoose={choose}
          onPaste={() => setPasteOver(sourceId)}
        />
      )}
      {fetching ? (
        <p role="status" className="px-3.5 pb-3.5 text-13">
          Fetching the dashboard from Grafana...
        </p>
      ) : null}
      {pasting ? null : problem}
    </section>
  )
}
