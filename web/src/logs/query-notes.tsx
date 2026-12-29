import { StatusLabel } from "@/components/status-label"
import { Button } from "@/components/ui/button"
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from "@/components/ui/tooltip"
import { languageReference } from "@/datasources/sources"
import type { LintResult } from "@/query-editor/server-lint"

import { equivalentField, withRenamedField, withoutField } from "./builder"
import { typeName } from "./datasource-picker"
import type { QueryProblem } from "./query-problem"
import { useLogsWorkspace } from "./workspace"

const unknownFieldMessage = /^unknown field "([^"]*)"/

export function ProblemCaret({ problem }: { problem: QueryProblem }) {
  const { datasource } = useLogsWorkspace()
  return (
    <div role="status" className="flex flex-col gap-0.5">
      <pre className="m-0 font-mono text-xs text-destructive">
        {problem.caret}
      </pre>
      <p className="text-xs text-muted-foreground">
        Nothing ran. Checked by the KQL parser before{" "}
        {typeName(datasource.type)} is asked
      </p>
    </div>
  )
}

export function DiscoverNote({
  note,
  onDismiss,
}: {
  note: string
  onDismiss: () => void
}) {
  return (
    <p
      role="status"
      className="flex items-center gap-2 text-xs text-muted-foreground"
    >
      {note}
      <Button type="button" variant="link" size="xs" onClick={onDismiss}>
        Dismiss
      </Button>
    </p>
  )
}

export function LanguageReference() {
  const { datasource } = useLogsWorkspace()
  const reference = languageReference("logs", datasource)
  if (reference === null) return null
  return (
    <a
      href={reference.url}
      target="_blank"
      rel="noreferrer"
      className="self-start text-xs underline underline-offset-3"
    >
      {reference.label}
    </a>
  )
}

export function UnknownFields({
  lint,
  completionNames,
}: {
  lint: LintResult | null
  completionNames: readonly string[] | undefined
}) {
  const { datasource, draft, setDraft } = useLogsWorkspace()
  const unknownFields =
    lint?.status === "ok" && lint.query === draft
      ? lint.items.flatMap((item) => {
          const field = unknownFieldMessage.exec(item.message)?.[1]
          return field === undefined ? [] : [field]
        })
      : []

  return unknownFields.map((field) => (
    <UnknownField
      key={field}
      field={field}
      index={datasource.index}
      onRemove={() => {
        const next = withoutField(draft, field)
        if (next !== null) setDraft(next)
      }}
      removable={withoutField(draft, field) !== null}
      replacement={
        withoutField(draft, field) === null
          ? null
          : equivalentField(field, completionNames ?? [])
      }
      onReplace={(name) => {
        const next = withRenamedField(draft, field, name)
        if (next !== null) setDraft(next)
      }}
    />
  ))
}

function UnknownField({
  field,
  index,
  removable,
  onRemove,
  replacement,
  onReplace,
}: {
  field: string
  index: string | undefined
  removable: boolean
  onRemove: () => void
  replacement: string | null
  onReplace: (name: string) => void
}) {
  return (
    <p className="flex flex-wrap items-center gap-2 text-xs">
      <StatusLabel tone="warning">
        {field} is not in the {index ?? "data view"} mapping
      </StatusLabel>
      {replacement === null ? null : (
        <Button
          type="button"
          variant="link"
          size="xs"
          onClick={() => onReplace(replacement)}
        >
          Use {replacement}
        </Button>
      )}
      {removable ? (
        <Tooltip>
          <TooltipTrigger
            render={
              <Button
                type="button"
                variant="link"
                size="xs"
                onClick={onRemove}
              />
            }
          >
            Remove this clause
          </TooltipTrigger>
          <TooltipContent>Removes every clause on {field}</TooltipContent>
        </Tooltip>
      ) : null}
    </p>
  )
}
