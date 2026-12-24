import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert"
import { Button } from "@/components/ui/button"
import { kqlReferenceUrl } from "@/datasources/sources"

import { rowsOf } from "./builder"
import { defaultLanguage, withForm } from "./query-form"
import type { QueryProblem } from "./query-problem"
import { useLogsWorkspace } from "./workspace"

const noModelText = "Add a model key to ask in plain language"

export function QueryProblemCard({
  problem,
  text,
  agentAvailable,
  onFixWithAsk,
}: {
  problem: QueryProblem
  text: string
  agentAvailable: boolean
  onFixWithAsk: (question: string) => void
}) {
  const { datasource, setDraft, run, setMode } = useLogsWorkspace()
  const { fix } = problem
  const builderText = fix?.text ?? text

  function apply(next: string) {
    setDraft(next)
    run(next)
  }

  return (
    <Alert variant="destructive">
      <AlertTitle>This query could not be read, so it did not run</AlertTitle>
      <AlertDescription className="flex flex-col items-start gap-2">
        <p>{problem.headline}</p>
        <p className="text-muted-foreground">{problem.explanation}</p>
        <div className="flex flex-wrap items-center gap-2">
          {fix === null ? null : (
            <Button type="button" size="xs" onClick={() => apply(fix.text)}>
              {fix.label}: {fix.text}
            </Button>
          )}
          {problem.luceneSwitch ? (
            <Button
              type="button"
              variant="outline"
              size="xs"
              onClick={() =>
                apply(withForm(text, "lucene", defaultLanguage(datasource)))
              }
            >
              Switch to Lucene
            </Button>
          ) : null}
          <Button
            type="button"
            variant="outline"
            size="xs"
            aria-disabled={!agentAvailable || undefined}
            title={agentAvailable ? undefined : noModelText}
            onClick={() => {
              if (agentAvailable) onFixWithAsk(`Fix this KQL: ${text}`)
            }}
          >
            Rewrite with a query
          </Button>
          <Button
            type="button"
            variant="outline"
            size="xs"
            disabled={rowsOf(builderText) === null}
            onClick={() => {
              setDraft(builderText)
              setMode("builder")
            }}
          >
            Open in the builder
          </Button>
          <a
            href={kqlReferenceUrl}
            target="_blank"
            rel="noreferrer"
            className="text-xs underline underline-offset-3"
          >
            KQL reference
          </a>
        </div>
      </AlertDescription>
    </Alert>
  )
}
