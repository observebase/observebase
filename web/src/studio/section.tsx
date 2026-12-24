import type { ReactNode } from "react"

export function Section({
  title,
  children,
  actions,
}: {
  title: string
  children: ReactNode
  actions?: ReactNode
}) {
  return (
    <section className="flex flex-col gap-1.5">
      <div className="flex items-center justify-between gap-3">
        <h2 className="text-sm font-semibold">{title}</h2>
        {actions}
      </div>
      {children}
    </section>
  )
}

export function Muted({ children }: { children: ReactNode }) {
  return <p className="text-13 text-muted-foreground">{children}</p>
}

export function Card({
  title,
  children,
  actions,
}: {
  title: string
  children: ReactNode
  actions?: ReactNode
}) {
  return (
    <section className="overflow-hidden rounded-card border bg-card">
      <div className="flex min-h-12 items-center justify-between gap-2 py-2 pr-2 pl-4">
        <h2 className="text-sm font-semibold">{title}</h2>
        {actions}
      </div>
      <div className="border-t">{children}</div>
    </section>
  )
}

export function CardRow({
  label,
  children,
}: {
  label: string
  children: ReactNode
}) {
  return (
    <div className="grid min-h-11 grid-cols-[120px_minmax(0,1fr)] items-center gap-4 border-t px-4 py-1.5 text-13 first:border-t-0">
      <span className="text-muted-foreground">{label}</span>
      <div className="flex min-w-0 flex-wrap items-center gap-1.5">
        {children}
      </div>
    </div>
  )
}
