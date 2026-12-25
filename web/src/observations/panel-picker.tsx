import { useState, type RefObject } from "react"

import { Alert, AlertDescription } from "@/components/ui/alert"
import { Button } from "@/components/ui/button"
import { PanelFields, type ChosenPanel } from "@/dashboards/panel-fields"
import { SidePanel } from "@/shell/side-panel"

import { addProblemText, newPanelBody } from "./block-rows"
import { useAddBlock, type Observation } from "./queries"

type Props = {
  observation: Observation
  verb: "Add" | "Suggest"
  onPicked: (blockId: string) => void
  onClose: () => void
  trigger: RefObject<HTMLElement | null>
}

const followsPage = { from: null, to: null }

export function PanelPicker({
  observation,
  verb,
  onPicked,
  onClose,
  trigger,
}: Props) {
  const addBlock = useAddBlock(observation.id)
  const [chosen, setChosen] = useState<ChosenPanel | null>(null)
  const [problem, setProblem] = useState<string | null>(null)

  function submit() {
    if (chosen === null || addBlock.isPending) return
    setProblem(null)
    addBlock.mutate(
      { kind: "panel", body: newPanelBody(chosen.panel, followsPage) },
      {
        onSuccess: ({ block }) => {
          onPicked(block.id)
          onClose()
        },
        onError: (error) => setProblem(addProblemText(error)),
      }
    )
  }

  return (
    <SidePanel
      title={`${verb} a panel`}
      trigger={trigger}
      closeDisabled={addBlock.isPending}
      onClose={onClose}
      footer={
        <>
          <Button
            variant="outline"
            disabled={addBlock.isPending}
            onClick={onClose}
          >
            Cancel
          </Button>
          <Button
            focusableWhenDisabled
            disabled={chosen === null || addBlock.isPending}
            aria-busy={addBlock.isPending}
            onClick={submit}
          >
            {verb}
          </Button>
        </>
      }
    >
      <PanelFields disabled={addBlock.isPending} onChange={setChosen} />
      {problem === null ? null : (
        <Alert variant="destructive">
          <AlertDescription>{problem}</AlertDescription>
        </Alert>
      )}
    </SidePanel>
  )
}
