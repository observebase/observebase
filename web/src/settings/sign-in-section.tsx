import { useQuery } from "@tanstack/react-query"
import { Link, useRouteContext } from "@tanstack/react-router"

import { loadProblemText } from "@/api/errors"
import { instanceQuery } from "@/api/instance"
import { buttonVariants } from "@/components/ui/button"
import { Skeleton } from "@/components/ui/skeleton"
import { couldNotLoad } from "@/lib/copy"
import { roleAtLeast } from "@/lib/roles"
import { cn } from "@/lib/utils"
import { SignInBanner } from "@/users/sign-in-banner"
import { domainList, providerDisplayName } from "@/users/sign-in-policy"

import { domainsText, sessionLength } from "./format"
import {
  EnvChip,
  SettingsCard,
  SettingsProblem,
  SettingsRow,
} from "./settings-card"
import { SettingsSection } from "./settings-section"

function Pending() {
  return <Skeleton className="h-4 w-32" />
}

export function SignInSection() {
  const { principal } = useRouteContext({ from: "/_authed" })
  const isAdmin = roleAtLeast(principal.role, "admin")
  return (
    <SettingsSection title="Sign-in">
      <SignInBanner
        action={
          isAdmin ? (
            <Link
              to="/users"
              className={cn(
                buttonVariants({ variant: "outline" }),
                "font-normal narrow:h-11"
              )}
            >
              Open Users
            </Link>
          ) : null
        }
      />
      <SignInCard />
    </SettingsSection>
  )
}

function SignInCard() {
  const query = useQuery(instanceQuery())

  if (query.isError && query.data === undefined) {
    return (
      <SettingsCard title="Sign-in policy">
        <SettingsProblem
          title={couldNotLoad("the sign-in settings")}
          detail={loadProblemText(query.error)}
          retrying={query.isFetching}
          onRetry={() => void query.refetch()}
        />
      </SettingsCard>
    )
  }

  const instance = query.data
  return (
    <SettingsCard title="Sign-in policy">
      <SettingsRow
        label="Provider name"
        note={<EnvChip name="OBSERVEBASE_AUTH_PROVIDER_NAME" />}
      >
        {instance ? (
          (providerDisplayName(instance.oidc_provider_name) ?? "Not set")
        ) : (
          <Pending />
        )}
      </SettingsRow>
      <SettingsRow
        label="Identity provider"
        mono={instance?.oidc_issuer_url !== ""}
        note={<EnvChip name="OBSERVEBASE_OIDC_ISSUER_URL" />}
      >
        {instance ? instance.oidc_issuer_url || "Not set" : <Pending />}
      </SettingsRow>
      <SettingsRow
        label="Allowed email domains"
        mono={
          instance !== undefined &&
          !instance.any_email_domain &&
          domainList(instance.allowed_email_domains).length > 0
        }
        note={<EnvChip name="OBSERVEBASE_AUTH_ALLOWED_EMAIL_DOMAINS" />}
      >
        {instance ? domainsText(instance) : <Pending />}
      </SettingsRow>
      <SettingsRow
        label="Session length"
        note={<EnvChip name="OBSERVEBASE_SESSION_TTL" />}
      >
        {instance ? sessionLength(instance.session_ttl_seconds) : <Pending />}
      </SettingsRow>
    </SettingsCard>
  )
}
