import { BellIcon, BotIcon, KeyRoundIcon, NetworkIcon } from "lucide-react"

import type { AuthorMarkModel, UserTint } from "@/lib/author"
import { cn } from "@/lib/utils"

const userClasses: Record<UserTint, string> = {
  1: "bg-user-1 text-user-1-foreground",
  2: "bg-user-2 text-user-2-foreground",
  3: "bg-user-3 text-user-3-foreground",
  4: "bg-user-4 text-user-4-foreground",
  5: "bg-user-5 text-user-5-foreground",
  6: "bg-user-6 text-user-6-foreground",
}

const dotClasses: Record<UserTint, string> = {
  1: "bg-user-1-foreground",
  2: "bg-user-2-foreground",
  3: "bg-user-3-foreground",
  4: "bg-user-4-foreground",
  5: "bg-user-5-foreground",
  6: "bg-user-6-foreground",
}

const sizeClasses = { 20: "size-5", 24: "size-6" } as const
const iconSizes = { 20: "size-3.5", 24: "size-4" } as const
const dotSizes = { 20: "size-2.5", 24: "size-3" } as const

const claudeRays = [
  [14.18, 12.31, 22.4, 13.46],
  [13.73, 13.35, 18.46, 17.05],
  [12.82, 14.04, 15.93, 21.74],
  [11.69, 14.18, 10.86, 20.12],
  [10.65, 13.73, 5.54, 20.27],
  [9.96, 12.82, 4.4, 15.07],
  [9.82, 11.69, 1.6, 10.54],
  [10.27, 10.65, 5.54, 6.95],
  [11.18, 9.96, 8.07, 2.26],
  [12.31, 9.82, 13.14, 3.88],
  [13.35, 10.27, 18.46, 3.73],
  [14.04, 11.18, 19.6, 8.93],
] as const

function ClaudeBurst({ className }: { className: string }) {
  return (
    <svg
      viewBox="0 0 24 24"
      fill="none"
      stroke="var(--claude-mark)"
      strokeWidth="2.4"
      strokeLinecap="round"
      className={className}
    >
      {claudeRays.map(([x1, y1, x2, y2]) => (
        <line key={`${x1},${y1}`} x1={x1} y1={y1} x2={x2} y2={y2} />
      ))}
    </svg>
  )
}

function ObserverFace({ className }: { className: string }) {
  return (
    <svg viewBox="0 0 64 64" className={className}>
      <circle cx="32" cy="32" r="32" fill="var(--observer-avatar)" />
      <g
        transform="translate(32 32.5) scale(0.64) translate(-32 -32.5)"
        fill="var(--observer-avatar-ink)"
      >
        <rect x="8" y="12" width="20" height="9" rx="4.5" fillOpacity="0.45" />
        <rect x="32" y="12" width="11" height="9" rx="4.5" fillOpacity="0.45" />
        <circle cx="51.5" cy="16.5" r="4.5" fill="#ffffff" />
        <rect x="8" y="27" width="30" height="9" rx="4.5" fillOpacity="0.7" />
        <rect x="42" y="27" width="14" height="9" rx="4.5" fillOpacity="0.7" />
        <rect x="8" y="42" width="48" height="11" rx="5.5" />
      </g>
    </svg>
  )
}

function Face({
  mark,
  size,
  className,
}: {
  mark: AuthorMarkModel
  size: 20 | 24
  className: string | undefined
}) {
  const base = cn(
    "grid flex-none place-items-center leading-none",
    sizeClasses[size]
  )
  const face = (...classes: string[]) => cn(base, ...classes, className)
  switch (mark.kind) {
    case "observebase-agent":
      return <ObserverFace className={face("rounded-full")} />
    case "custom-agent":
      return (
        <span
          className={face(
            "rounded-full bg-primary-container text-on-primary-container"
          )}
        >
          <BotIcon className={iconSizes[size]} />
        </span>
      )
    case "claude-agent":
      return (
        <span className={face()}>
          <ClaudeBurst
            className={size === 24 ? "size-[22px]" : "size-[18px]"}
          />
        </span>
      )
    case "client-agent":
      return (
        <span
          className={face(
            "rounded-full border-[1.5px] border-foreground bg-card text-[9px] font-semibold text-foreground"
          )}
        >
          {mark.text}
        </span>
      )
    case "key-agent":
      return (
        <span className={face("text-foreground")}>
          <KeyRoundIcon className={iconSizes[size]} />
        </span>
      )
    case "a2a-agent":
      return (
        <span className={face("text-foreground")}>
          <NetworkIcon className={iconSizes[size]} />
        </span>
      )
    case "alert-rule":
      return (
        <span className={face("text-foreground")}>
          <BellIcon className={iconSizes[size]} />
        </span>
      )
    case "person":
      return (
        <span
          className={face(
            "rounded-full text-10 font-semibold",
            userClasses[mark.tint ?? 1]
          )}
        >
          {mark.text}
        </span>
      )
  }
}

type AuthorMarkProps = {
  mark: AuthorMarkModel
  size?: 20 | 24
  className?: string
  faceClassName?: string
}

export function AuthorMark({
  mark,
  size = 24,
  className,
  faceClassName,
}: AuthorMarkProps) {
  const dot =
    mark.tint !== null && mark.kind !== "person" ? dotClasses[mark.tint] : null
  return (
    <span
      aria-hidden="true"
      className={cn("relative inline-flex flex-none", className)}
    >
      <Face mark={mark} size={size} className={faceClassName} />
      {dot ? (
        <span
          className={cn(
            "absolute -right-[3px] -bottom-[3px] rounded-full border-2 border-background",
            dotSizes[size],
            dot
          )}
        />
      ) : null}
    </span>
  )
}

type AuthorStackProps = {
  marks: readonly { key: string; mark: AuthorMarkModel; label: string }[]
  label: string
  max?: number
}

export function AuthorStack({ marks, label, max = 5 }: AuthorStackProps) {
  const shown = marks.slice(0, max)
  const hidden = marks.length - shown.length
  return (
    <span
      role="img"
      aria-label={label}
      title={label}
      className="inline-flex items-center gap-[3px]"
    >
      {shown.map((entry) => (
        <AuthorMark key={entry.key} mark={entry.mark} />
      ))}
      {hidden > 0 ? (
        <span className="text-xs text-muted-foreground">+{hidden}</span>
      ) : null}
    </span>
  )
}
