import { RelativeTime } from "@/components/relative-time"

import { bindingText } from "./a2a"
import type { CustomAgent } from "./queries"

export function A2ACardSummary({ agent }: { agent: CustomAgent }) {
  const a2a = agent.a2a
  if (a2a === null) return null
  return (
    <section
      aria-label={`${agent.name} agent card`}
      className="flex flex-col gap-3 rounded-card border p-3"
    >
      <div className="flex flex-wrap items-baseline justify-between gap-x-3 gap-y-1">
        <div className="flex min-w-0 flex-col">
          <span className="text-13 font-medium wrap-anywhere">
            {agent.name}
          </span>
          <span className="text-xs text-muted-foreground">
            A2A 1.0 · {bindingText[a2a.binding]}
          </span>
        </div>
        <span className="text-xs text-muted-foreground">
          Card read <RelativeTime iso={a2a.card_fetched_at} />
        </span>
      </div>
      <p className="font-mono text-xs wrap-anywhere text-muted-foreground">
        {a2a.endpoint_url}
      </p>
      {a2a.skills.length === 0 ? (
        <p className="text-xs text-muted-foreground">
          The card lists no skills.
        </p>
      ) : (
        <ul aria-label="Skills" className="flex flex-wrap gap-1.5">
          {a2a.skills.map((skill) => (
            <li
              key={skill.id}
              title={skill.description || undefined}
              className="rounded-chip border px-2 py-0.5 text-xs"
            >
              {skill.name || skill.id}
            </li>
          ))}
        </ul>
      )}
    </section>
  )
}
