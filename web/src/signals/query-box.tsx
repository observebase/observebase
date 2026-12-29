import { useState, type KeyboardEvent } from "react"
import { useNavigate } from "@tanstack/react-router"

import type { ScopeDraft } from "@/scope/scope"
import {
  ComposerSendButton,
  composerFrameClass,
  composerFullTextClass,
  composerTextareaClass,
} from "@/conversation/composer-parts"
import { recentSources } from "@/datasources/datasource-memory"
import type { DatasourceStatus } from "@/datasources/queries"
import { defaultSource, exploreLink } from "@/datasources/sources"
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select"
import { cn } from "@/lib/utils"

import { queryLanguage } from "./query-language"
import { languageLabel, type Signal } from "./signal"

export const dockRows = 3

const examples: Record<string, string> = {
  loki: '{service="checkout"} |= "error"',
  elasticsearch: "level:error AND service:checkout",
  opensearch: "level:error AND service:checkout",
  tempo: '{ resource.service.name = "checkout" && duration > 2s }',
  jaeger: "service=checkout error=true",
  prometheus: 'sum(rate(http_requests_total{service="checkout"}[5m]))',
}

function exampleFor(signal: Signal, type: string): string {
  if (type === "clickhouse") {
    return signal === "traces"
      ? "SELECT * FROM otel_traces LIMIT 100"
      : "SELECT * FROM otel_logs LIMIT 100"
  }
  return examples[type] ?? ""
}

export function QueryBox({
  signal,
  sources,
  scope,
}: {
  signal: Signal
  sources: readonly DatasourceStatus[]
  scope: ScopeDraft
}) {
  const navigate = useNavigate()
  const [text, setText] = useState("")
  const [picked, setPicked] = useState<string | null>(null)
  const chosen = sources.find((source) => source.uid === picked)
  const scopeUids = new Set(scope.datasourceUids)
  const scoped = sources.filter((source) => scopeUids.has(source.uid))
  const source =
    chosen ??
    defaultSource(
      signal,
      scoped.length === 0 ? sources : scoped,
      recentSources(signal)
    )
  const empty = text.trim() === ""
  const language =
    source === undefined
      ? null
      : languageLabel(queryLanguage(signal, source, ""))

  function run() {
    if (empty || source === undefined) return
    void navigate(
      exploreLink(signal, source.uid, {
        q: text.trim(),
        from: scope.from,
        to: scope.to,
      })
    )
  }

  function onKeyDown(event: KeyboardEvent<HTMLTextAreaElement>) {
    if (
      event.key !== "Enter" ||
      event.shiftKey ||
      event.nativeEvent.isComposing
    ) {
      return
    }
    event.preventDefault()
    run()
  }

  return (
    <form
      aria-label="Run a query"
      data-size="full"
      onSubmit={(event) => {
        event.preventDefault()
        run()
      }}
      className={composerFrameClass}
    >
      <textarea
        aria-label="Query"
        value={text}
        rows={dockRows}
        placeholder={
          source === undefined ? "" : exampleFor(signal, source.type)
        }
        spellCheck={false}
        onChange={(event) => setText(event.target.value)}
        onKeyDown={onKeyDown}
        className={cn(
          composerTextareaClass,
          composerFullTextClass,
          "max-h-60 font-mono"
        )}
      />
      <div className="flex flex-wrap items-center gap-x-2 gap-y-1 pt-1 pr-2 pb-2 pl-3">
        <Select
          items={sources.map((candidate) => ({
            value: candidate.uid,
            label: candidate.name,
          }))}
          value={source?.uid ?? null}
          onValueChange={(next) => setPicked(next)}
        >
          <SelectTrigger
            size="sm"
            aria-label="Source"
            className="h-6 w-fit py-0 text-xs"
          >
            <SelectValue placeholder="No source" />
          </SelectTrigger>
          <SelectContent alignItemWithTrigger={false} align="start" side="top">
            {sources.map((candidate) => (
              <SelectItem key={candidate.uid} value={candidate.uid}>
                {candidate.name}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
        {language === null ? null : (
          <span className="text-xs text-muted-foreground">{language}</span>
        )}
        <span className="flex-1" />
        <ComposerSendButton
          label="Run query"
          empty={empty}
          disabled={empty || source === undefined}
          busy={false}
        />
      </div>
    </form>
  )
}
