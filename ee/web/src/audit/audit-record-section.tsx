import { useQuery } from "@tanstack/react-query"

import { ApiError, loadProblemText, problemText } from "@/api/errors"
import { StatusLabel } from "@/components/status-label"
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
  latestCheckpointQuery,
  useVerifyRecord,
  type AuditCheckpoint,
  type AuditVerification,
} from "./queries"

export function AuditRecordSection() {
  const query = useQuery(latestCheckpointQuery())
  const latest = query.data?.checkpoints[0]
  const notIncluded =
    query.error instanceof ApiError && query.error.status === 404
  return (
    <SettingsSection
      title="Audit record"
      description="A signed record of every audit event on this server. A check names the first event that was edited, inserted or deleted."
    >
      <SettingsCard title="Record">
        {query.data !== undefined ? (
          <>
            <SettingsRow label="State">
              {query.data.recording ? (
                <StatusLabel tone="ok">Recording</StatusLabel>
              ) : (
                <StatusLabel tone="none">
                  Off: the server has no signing key
                </StatusLabel>
              )}
            </SettingsRow>
            {latest === undefined ? null : <CheckpointRows latest={latest} />}
          </>
        ) : notIncluded ? (
          <SettingsRow label="State">
            <StatusLabel tone="none">
              Not in this server&apos;s license
            </StatusLabel>
          </SettingsRow>
        ) : query.isError ? (
          <SettingsProblem
            title={couldNotLoad("the audit record")}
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
      {latest === undefined ? null : <VerifyCard />}
    </SettingsSection>
  )
}

function CheckpointRows({ latest }: { latest: AuditCheckpoint }) {
  const saved = `${latest.number}:${latest.hash}`
  return (
    <>
      <SettingsRow label="Events recorded">
        {latest.events.toLocaleString("en-US")}
      </SettingsRow>
      <SettingsRow label="Last signed">
        {formatDateTime(latest.signed_at)}
      </SettingsRow>
      {latest.dropped_before === null ? null : (
        <SettingsRow label="Retention dropped events before">
          {formatDateTime(latest.dropped_before)}
        </SettingsRow>
      )}
      <SettingsRow label="Latest checkpoint" mono copy={saved}>
        {saved}
      </SettingsRow>
    </>
  )
}

function VerifyCard() {
  const verify = useVerifyRecord()
  return (
    <SettingsCard
      title="Check the record"
      hint="Compares every audit event with the record. Copy the latest checkpoint to a place outside this server, or a cut at the end of the record stays unseen."
      action={
        <Button
          variant="outline"
          size="sm"
          disabled={verify.isPending}
          focusableWhenDisabled
          aria-busy={verify.isPending}
          onClick={() => verify.mutate()}
        >
          {verify.isPending ? "Checking..." : "Check now"}
        </Button>
      }
    >
      {verify.isError ? (
        <div className="p-4">
          <Alert variant="destructive">
            <AlertTitle>The check did not finish</AlertTitle>
            <AlertDescription>{problemText(verify.error)}</AlertDescription>
          </Alert>
        </div>
      ) : null}
      {verify.isSuccess ? <Result found={verify.data} /> : null}
    </SettingsCard>
  )
}

function Result({ found }: { found: AuditVerification }) {
  const count = (n: number) => n.toLocaleString("en-US")
  return (
    <>
      <SettingsRow label="Result">
        <StatusLabel tone={found.intact ? "ok" : "critical"}>
          {found.problem === null
            ? "Nothing was changed"
            : `Changed: ${found.problem.message}`}
        </StatusLabel>
      </SettingsRow>
      <SettingsRow label="Events compared">{count(found.events)}</SettingsRow>
      <SettingsRow label="Dropped by retention">
        {count(found.dropped)}
      </SettingsRow>
      <SettingsRow label="Not recorded yet">
        {count(found.unrecorded)}
      </SettingsRow>
      <SettingsRow label="Recorded late">
        {found.late.length === 0 ? (
          "Never"
        ) : (
          <ul className="flex flex-col gap-1">
            {found.late.map(({ from, to }) => (
              <li key={from}>
                {formatDateTime(from)} to{" "}
                {to === null ? "now" : formatDateTime(to)}
              </li>
            ))}
          </ul>
        )}
      </SettingsRow>
    </>
  )
}
