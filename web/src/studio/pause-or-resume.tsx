import { PauseIcon, PlayIcon } from "lucide-react"
import { toast } from "sonner"

import { problemText } from "@/api/errors"
import { Button } from "@/components/ui/button"

import {
  customAgentProblems,
  usePauseCustomAgent,
  useResumeCustomAgent,
  type CustomAgentSummary,
} from "./queries"
import { mayDo } from "./state"

export function PauseOrResume({ agent }: { agent: CustomAgentSummary }) {
  const pause = usePauseCustomAgent()
  const resume = useResumeCustomAgent()
  const fail = (error: unknown) =>
    toast.error(problemText(error, customAgentProblems))
  if (mayDo(agent, "pause")) {
    return (
      <Button
        variant="outline"
        size="icon"
        aria-label="Pause"
        title="Pause"
        disabled={pause.isPending}
        onClick={() => pause.mutate(agent.id, { onError: fail })}
      >
        <PauseIcon aria-hidden="true" />
      </Button>
    )
  }
  if (mayDo(agent, "resume")) {
    return (
      <Button
        variant="outline"
        size="icon"
        aria-label="Resume"
        title="Resume"
        disabled={resume.isPending}
        onClick={() => resume.mutate(agent.id, { onError: fail })}
      >
        <PlayIcon aria-hidden="true" />
      </Button>
    )
  }
  return null
}
