import { useState } from "react"
import { useQueryClient } from "@tanstack/react-query"
import { Link, useNavigate } from "@tanstack/react-router"

import { customAgentKeys } from "@/api/keys"
import { ComposerDock } from "@/components/composer-dock"
import { Badge } from "@/components/ui/badge"
import { DescribeComposer } from "@/studio/describe-composer"
import { DescribeStarters } from "@/studio/describe-starters"
import { requestProblem } from "@/studio/describe-state"
import { CustomAgentStatus } from "@/studio/state"

import { AgentRowMark } from "./agent-marks"
import { agentKindText, rowLink } from "./agent-rows"
import type { AgentListItem } from "./queries"

function BuiltInRow({ row }: { row: AgentListItem }) {
  const link = rowLink(row, true)
  return (
    <li className="-mx-2.5 flex min-h-11 items-center gap-2.5 rounded-card px-2.5 py-1.5 text-sm hover:bg-muted">
      <AgentRowMark row={row} />
      {link === null ? (
        <span>{row.name}</span>
      ) : (
        <Link {...link} className="no-underline hover:underline">
          {row.name}
        </Link>
      )}
      <Badge>{agentKindText[row.kind]}</Badge>
      <span className="ml-auto text-13">
        <CustomAgentStatus state={row.state} />
      </span>
    </li>
  )
}

export function EmptyStudio({ agents }: { agents: readonly AgentListItem[] }) {
  const queryClient = useQueryClient()
  const navigate = useNavigate()
  const [problem, setProblem] = useState<string | null>(null)
  const [seed, setSeed] = useState({ text: "", count: 0 })

  function send(request: string): Promise<boolean> {
    const invalid = requestProblem(request)
    setProblem(invalid)
    if (invalid !== null) return Promise.resolve(false)
    queryClient.setQueryData(customAgentKeys.requestHandoff, request.trim())
    void navigate({ to: "/agents/new" })
    return Promise.resolve(true)
  }

  return (
    <div className="flex min-h-full w-full flex-col items-center">
      <div className="flex w-full max-w-[820px] flex-1 flex-col gap-7 pb-8 narrow:gap-5">
        <h2 className="pt-[38px] text-[28px] font-semibold tracking-[-0.01em] narrow:pt-3 narrow:text-[24px]">
          What should your first agent watch?
        </h2>
        <DescribeStarters
          onPick={(text) => {
            setProblem(null)
            setSeed((current) => ({ text, count: current.count + 1 }))
          }}
        />
        {agents.length === 0 ? null : (
          <section aria-labelledby="studio-agents" className="flex flex-col">
            <h3 id="studio-agents" className="pb-0.5 text-13 font-medium">
              Agents
            </h3>
            <ul className="flex flex-col">
              {agents.map((row) => (
                <BuiltInRow key={row.id} row={row} />
              ))}
            </ul>
          </section>
        )}
      </div>
      <ComposerDock>
        <DescribeComposer
          key={seed.count}
          initialText={seed.text}
          revising={false}
          pending={false}
          problem={problem}
          onSend={send}
        />
      </ComposerDock>
    </div>
  )
}
