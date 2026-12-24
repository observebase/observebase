import { useId, useRef, type RefObject } from "react"
import { LoaderCircleIcon } from "lucide-react"

import { Button } from "@/components/ui/button"
import { SidePanel } from "@/shell/side-panel"

import { ConnectionForm } from "./connection-form"
import { grafanaProblemText, type ConnectionInput } from "./connection-problems"
import { testOutcome } from "./connection-test"
import { useCreateConnection } from "./queries"

export function AddConnectionPanel({
  onClose,
  trigger,
}: {
  onClose: () => void
  trigger: RefObject<HTMLElement | null>
}) {
  const formId = useId()
  const nameInput = useRef<HTMLInputElement>(null)
  const create = useCreateConnection()

  function add(input: ConnectionInput) {
    if (create.isPending) return
    create.mutate(input, {
      onSuccess: (created) => {
        testOutcome(created, "Added")
        onClose()
      },
    })
  }

  return (
    <SidePanel
      title="Add a connection"
      onClose={onClose}
      closeDisabled={create.isPending}
      initialFocus={nameInput}
      trigger={trigger}
      footer={
        <>
          <Button
            type="submit"
            form={formId}
            disabled={create.isPending}
            aria-busy={create.isPending}
          >
            {create.isPending ? (
              <LoaderCircleIcon
                aria-hidden="true"
                className="motion-safe:animate-spin"
              />
            ) : null}
            Add connection
          </Button>
          <Button
            variant="outline"
            onClick={onClose}
            disabled={create.isPending}
          >
            Cancel
          </Button>
        </>
      }
    >
      <ConnectionForm
        formId={formId}
        serverError={create.isError ? grafanaProblemText(create.error) : null}
        onSubmit={add}
        firstInputRef={nameInput}
      />
    </SidePanel>
  )
}
