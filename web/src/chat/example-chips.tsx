import { roleAtLeast } from "@/lib/roles"
import { useState } from "react"
import { useQuery } from "@tanstack/react-query"
import { useRouteContext } from "@tanstack/react-router"

import { draftOf, type ScopeDraft } from "@/scope/scope"
import { suggestionsQuery } from "@/scope/queries"
import { followUpQuestions, signalReadOf } from "./start-model"
import { Button } from "@/components/ui/button"
import { agentZone } from "@/lib/preferences"

import type { Example } from "./examples"
import { useChooseExample } from "./use-choose-example"
import { useExamples } from "./use-examples"

function useScopeSuggestions(
  scope: ScopeDraft,
  admin: boolean,
  wanted: boolean
) {
  const read = signalReadOf(scope, admin)
  const suggested = useQuery({
    ...suggestionsQuery(read ?? {}),
    enabled: wanted && read !== null,
  })
  return !wanted || read === null ? [] : (suggested.data?.suggestions ?? [])
}

export function ExampleChips({
  questionsOnly = false,
  label = "Example prompts",
  onChoose,
  disabled = false,
  scope,
}: {
  questionsOnly?: boolean
  label?: string
  onChoose?: (example: Example) => void
  disabled?: boolean
  scope?: ScopeDraft | undefined
}) {
  const source = useExamples()
  const { principal } = useRouteContext({ from: "/_authed" })
  const [workspace] = useState(() => draftOf(null, agentZone(undefined)))
  const draft = scope ?? workspace
  const suggested = useScopeSuggestions(
    draft,
    roleAtLeast(principal.role, "admin"),
    source.agentReady && questionsOnly
  )
  const { choose, pending } = useChooseExample()
  const questions = followUpQuestions(suggested)
  const fallback = questionsOnly ? source.questions : source.examples
  const shown = questionsOnly && questions.length > 0 ? questions : fallback
  if (!source.agentReady) return null
  if (shown.length === 0) return null

  return (
    <div role="group" aria-label={label} className="flex flex-wrap gap-1.5">
      {shown.map((example) => (
        <Button
          key={example.label}
          type="button"
          variant="outline"
          size="sm"
          className="font-normal narrow:h-11"
          disabled={pending || disabled}
          onClick={() => (onChoose ?? choose)(example)}
        >
          {example.label}
        </Button>
      ))}
    </div>
  )
}
