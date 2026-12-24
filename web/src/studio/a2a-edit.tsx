import { useId, useRef, useState, type RefObject } from "react"
import { LoaderCircleIcon } from "lucide-react"
import { toast } from "sonner"

import { problemText } from "@/api/errors"
import { Button } from "@/components/ui/button"
import { Checkbox } from "@/components/ui/checkbox"
import { SidePanel } from "@/shell/side-panel"

import {
  a2aEditForm,
  a2aPatchBody,
  a2aProblems,
  type A2AConnection,
  type A2AForm,
} from "./a2a"
import { A2AFormFields } from "./a2a-form"
import { useChangeA2AAgent, type CustomAgent } from "./queries"

function EditPanel({
  agent,
  a2a,
  onClose,
  trigger,
}: {
  agent: CustomAgent
  a2a: A2AConnection
  onClose: () => void
  trigger: RefObject<HTMLButtonElement | null>
}) {
  const formId = useId()
  const firstInput = useRef<HTMLInputElement>(null)
  const change = useChangeA2AAgent(agent.id)
  const [refresh, setRefresh] = useState(false)
  const pending = change.isPending

  function save(form: A2AForm) {
    if (pending) return
    const body = {
      ...a2aPatchBody(form, a2a),
      ...(refresh ? { refresh_card: true } : {}),
    }
    if (Object.keys(body).length === 0) {
      onClose()
      return
    }
    change.mutate(body, {
      onSuccess: (saved) => {
        toast.success(`Saved ${saved.name}`)
        onClose()
      },
    })
  }

  return (
    <SidePanel
      title={`Edit ${agent.name}`}
      kind="edit-agent"
      onClose={onClose}
      closeDisabled={pending}
      initialFocus={firstInput}
      trigger={trigger}
      footer={
        <>
          <Button
            type="submit"
            form={formId}
            disabled={pending}
            aria-busy={pending}
          >
            {pending ? (
              <LoaderCircleIcon
                aria-hidden="true"
                className="motion-safe:animate-spin"
              />
            ) : null}
            Save agent
          </Button>
          <Button variant="outline" onClick={onClose} disabled={pending}>
            Cancel
          </Button>
        </>
      }
    >
      <A2AFormFields
        formId={formId}
        initial={a2aEditForm(a2a)}
        stored={a2a}
        firstInputRef={firstInput}
        serverError={
          change.isError ? problemText(change.error, a2aProblems) : null
        }
        onSubmit={save}
      >
        <label className="flex min-h-8 cursor-pointer items-center gap-2.5 text-13 narrow:min-h-11">
          <Checkbox
            checked={refresh}
            onCheckedChange={(checked) => setRefresh(checked)}
          />
          Read the agent card again
        </label>
      </A2AFormFields>
    </SidePanel>
  )
}

export function EditA2AButton({ agent }: { agent: CustomAgent }) {
  const trigger = useRef<HTMLButtonElement>(null)
  const [open, setOpen] = useState(false)
  if (agent.a2a === null) return null
  return (
    <>
      <Button ref={trigger} variant="outline" onClick={() => setOpen(true)}>
        Edit
      </Button>
      {open ? (
        <EditPanel
          agent={agent}
          a2a={agent.a2a}
          onClose={() => setOpen(false)}
          trigger={trigger}
        />
      ) : null}
    </>
  )
}
