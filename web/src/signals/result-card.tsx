import { useRef, useState } from "react"
import { Link } from "@tanstack/react-router"
import { BookmarkIcon, DatabaseIcon, ExternalLinkIcon } from "lucide-react"

import { CopyButton } from "@/components/copy-button"
import { buttonVariants, Button } from "@/components/ui/button"
import { cn } from "@/lib/utils"
import { SaveSearchDialog } from "@/saved-searches/save-search-dialog"
import type { SearchDraft } from "@/saved-searches/draft"

import { AddToDashboard } from "./add-to-dashboard"
import { useDatasourceName } from "./datasource-name"
import {
  epoch,
  explorerLink,
  foundNothing,
  languageLabel,
  openLabel,
  summaryLine,
  type ExplorerOrigin,
  type RunResult,
} from "./result-model"
import { ResultSnapshot } from "./result-snapshot"
import { signalWord } from "./signal"

export function searchDraft(result: RunResult): SearchDraft {
  return {
    kind: result.signal,
    datasource_uid: result.datasource_uid,
    query: result.query,
    from: epoch(result.from) ?? result.from,
    to: epoch(result.to) ?? result.to,
  }
}

function CodeStrip({ result }: { result: RunResult }) {
  const source = useDatasourceName(result.datasource_uid)
  return (
    <div className="flex min-w-0 items-center gap-2 border-b bg-canvas px-3 py-2">
      <span className="flex-none text-11 font-semibold text-primary">
        {languageLabel(result.language)}
      </span>
      <code className="min-w-0 flex-1 truncate font-mono text-xs">
        {result.query}
      </code>
      <span className="inline-flex flex-none items-center gap-1 text-xs text-muted-foreground">
        <DatabaseIcon aria-hidden="true" className="size-3" />
        {source}
      </span>
      <CopyButton
        text={result.query}
        label="Copy query"
        variant="ghost"
        size="icon-xs"
      />
    </div>
  )
}

function EmptyResult({
  result,
  origin,
}: {
  result: RunResult
  origin: ExplorerOrigin | null
}) {
  const source = useDatasourceName(result.datasource_uid)
  return (
    <section
      aria-label={`${languageLabel(result.language)} result`}
      className="flex min-w-0 items-center gap-2 text-13 text-muted-foreground"
    >
      <span className="flex-none">No matches in {source}</span>
      <code title={result.query} className="min-w-0 truncate font-mono text-xs">
        {result.query}
      </code>
      <Link
        {...explorerLink(result, origin)}
        className="flex-none underline underline-offset-3 hover:text-foreground"
      >
        Open in {signalWord(result.signal)}
      </Link>
    </section>
  )
}

export function ResultCard(props: {
  result: RunResult
  origin: ExplorerOrigin | null
}) {
  return foundNothing(props.result) ? (
    <EmptyResult {...props} />
  ) : (
    <FullResult {...props} />
  )
}

function FullResult({
  result,
  origin,
}: {
  result: RunResult
  origin: ExplorerOrigin | null
}) {
  const [saving, setSaving] = useState(false)
  const saveTrigger = useRef<HTMLButtonElement>(null)
  return (
    <section
      aria-label={`${languageLabel(result.language)} result`}
      className="@container/result overflow-hidden rounded-card border bg-card"
    >
      <CodeStrip result={result} />
      <p className="px-3 pt-2.5 pb-1 text-xs text-muted-foreground">
        {summaryLine(result)}
      </p>
      <ResultSnapshot result={result} />
      <div className="flex flex-wrap items-center gap-1.5 border-t px-3 py-2">
        <Link
          {...explorerLink(result, origin)}
          className={cn(buttonVariants({ variant: "outline", size: "sm" }))}
        >
          <ExternalLinkIcon aria-hidden="true" />
          {openLabel(result)}
        </Link>
        <Button
          ref={saveTrigger}
          type="button"
          variant="ghost"
          size="sm"
          onClick={() => setSaving(true)}
        >
          <BookmarkIcon aria-hidden="true" />
          Save search
        </Button>
        {result.signal === "metrics" ? (
          <AddToDashboard result={result} />
        ) : null}
      </div>
      <SaveSearchDialog
        draft={searchDraft(result)}
        open={saving}
        onOpenChange={setSaving}
        finalFocus={() => saveTrigger.current ?? true}
      />
    </section>
  )
}
