import type { ReactNode } from "react"
import { useQuery } from "@tanstack/react-query"

import { instanceQuery } from "@/api/instance"
import { StatusLabel } from "@/components/status-label"

import {
  domainList,
  domainSeparator,
  isAllowAll,
  providerLabel,
} from "./sign-in-policy"

export function SignInBanner({ action }: { action: ReactNode }) {
  const query = useQuery(instanceQuery())
  if (!query.data) return null

  const provider = providerLabel(query.data.oidc_provider_name)
  const allowAll = isAllowAll(query.data)
  const domains = domainList(query.data.allowed_email_domains)
  const neutral = !allowAll && domains.length === 0

  return (
    <div className="flex flex-wrap items-center gap-2.5 rounded-card border px-3.5 py-3 text-13">
      {neutral ? null : (
        <StatusLabel tone={allowAll ? "warning" : "ok"}>{null}</StatusLabel>
      )}
      <span className="min-w-60 flex-1">
        {neutral ? (
          <>Sign-in rules come from this server&apos;s settings.</>
        ) : allowAll ? (
          <>
            Anyone with an email address, verified or not, can sign in through{" "}
            {provider}.
          </>
        ) : (
          <>
            Anyone with a verified email at{" "}
            {domains.map((domain, index) => (
              <span key={domain}>
                {domainSeparator(index, domains.length)}
                <span className="font-mono text-xs">{domain}</span>
              </span>
            ))}{" "}
            can sign in through {provider}.
          </>
        )}
      </span>
      {action}
    </div>
  )
}
