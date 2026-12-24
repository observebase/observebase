import { useRef } from "react"
import { NotebookTextIcon } from "lucide-react"

import { useQuery } from "@tanstack/react-query"

import { meQuery } from "@/api/me"
import { ChatHome } from "@/chat/chat-home"
import { useHistoryPanel } from "@/chat/history-store"
import { Button } from "@/components/ui/button"
import { NewObservationPanel } from "@/observations/new-observation-panel"
import { usePromptPanel } from "@/prompts/prompt-panel-store"
import { TopRowActions } from "@/shell/top-row-actions"

import { HomeDashboardNotice } from "./home-dashboard-notice"

type Props = {
  creating: boolean
  onCreatingChange: (creating: boolean) => void
}

export function HomePage({ creating, onCreatingChange }: Props) {
  const trigger = useRef<HTMLButtonElement>(null)
  const historyOpen = useHistoryPanel((state) => state.open)
  const setHistoryOpen = useHistoryPanel((state) => state.setOpen)
  const promptOpen = usePromptPanel((state) => state.target !== null)
  const builtIn = useQuery(meQuery()).data?.builtin_agent
  const observing = creating && builtIn === true

  return (
    <>
      {builtIn === true ? (
        <TopRowActions>
          <Button
            ref={trigger}
            variant="outline"
            className="order-last"
            aria-expanded={observing && !historyOpen}
            onClick={() => {
              setHistoryOpen(false)
              onCreatingChange(true)
            }}
          >
            <NotebookTextIcon aria-hidden="true" />
            New observation
          </Button>
        </TopRowActions>
      ) : null}
      <ChatHome notice={<HomeDashboardNotice />} />
      {observing ? (
        <NewObservationPanel
          trigger={trigger}
          withNote
          withAgentStart
          hidden={historyOpen || promptOpen}
          onClose={() => onCreatingChange(false)}
        />
      ) : null}
    </>
  )
}
