import { preferredZone, useTimeZone } from "@/lib/preferences"

export function useViewZone(
  timezone: string | undefined,
  picked: string | undefined
) {
  const timeZone = useTimeZone()
  const own = timezone ?? preferredZone(timeZone)
  return { own, view: picked ?? own }
}

export function zoneTag(
  zone: string,
  browser = Intl.DateTimeFormat().resolvedOptions().timeZone
): string | null {
  if (zone === "browser") return null
  const named = zone === "utc" ? "UTC" : zone
  return named === browser ? null : named
}
