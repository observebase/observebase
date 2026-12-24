import * as React from "react"

import {
  InputGroup,
  InputGroupAddon,
  InputGroupInput,
  InputGroupText,
} from "@/components/ui/input-group"

type UnitInputProps = Omit<React.ComponentProps<"input">, "prefix"> & {
  prefix?: string | undefined
  suffix?: string | undefined
  groupClassName?: string | undefined
}

function UnitInput({
  prefix,
  suffix,
  groupClassName,
  ...props
}: UnitInputProps) {
  return (
    <InputGroup className={groupClassName}>
      <InputGroupInput {...props} />
      {prefix === undefined ? null : (
        <InputGroupAddon align="inline-start">
          <InputGroupText className="whitespace-nowrap">
            {prefix}
          </InputGroupText>
        </InputGroupAddon>
      )}
      {suffix === undefined ? null : (
        <InputGroupAddon align="inline-end">
          <InputGroupText className="whitespace-nowrap">
            {suffix}
          </InputGroupText>
        </InputGroupAddon>
      )}
    </InputGroup>
  )
}

export { UnitInput }
