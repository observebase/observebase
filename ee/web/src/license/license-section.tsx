import { useRef, type ChangeEvent } from "react"
import { useQuery } from "@tanstack/react-query"
import { useRouteContext } from "@tanstack/react-router"
import { toast } from "sonner"

import { loadProblemText, problemText } from "@/api/errors"
import { StatusLabel, type StatusTone } from "@/components/status-label"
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
  licenseQuery,
  useLoadLicense,
  type License,
  type LicenseStatus,
} from "./queries"
import { ReviewUsers } from "./review-users"
import { UsageCard } from "./usage-card"

const states: Record<
  LicenseStatus["state"],
  { tone: StatusTone; text: string }
> = {
  unlicensed: { tone: "none", text: "No license" },
  active: { tone: "ok", text: "Active" },
  ended: { tone: "critical", text: "Ended" },
  refused: { tone: "critical", text: "Withdrawn" },
}

const featureNames: Readonly<Record<string, string>> = {
  workspaces: "Several workspaces",
  audit_record: "Audit record and auditor role",
  saml: "SAML sign-in",
  datasource_access: "Datasource access by user group",
  scim: "SCIM provisioning",
  action_approvals: "Approval rules for actions",
}

const sourceNames: Record<License["source"], string> = {
  file: "The file in OBSERVEBASE_LICENSE_FILE",
  upload: "Loaded in Settings",
}

function featureName(feature: string): string {
  return featureNames[feature] ?? `${feature} (not in this version)`
}

export function LicenseSection() {
  const { principal } = useRouteContext({ from: "/_authed" })
  const query = useQuery(licenseQuery())
  return (
    <SettingsSection
      title="License"
      description="The Enterprise license of this install. The server checks it here and never contacts Observebase."
    >
      {query.data?.notices.map((notice) => (
        <Alert key={notice.code + notice.what}>
          <AlertTitle>{notice.what}</AlertTitle>
          <AlertDescription>
            <p>{notice.fix}</p>
            {notice.code === "over_limit" ? <ReviewUsers /> : null}
          </AlertDescription>
        </Alert>
      ))}
      {query.data !== undefined ? (
        <LicenseCards status={query.data} />
      ) : query.isError ? (
        <SettingsCard title="License in use">
          <SettingsProblem
            title={couldNotLoad("the license")}
            detail={loadProblemText(query.error)}
            retrying={query.isFetching}
            onRetry={() => void query.refetch()}
          />
        </SettingsCard>
      ) : (
        <Skeleton className="h-40 w-full" />
      )}
      <UsageCard limit={query.data?.license?.accounts} />
      {principal.install_superuser === true ? <LoadLicense /> : null}
    </SettingsSection>
  )
}

function LicenseCards({ status }: { status: LicenseStatus }) {
  const { tone, text } = states[status.state]
  return (
    <>
      <SettingsCard title="License in use">
        <SettingsRow label="State">
          <StatusLabel tone={tone}>{text}</StatusLabel>
        </SettingsRow>
        {status.license === null ? (
          <SettingsRow label="Included">
            Everything in the open edition, with one workspace
          </SettingsRow>
        ) : (
          <LicenseRows license={status.license} />
        )}
      </SettingsCard>
      {status.next === null ? null : (
        <SettingsCard title="Next license" hint="Takes over on its start date.">
          <LicenseRows license={status.next} />
        </SettingsCard>
      )}
    </>
  )
}

function LicenseRows({ license }: { license: License }) {
  return (
    <>
      <SettingsRow label="Customer">{license.customer}</SettingsRow>
      <SettingsRow label="Type">{license.trial ? "Trial" : "Paid"}</SettingsRow>
      <SettingsRow label="Starts">
        {formatDateTime(license.starts_at)}
      </SettingsRow>
      <SettingsRow label="Ends">{formatDateTime(license.ends_at)}</SettingsRow>
      <SettingsRow label="Accounts">
        Up to {license.accounts.toLocaleString("en-US")}
      </SettingsRow>
      <SettingsRow label="Features">
        {license.features.map(featureName).join(", ")}
      </SettingsRow>
      <SettingsRow label="Source">{sourceNames[license.source]}</SettingsRow>
      <SettingsRow label="License ID" mono copy={license.id}>
        {license.id}
      </SettingsRow>
    </>
  )
}

function LoadLicense() {
  const input = useRef<HTMLInputElement>(null)
  const load = useLoadLicense()

  function onChosen(event: ChangeEvent<HTMLInputElement>) {
    const chosen = event.target.files?.[0]
    event.target.value = ""
    if (chosen === undefined) return
    load.mutate(chosen, {
      onSuccess: () => toast.success("Loaded the license"),
    })
  }

  return (
    <SettingsCard
      title="Load a license"
      hint="A file that is not valid changes nothing, and the license in use stays."
      action={
        <>
          <input
            ref={input}
            type="file"
            accept=".json,application/json"
            aria-label="License file"
            className="sr-only"
            tabIndex={-1}
            onChange={onChosen}
          />
          <Button
            variant="outline"
            size="sm"
            disabled={load.isPending}
            focusableWhenDisabled
            aria-busy={load.isPending}
            onClick={() => input.current?.click()}
          >
            Load license
          </Button>
        </>
      }
    >
      {load.isError ? (
        <div className="p-4">
          <Alert variant="destructive">
            <AlertTitle>The license was not loaded</AlertTitle>
            <AlertDescription>
              {problemText(load.error, {
                codes: {
                  too_large:
                    "The file is too large to be a license. Choose the license file that Observebase sent.",
                },
              })}
            </AlertDescription>
          </Alert>
        </div>
      ) : null}
    </SettingsCard>
  )
}
