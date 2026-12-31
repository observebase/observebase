export function FeedSeparator({ label }: { label: string }) {
  return (
    <div
      role="separator"
      aria-label={label}
      className="mt-4 mb-1.5 flex items-center text-xs text-muted-foreground"
    >
      <span aria-hidden="true" className="h-px flex-1 bg-border" />
      <span className="rounded-full border px-2.5 py-0.5">{label}</span>
      <span aria-hidden="true" className="h-px flex-1 bg-border" />
    </div>
  )
}
