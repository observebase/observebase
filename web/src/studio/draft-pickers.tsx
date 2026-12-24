import {
  Combobox,
  ComboboxChip,
  ComboboxChips,
  ComboboxChipsInput,
  ComboboxContent,
  ComboboxEmpty,
  ComboboxItem,
  ComboboxList,
  ComboboxValue,
  useComboboxAnchor,
} from "@/components/ui/combobox"

type Choice = { key: string; label: string }

export function ChipPicker({
  label,
  choices,
  value,
  onChange,
}: {
  label: string
  choices: readonly Choice[]
  value: readonly string[]
  onChange: (next: string[]) => void
}) {
  const anchor = useComboboxAnchor()
  const labelOf = (key: string) =>
    choices.find((choice) => choice.key === key)?.label ?? key
  const items = [
    ...choices.map((choice) => choice.key),
    ...value.filter((key) => !choices.some((choice) => choice.key === key)),
  ]
  return (
    <Combobox
      multiple
      items={items}
      value={[...value]}
      itemToStringLabel={labelOf}
      onValueChange={onChange}
    >
      <ComboboxChips ref={anchor} className="w-full rounded-card bg-background">
        <ComboboxValue>
          {(selected: string[]) => (
            <>
              {selected.map((key) => (
                <ComboboxChip key={key} removeLabel={`Remove ${labelOf(key)}`}>
                  {labelOf(key)}
                </ComboboxChip>
              ))}
              <ComboboxChipsInput aria-label={label} placeholder="Add" />
            </>
          )}
        </ComboboxValue>
      </ComboboxChips>
      <ComboboxContent anchor={anchor}>
        <ComboboxEmpty>Nothing to add</ComboboxEmpty>
        <ComboboxList>
          {(key: string) => (
            <ComboboxItem key={key} value={key}>
              {labelOf(key)}
            </ComboboxItem>
          )}
        </ComboboxList>
      </ComboboxContent>
    </Combobox>
  )
}
