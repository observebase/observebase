import { Link, useRouteContext } from "@tanstack/react-router"

import { dashboardLink, observationLink } from "@/lib/links"

import { pinDay } from "./pin-model"
import type { EvidencePin } from "./pin-queries"

const linkClass =
  "rounded-sm underline outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring"

export function PinTargetLink({ pin }: { pin: EvidencePin }) {
  const { target } = pin
  return target.kind === "dashboard" ? (
    <Link {...dashboardLink(target.id, target.title)} className={linkClass}>
      {target.title}
    </Link>
  ) : (
    <Link {...observationLink(target.id)} className={linkClass}>
      {target.title}
    </Link>
  )
}

export function PinLine({ pin }: { pin: EvidencePin }) {
  const { principal } = useRouteContext({ from: "/_authed" })
  const mine = pin.pinned_by.id === principal.id
  return (
    <span className="wrap-anywhere">
      Pinned to <PinTargetLink pin={pin} /> on{" "}
      {pinDay(pin.pinned_at, new Date())}
      {mine ? "" : ` by ${pin.pinned_by.name}`}
    </span>
  )
}

export function PinLines({ pins }: { pins: readonly EvidencePin[] }) {
  if (pins.length === 0) return null
  return (
    <ul
      aria-label="Pinned"
      className="flex flex-col gap-0.5 text-xs text-muted-foreground"
    >
      {pins.map((pin) => (
        <li key={pin.id}>
          <PinLine pin={pin} />
        </li>
      ))}
    </ul>
  )
}
