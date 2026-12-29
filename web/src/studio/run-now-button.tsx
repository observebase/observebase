import { useNavigate } from "@tanstack/react-router"
import { PlayIcon } from "lucide-react"
import { toast } from "sonner"

import { problemText } from "@/api/errors"
import { Button } from "@/components/ui/button"
import { keepAskedRun } from "@/lib/links"

import {
  customAgentProblems,
  useRunCustomAgent,
  type CustomAgent,
} from "./queries"

type Props = {
  agent: Pick<CustomAgent, "id" | "name">
  iconOnly?: boolean
}

export function RunNowButton({ agent, iconOnly = false }: Props) {
  const run = useRunCustomAgent()
  const navigate = useNavigate()
  return (
    <Button
      variant={iconOnly ? "ghost" : "default"}
      size={iconOnly ? "icon-sm" : "default"}
      title={iconOnly ? "Run now" : undefined}
      disabled={run.isPending}
      aria-label={`Run ${agent.name} now`}
      onClick={() =>
        run.mutate(agent.id, {
          onSuccess: (started) =>
            void navigate({
              to: "/agents/custom/$customAgentId",
              params: { customAgentId: agent.id },
              search: (now) => ({
                ...keepAskedRun(now),
                message: started.thread_id,
              }),
            }),
          onError: (error) =>
            toast.error(problemText(error, customAgentProblems)),
        })
      }
    >
      <PlayIcon aria-hidden="true" />
      {iconOnly ? null : (
        <span>
          Run<span className="narrow:hidden"> now</span>
        </span>
      )}
    </Button>
  )
}
