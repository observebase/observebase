import { useId, type ReactNode } from "react"
import { DatabaseIcon, PanelsTopLeftIcon, PlugIcon } from "lucide-react"
import { Link, useRouteContext } from "@tanstack/react-router"

import { useServerOffers } from "@/api/me"
import { buttonVariants } from "@/components/ui/button"
import { roleAtLeast } from "@/lib/roles"
import { cn } from "@/lib/utils"

const outlineClass = cn(buttonVariants({ variant: "outline", size: "sm" }))
const primaryClass = cn(buttonVariants({ size: "sm" }))
const iconClass = "size-4 text-muted-foreground"

function SetupCard({
  icon,
  title,
  detail,
  action,
}: {
  icon: ReactNode
  title: string
  detail: string
  action: ReactNode
}) {
  return (
    <li className="flex min-w-0 flex-col items-start gap-1.5 rounded-card bg-canvas p-3.5">
      {icon}
      <span className="pt-1 text-sm font-medium">{title}</span>
      <span className="flex-1 text-13 text-muted-foreground">{detail}</span>
      {action === null ? null : <div className="pt-1.5">{action}</div>}
    </li>
  )
}

export function FirstSetup() {
  const { principal } = useRouteContext({ from: "/_authed" })
  const admin = roleAtLeast(principal.role, "admin")
  const editor = roleAtLeast(principal.role, "editor")
  const offersMcp = useServerOffers().mcp_server
  const titleId = useId()
  return (
    <section
      aria-labelledby={titleId}
      className="flex flex-col gap-3.5 rounded-card border p-4 sm:p-5"
    >
      <h2 id={titleId} className="text-[15px] font-semibold">
        Nothing to observe yet
      </h2>
      <ul
        className={cn(
          "grid grid-cols-1 gap-3",
          editor && offersMcp
            ? "sm:grid-cols-3"
            : (editor || offersMcp) && "sm:grid-cols-2"
        )}
      >
        <SetupCard
          icon={<DatabaseIcon aria-hidden="true" className={iconClass} />}
          title="Add a datasource"
          detail={
            admin
              ? "Prometheus, ClickHouse, Loki, Tempo, Jaeger, Elasticsearch or OpenSearch."
              : "Only an Admin can add one. Ask an Admin of this workspace."
          }
          action={
            admin ? (
              <Link to="/datasources" className={primaryClass}>
                Add a datasource
              </Link>
            ) : null
          }
        />
        {editor ? (
          <SetupCard
            icon={
              <PanelsTopLeftIcon aria-hidden="true" className={iconClass} />
            }
            title="Import from Grafana"
            detail="Bring a dashboard; its datasources are matched by name."
            action={
              <Link to="/import" className={outlineClass}>
                Import
              </Link>
            }
          />
        ) : null}
        {offersMcp ? (
          <SetupCard
            icon={<PlugIcon aria-hidden="true" className={iconClass} />}
            title="Connect your own agent"
            detail="Claude Code, Cursor and others work through MCP."
            action={
              <Link
                to="/agents"
                search={{ connect: "1" }}
                className={outlineClass}
              >
                Connect an agent
              </Link>
            }
          />
        ) : null}
      </ul>
      <p className="text-13 text-muted-foreground">
        Trying it out? Run{" "}
        <code className="rounded-chip bg-muted px-1 py-px font-mono text-xs">
          make demo
        </code>{" "}
        for the Astronomy Shop with every datasource wired.
      </p>
    </section>
  )
}
