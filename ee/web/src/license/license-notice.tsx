import { useQuery } from "@tanstack/react-query"
import { Link, useLocation, useRouteContext } from "@tanstack/react-router"

import { StatusIcon } from "@/components/status-label"

import { licenseQuery } from "./queries"
import { ReviewUsers } from "./review-users"

export function LicenseNotice() {
  const { principal } = useRouteContext({ from: "/_authed" })
  const onLicensePage = useLocation({
    select: ({ pathname, hash }) =>
      pathname === "/settings" && hash === "license",
  })
  const { data } = useQuery({
    ...licenseQuery(),
    enabled: principal.manages_install === true,
  })
  const [first, ...others] = data?.notices ?? []
  if (first === undefined || onLicensePage) return null
  return (
    <div
      role="status"
      className="flex flex-none flex-wrap items-baseline gap-x-4 gap-y-1 border-b bg-card px-6 py-2 text-13 narrow:px-4"
    >
      <p className="flex min-w-0 flex-1 basis-80 items-baseline gap-2 [&>svg]:translate-y-[2px]">
        <StatusIcon tone="warning" />
        <span className="min-w-0">
          {first.what} {first.fix}
        </span>
      </p>
      {first.code === "over_limit" ? <ReviewUsers /> : null}
      <Link
        to="/settings"
        hash="license"
        className="underline underline-offset-3"
      >
        {others.length === 0
          ? "Open the license"
          : `Open the license (${others.length} more)`}
      </Link>
    </div>
  )
}
