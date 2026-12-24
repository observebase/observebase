import { useRef, useState, type RefObject } from "react"
import { Link } from "@tanstack/react-router"
import { ExpandIcon, SparklesIcon } from "lucide-react"
import { toast } from "sonner"

import { Button, buttonVariants } from "@/components/ui/button"
import { cn } from "@/lib/utils"
import { SidePanel } from "@/shell/side-panel"

import { carryState } from "./modify-carry"
import { ModifyBody, type ModifyIntent } from "./modify-custom-agent-page"
import type { CustomAgent } from "./queries"
import { useDescribe } from "./use-describe"

export type ModifyRequest = { key: number; intent: ModifyIntent | undefined }

function ModifyPanel({
  agent,
  intent,
  onClose,
  trigger,
}: {
  agent: CustomAgent
  intent: ModifyIntent | undefined
  onClose: () => void
  trigger: RefObject<HTMLButtonElement | null>
}) {
  const session = useDescribe({
    target: { agentId: agent.id, baseVersion: agent.version },
    resumes: intent === undefined,
  })
  const [applying, setApplying] = useState(false)
  const [typed, setTyped] = useState("")
  return (
    <SidePanel
      title="Modify agent"
      kind="modify-agent"
      description={agent.name}
      onClose={onClose}
      closeDisabled={applying}
      trigger={trigger}
      controls={
        <Link
          to="/agents/custom/$customAgentId/modify"
          params={{ customAgentId: agent.id }}
          state={carryState(session, typed)}
          className={cn(buttonVariants({ variant: "ghost", size: "sm" }))}
        >
          <ExpandIcon aria-hidden="true" />
          Open full page
        </Link>
      }
    >
      <ModifyBody
        agent={agent}
        session={session}
        variant="panel"
        {...(intent === undefined ? {} : { intent })}
        onTextChange={setTyped}
        onApplying={setApplying}
        onApplied={(saved) => {
          toast.success(`Applied the change to ${saved.name}`)
          onClose()
        }}
      />
    </SidePanel>
  )
}

export function ModifyButton({
  agent,
  request,
  onRequestChange,
}: {
  agent: CustomAgent
  request: ModifyRequest | null
  onRequestChange: (request: ModifyRequest | null) => void
}) {
  const trigger = useRef<HTMLButtonElement>(null)
  return (
    <>
      <Button
        ref={trigger}
        variant="outline"
        aria-expanded={request !== null}
        onClick={() =>
          onRequestChange({ key: (request?.key ?? 0) + 1, intent: undefined })
        }
      >
        <SparklesIcon aria-hidden="true" />
        Modify agent
      </Button>
      {request === null ? null : (
        <ModifyPanel
          key={request.key}
          agent={agent}
          intent={request.intent}
          onClose={() => onRequestChange(null)}
          trigger={trigger}
        />
      )}
    </>
  )
}
