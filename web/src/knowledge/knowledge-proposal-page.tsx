import { useState, type ReactNode } from "react"
import { useQuery } from "@tanstack/react-query"
import { Link, useNavigate } from "@tanstack/react-router"
import { LoaderCircleIcon } from "lucide-react"
import { toast } from "sonner"

import { ApiError, loadProblemText, problemText } from "@/api/errors"
import { AuthorMark } from "@/components/author-mark"
import { BylineName } from "@/components/byline-name"
import { LoadProblem } from "@/components/load-problem"
import { MoreActions } from "@/components/more-actions"
import { PageHeader } from "@/components/page-header"
import { RelativeTime } from "@/components/relative-time"
import { Alert, AlertDescription } from "@/components/ui/alert"
import { Button } from "@/components/ui/button"
import { useDisabledReason } from "@/components/ui/disabled-reason"
import { DropdownMenuLinkItem } from "@/components/ui/dropdown-menu"
import { RadioGroup, RadioGroupItem } from "@/components/ui/radio-group"
import { Skeleton } from "@/components/ui/skeleton"
import { actingLine, markOf } from "@/lib/author"
import { couldNotLoad } from "@/lib/copy"
import { useDocumentTitle } from "@/lib/document-title"
import { knowledgeLink } from "@/lib/links"
import { mergeProblems } from "@/proposals/merge-problem"
import { DiscardButton } from "@/proposals/proposal-actions"
import { anyProposalQuery } from "@/proposals/queries"

import {
  choicesFor,
  fieldText,
  fieldValue,
  kindText,
  knowledgeFields,
  proposalStateText,
  type Picks,
} from "./entry"
import { KnowledgeNotFound } from "./knowledge-entry-page"
import { KnowledgeText, TextDiff } from "./knowledge-text"
import {
  useMergeKnowledge,
  type KnowledgeContent,
  type KnowledgeField,
  type KnowledgeProposal,
} from "./queries"
import { useKnowledgeLive } from "./use-knowledge-live"

const sides = [
  { value: "ours", label: "Keep the entry's" },
  { value: "theirs", label: "Take this suggestion's" },
] as const

function Field({ label, children }: { label: string; children: ReactNode }) {
  return (
    <section aria-label={label} className="flex flex-col gap-2">
      <h2 className="text-13 font-medium">{label}</h2>
      {children}
    </section>
  )
}

function Conflict({
  field,
  current,
  value,
  disabled,
  onPick,
}: {
  field: KnowledgeField
  current: KnowledgeContent
  value: Picks[KnowledgeField]
  disabled: boolean
  onPick: (take: "ours" | "theirs") => void
}) {
  const label = fieldText[field]
  return (
    <div className="flex flex-col gap-2 rounded-card border border-dashed p-3">
      <p className="text-13">The entry changed here too. It now says:</p>
      <p className="max-h-48 overflow-y-auto text-13 wrap-anywhere whitespace-pre-wrap text-muted-foreground">
        {fieldValue(current, field) || "None"}
      </p>
      <RadioGroup
        aria-label={`${label}: which one to keep`}
        value={value ?? ""}
        disabled={disabled}
        onValueChange={(next) => {
          const side = sides.find((known) => known.value === next)
          if (side !== undefined) onPick(side.value)
        }}
      >
        {sides.map((side) => (
          <label
            key={side.value}
            className="flex items-center gap-2 text-13 narrow:min-h-11"
          >
            <RadioGroupItem value={side.value} />
            {side.label}
          </label>
        ))}
      </RadioGroup>
    </div>
  )
}

function NewEntry({ entry }: { entry: KnowledgeContent }) {
  const services = fieldValue(entry, "services")
  return (
    <>
      <Field label="Kind">
        <p className="text-13">{kindText[entry.kind]}</p>
      </Field>
      {services === "" ? null : (
        <Field label="Services">
          <p className="text-13 wrap-anywhere">{services}</p>
        </Field>
      )}
      <Field label="Text">
        <KnowledgeText body={entry.body} />
      </Field>
    </>
  )
}

function ProposalFacts({
  proposal,
  canMerge,
}: {
  proposal: KnowledgeProposal
  canMerge: boolean
}) {
  const { actor } = proposal
  return (
    <div className="flex flex-col gap-1.5">
      <div className="flex items-center gap-2 text-13">
        <AuthorMark mark={markOf(actor)} size={24} />
        <BylineName
          name={actor.label}
          acting={actingLine(actor)}
          className="font-medium"
        />
        <span className="text-muted-foreground">
          <RelativeTime iso={proposal.created_at} />
        </span>
      </div>
      <p className="text-13 text-muted-foreground">
        {proposalStateText(proposal)}
      </p>
      {proposal.close_reason === null ? null : (
        <p className="text-13 wrap-anywhere">Reason: {proposal.close_reason}</p>
      )}
      {proposal.state === "open" && !canMerge ? (
        <p className="text-xs text-muted-foreground">
          Only a user who can edit knowledge can merge a suggestion.
        </p>
      ) : null}
    </div>
  )
}

function LoadedProposal({ proposal }: { proposal: KnowledgeProposal }) {
  useDocumentTitle(`${proposal.title} - Knowledge - Observebase`)
  const navigate = useNavigate()
  const merge = useMergeKnowledge(proposal.id)
  const shown = `${proposal.revision}/${proposal.latest_version}`
  const [picked, setPicked] = useState<{ shown: string; picks: Picks }>()
  const picks = picked?.shown === shown ? picked.picks : {}
  const [problem, setProblem] = useState<string | null>(null)
  const { base, current } = proposal
  const choices = choicesFor(proposal.conflicts, picks)
  const hint =
    choices === null ? "Choose which one to keep for each conflict first" : null
  const why = useDisabledReason(hint)
  const canMerge = proposal.allowed_actions.includes("merge")
  const changedFields = new Set(proposal.changed)
  const conflicts = new Set(proposal.conflicts)
  const changed = knowledgeFields.filter((field) => changedFields.has(field))

  function submit() {
    if (choices === null || merge.isPending) return
    setProblem(null)
    merge.mutate(
      { revision: proposal.revision, choices },
      {
        onSuccess: (merged) => {
          toast.success(`Merged ${proposal.title}`)
          if (merged.kind === "knowledge" && merged.knowledge_id !== null) {
            void navigate(knowledgeLink(merged.knowledge_id))
          }
        },
        onError: (error) =>
          setProblem(
            problemText(error, {
              codes: {
                ...mergeProblems.codes,
                version_conflict:
                  "The entry changed while merging. Review the conflicts and merge again.",
              },
            })
          ),
      }
    )
  }

  return (
    <>
      <PageHeader
        title={proposal.title}
        actions={
          <>
            {proposal.allowed_actions.includes("discard") ? (
              <DiscardButton proposalId={proposal.id} onStale={setProblem} />
            ) : null}
            {canMerge ? (
              <Button
                aria-disabled={hint !== null || undefined}
                aria-busy={merge.isPending || undefined}
                className="aria-disabled:pointer-events-auto aria-disabled:cursor-default aria-disabled:hover:bg-primary"
                {...why.props}
                onClick={submit}
              >
                {merge.isPending ? (
                  <LoaderCircleIcon
                    aria-hidden="true"
                    className="motion-safe:animate-spin"
                  />
                ) : null}
                Merge
              </Button>
            ) : null}
            {proposal.knowledge_id === null ? null : (
              <MoreActions>
                <DropdownMenuLinkItem
                  render={<Link {...knowledgeLink(proposal.knowledge_id)} />}
                >
                  Open entry
                </DropdownMenuLinkItem>
              </MoreActions>
            )}
          </>
        }
      />
      <div className="flex flex-col gap-6">
        <ProposalFacts proposal={proposal} canMerge={canMerge} />
        {problem === null ? null : (
          <Alert variant="destructive">
            <AlertDescription>{problem}</AlertDescription>
          </Alert>
        )}
        {canMerge ? why.hint : null}
        {proposal.summary === proposal.title ? null : (
          <p className="text-sm wrap-anywhere">{proposal.summary}</p>
        )}
        {base === null ? (
          <NewEntry entry={proposal.entry} />
        ) : (
          changed.map((field) => (
            <Field key={field} label={fieldText[field]}>
              <TextDiff
                from={fieldValue(base, field)}
                to={fieldValue(proposal.entry, field)}
              />
              {current !== null && conflicts.has(field) ? (
                <Conflict
                  field={field}
                  current={current}
                  value={picks[field]}
                  disabled={merge.isPending || !canMerge}
                  onPick={(take) =>
                    setPicked({ shown, picks: { ...picks, [field]: take } })
                  }
                />
              ) : null}
            </Field>
          ))
        )}
      </div>
    </>
  )
}

export function KnowledgeProposalPage({ proposalId }: { proposalId: string }) {
  useKnowledgeLive()
  const query = useQuery(anyProposalQuery(proposalId))
  const missing = query.error instanceof ApiError && query.error.status === 404
  if (missing || query.data?.kind === "dashboard") {
    return <KnowledgeNotFound what="suggestion" />
  }
  if (query.data !== undefined) return <LoadedProposal proposal={query.data} />
  if (query.isError) {
    return (
      <LoadProblem
        title={couldNotLoad("this suggestion")}
        detail={loadProblemText(query.error)}
        retrying={query.isFetching}
        onRetry={() => void query.refetch()}
      />
    )
  }
  return <Skeleton aria-busy="true" className="h-48 rounded-card" />
}
