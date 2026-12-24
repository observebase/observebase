import { formatDate } from "@/lib/date-format"
import { formatDateTime } from "@/lib/time"

export function EntryTime({ iso }: { iso: string }) {
  const ms = Date.parse(iso)
  return (
    <time dateTime={iso} title={formatDateTime(iso)}>
      {Number.isNaN(ms) ? iso : formatDate(ms, "HH:mm")}
    </time>
  )
}
