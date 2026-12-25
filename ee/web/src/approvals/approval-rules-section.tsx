import { useState } from "react"
import { useQuery } from "@tanstack/react-query"
import { toast } from "sonner"

import { ApiError, loadProblemText, problemText } from "@/api/errors"
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert"
import { Button } from "@/components/ui/button"
import { Skeleton } from "@/components/ui/skeleton"
import { couldNotLoad } from "@/lib/copy"
import { formatDateTime } from "@/lib/time"
import {
  SettingsCard,
  SettingsProblem,
  SettingsRow,
} from "@/settings/settings-card"
import { SettingsSection } from "@/settings/settings-section"

import {
  approvalRulesQuery,
  useSaveApprovalRules,
  type ApprovalRule,
  type ApprovalRules,
} from "./queries"
import { RuleFields } from "./rule-fields"

const maxRules = 50

const newRule: ApprovalRule = {
  source: null,
  only_destructive: false,
  approvers: 2,
  user_group_ids: [],
  not_requester: false,
}

export function ApprovalRulesSection() {
  const query = useQuery(approvalRulesQuery())
  return (
    <SettingsSection
      title="Action approvals"
      description="Which users approve an action before it runs. An action needs the approvals of every rule that covers it. One that no rule covers needs one approval."
    >
      {query.data !== undefined ? (
        <RulesCard
          key={query.data.revision}
          stored={query.data}
          onReload={() => void query.refetch()}
        />
      ) : (
        <SettingsCard title="Rules">
          {query.isError ? (
            <SettingsProblem
              title={couldNotLoad("the approval rules")}
              detail={loadProblemText(query.error)}
              retrying={query.isFetching}
              onRetry={() => void query.refetch()}
            />
          ) : (
            <SettingsRow label="Loading">
              <Skeleton className="h-4 w-32" />
            </SettingsRow>
          )}
        </SettingsCard>
      )}
    </SettingsSection>
  )
}

function RulesCard({
  stored,
  onReload,
}: {
  stored: ApprovalRules
  onReload: () => void
}) {
  const save = useSaveApprovalRules()
  const [draft, setDraft] = useState(() =>
    stored.rules.map((rule, key) => ({ key, rule }))
  )
  const rules = draft.map(({ rule }) => rule)
  const unchanged = JSON.stringify(rules) === JSON.stringify(stored.rules)
  const add = () =>
    setDraft([
      ...draft,
      { key: Math.max(-1, ...draft.map(({ key }) => key)) + 1, rule: newRule },
    ])
  return (
    <SettingsCard
      title="Rules"
      hint={
        stored.updated_at === null
          ? "Requests that wait for approval follow a change at once."
          : `Changed by ${stored.updated_by ?? "a user"} on ${formatDateTime(stored.updated_at)}. Requests that wait for approval follow a change at once.`
      }
      action={
        <Button
          variant="outline"
          size="sm"
          className="narrow:h-11"
          disabled={draft.length >= maxRules}
          onClick={add}
        >
          Add a rule
        </Button>
      }
    >
      {draft.length === 0 ? (
        <p className="px-4 py-3.5 text-13 text-muted-foreground">
          No rules. Every action needs one approval.
        </p>
      ) : (
        <ol>
          {draft.map(({ key, rule }, at) => (
            <li key={key} className="border-t px-4 py-3.5 first:border-t-0">
              <RuleFields
                name={`Rule ${at + 1}`}
                rule={rule}
                onChange={(next) =>
                  setDraft(
                    draft.map((one) =>
                      one.key === key ? { key, rule: next } : one
                    )
                  )
                }
                onRemove={() =>
                  setDraft(draft.filter((one) => one.key !== key))
                }
              />
            </li>
          ))}
        </ol>
      )}
      {save.isError ? (
        <div className="border-t p-4">
          <SaveProblem error={save.error} onReload={onReload} />
        </div>
      ) : null}
      <div className="flex justify-end border-t px-4 py-3">
        <Button
          size="sm"
          className="narrow:h-11"
          disabled={unchanged || save.isPending}
          focusableWhenDisabled
          aria-busy={save.isPending}
          onClick={() =>
            save.mutate(
              { revision: stored.revision, rules },
              { onSuccess: () => toast.success("Saved the approval rules") }
            )
          }
        >
          {save.isPending ? "Saving..." : "Save rules"}
        </Button>
      </div>
    </SettingsCard>
  )
}

function SaveProblem({
  error,
  onReload,
}: {
  error: unknown
  onReload: () => void
}) {
  const changed = error instanceof ApiError && error.code === "rules_changed"
  return (
    <Alert variant="destructive">
      <AlertTitle>The rules were not saved</AlertTitle>
      <AlertDescription>
        {changed ? (
          <>
            Someone changed the rules since you opened them. Loading them drops
            your changes.
            <Button
              variant="outline"
              size="sm"
              className="mt-2 narrow:h-11"
              onClick={onReload}
            >
              Load the current rules
            </Button>
          </>
        ) : (
          problemText(error, {
            codes: {
              not_licensed: (refused) => refused.message,
              license_read_only: (refused) => refused.message,
              invalid_request: (refused) => refused.message,
            },
          })
        )}
      </AlertDescription>
    </Alert>
  )
}
