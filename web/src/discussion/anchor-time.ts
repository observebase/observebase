import { zonedDateTime } from "@/lib/time"

export function anchorTime(
  iso: string,
  zone: string | undefined,
  now: number
): string {
  const at = zonedDateTime(iso, zone)
  if (at === iso) return ""
  const day = at.slice(0, 10)
  const time = at.slice(11, 16)
  return day === zonedDateTime(now, zone).slice(0, 10) ? time : `${day} ${time}`
}
