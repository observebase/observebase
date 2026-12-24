import { useId, useRef, type RefObject } from "react"
import { LoaderCircleIcon } from "lucide-react"
import { toast } from "sonner"

import { Button } from "@/components/ui/button"
import { SidePanel } from "@/shell/side-panel"

import { ProviderForm } from "./provider-form"
import {
  createBody,
  providerProblemText,
  updateBody,
  type ProviderInput,
} from "./provider-problems"
import {
  useCreateProvider,
  useUpdateProvider,
  type ModelProvider,
} from "./queries"

type Props = {
  provider?: ModelProvider
  secretKeySet: boolean
  onClose: () => void
  trigger: RefObject<HTMLElement | null>
}

export function ProviderPanel({
  provider,
  secretKeySet,
  onClose,
  trigger,
}: Props) {
  const formId = useId()
  const firstInput = useRef<HTMLInputElement>(null)
  const create = useCreateProvider()
  const update = useUpdateProvider()
  const mutation = provider === undefined ? create : update
  const pending = mutation.isPending

  function save(input: ProviderInput) {
    if (pending) return
    if (provider === undefined) {
      create.mutate(createBody(input), {
        onSuccess: (created) => {
          toast.success(`Added ${created.label}`)
          onClose()
        },
      })
      return
    }
    const body = updateBody(input, provider)
    if (Object.keys(body).length === 0) {
      onClose()
      return
    }
    update.mutate(
      { id: provider.id, body },
      {
        onSuccess: (updated) => {
          toast.success(`Saved ${updated.label}`)
          onClose()
        },
      }
    )
  }

  return (
    <SidePanel
      title={
        provider === undefined ? "Add a provider" : `Edit ${provider.label}`
      }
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
            {provider === undefined ? "Add provider" : "Save provider"}
          </Button>
          <Button variant="outline" onClick={onClose} disabled={pending}>
            Cancel
          </Button>
        </>
      }
    >
      <ProviderForm
        formId={formId}
        secretKeySet={secretKeySet}
        serverError={
          mutation.isError ? providerProblemText(mutation.error) : null
        }
        onSubmit={save}
        firstInputRef={firstInput}
        {...(provider === undefined ? {} : { stored: provider })}
      />
    </SidePanel>
  )
}
