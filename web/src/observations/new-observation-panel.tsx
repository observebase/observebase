import { useId, useRef, useState, type RefObject } from "react"
import { LoaderCircleIcon } from "lucide-react"

import { Button } from "@/components/ui/button"
import { SidePanel } from "@/shell/side-panel"

import { NewObservationForm } from "./new-observation-form"
import { useCreateObservation } from "./queries"

type Props = {
  onClose: () => void
  trigger: RefObject<HTMLElement | null>
  withNote?: boolean
  withAgentStart?: boolean
  hidden?: boolean
}

export function NewObservationPanel({
  onClose,
  trigger,
  withNote = false,
  withAgentStart = false,
  hidden = false,
}: Props) {
  const formId = `${useId()}-form`
  const titleInput = useRef<HTMLInputElement>(null)
  const create = useCreateObservation()
  const [busy, setBusy] = useState(false)

  return (
    <SidePanel
      title="New observation"
      initialFocus={titleInput}
      trigger={trigger}
      closeDisabled={busy}
      hidden={hidden}
      onClose={onClose}
      footer={
        <>
          <Button variant="outline" disabled={busy} onClick={onClose}>
            Cancel
          </Button>
          <Button
            type="submit"
            form={formId}
            focusableWhenDisabled
            disabled={busy}
            aria-busy={busy}
          >
            {busy ? (
              <LoaderCircleIcon
                aria-hidden="true"
                className="size-3.5 motion-safe:animate-spin"
              />
            ) : null}
            Create
          </Button>
        </>
      }
    >
      <NewObservationForm
        create={create}
        formId={formId}
        titleRef={titleInput}
        withNote={withNote}
        withAgentStart={withAgentStart}
        busy={busy}
        onBusyChange={setBusy}
      />
    </SidePanel>
  )
}
