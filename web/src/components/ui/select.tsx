import * as React from "react"
import { Select as SelectPrimitive } from "@base-ui/react/select"
import { titleWhenCut } from "@/components/data-grid/truncated-text"
import { cn } from "@/lib/utils"
import { ChevronDownIcon, CheckIcon, ChevronUpIcon } from "lucide-react"
import {
  popupCheckableItemClass,
  popupClass,
  popupGroupClass,
  popupIndicatorClass,
  popupLabelClass,
  popupListClass,
  popupSeparatorClass,
  popupSideOffset,
} from "@/components/ui/popup"

const Select = SelectPrimitive.Root

const defaultPlaceholder = "Select an option"

const scrollArrowClass =
  "z-10 flex w-full cursor-default items-center justify-center bg-popover py-1 [&_svg]:size-4"

function SelectGroup({ className, ...props }: SelectPrimitive.Group.Props) {
  return (
    <SelectPrimitive.Group
      className={cn(popupGroupClass, className)}
      {...props}
    />
  )
}

function SelectValue({
  className,
  placeholder = defaultPlaceholder,
  ...props
}: SelectPrimitive.Value.Props) {
  return (
    <SelectPrimitive.Value
      data-slot="select-value"
      placeholder={placeholder}
      className={cn("block min-w-0 flex-1 truncate text-left", className)}
      {...props}
    />
  )
}

function SelectTrigger({
  className,
  size = "default",
  children,
  icon,
  ...props
}: SelectPrimitive.Trigger.Props & {
  size?: "sm" | "default" | undefined
  icon?: React.ReactElement | undefined
}) {
  return (
    <SelectPrimitive.Trigger
      className={cn(
        "flex w-fit min-w-0 items-center justify-between gap-1.5 rounded-control border border-input bg-transparent py-2 pr-2 pl-2.5 text-13 whitespace-nowrap outline-none select-none focus-visible:border-ring focus-visible:ring-2 focus-visible:ring-ring disabled:cursor-not-allowed disabled:opacity-50 aria-invalid:border-destructive aria-invalid:ring-2 aria-invalid:ring-destructive/20 aria-invalid:focus-visible:border-destructive aria-invalid:focus-visible:ring-destructive data-placeholder:text-muted-foreground [&_svg]:pointer-events-none [&_svg]:shrink-0 [&_svg:not([class*='size-'])]:size-4",
        size === "sm" ? "h-7" : "h-8",
        className
      )}
      {...props}
    >
      {children}
      <SelectPrimitive.Icon
        render={
          icon ?? (
            <ChevronDownIcon className="pointer-events-none size-4 text-muted-foreground" />
          )
        }
      />
    </SelectPrimitive.Trigger>
  )
}

function SelectContent({
  className,
  children,
  side = "bottom",
  align = "center",
  alignItemWithTrigger = true,
  ...props
}: SelectPrimitive.Popup.Props &
  Pick<
    SelectPrimitive.Positioner.Props,
    "align" | "side" | "alignItemWithTrigger"
  >) {
  return (
    <SelectPrimitive.Portal>
      <SelectPrimitive.Positioner
        side={side}
        sideOffset={popupSideOffset}
        align={align}
        alignItemWithTrigger={alignItemWithTrigger}
        className="isolate z-50"
      >
        <SelectPrimitive.Popup
          className={cn(
            popupClass,
            "relative max-h-(--available-height) w-max max-w-[min(32rem,90vw)] min-w-[max(9rem,var(--anchor-width))] overflow-x-hidden overflow-y-auto",
            alignItemWithTrigger && "transition-none",
            className
          )}
          {...props}
        >
          <SelectPrimitive.ScrollUpArrow
            className={cn("top-0", scrollArrowClass)}
          >
            <ChevronUpIcon />
          </SelectPrimitive.ScrollUpArrow>
          <SelectPrimitive.List className={popupListClass}>
            {children}
          </SelectPrimitive.List>
          <SelectPrimitive.ScrollDownArrow
            className={cn("bottom-0", scrollArrowClass)}
          >
            <ChevronDownIcon />
          </SelectPrimitive.ScrollDownArrow>
        </SelectPrimitive.Popup>
      </SelectPrimitive.Positioner>
    </SelectPrimitive.Portal>
  )
}

function SelectLabel({
  className,
  ...props
}: SelectPrimitive.GroupLabel.Props) {
  return (
    <SelectPrimitive.GroupLabel
      className={cn(popupLabelClass, className)}
      {...props}
    />
  )
}

function SelectItem({
  className,
  children,
  ...props
}: SelectPrimitive.Item.Props) {
  return (
    <SelectPrimitive.Item
      className={cn(popupCheckableItemClass, className)}
      {...props}
    >
      <SelectPrimitive.ItemText
        className="block min-w-0 flex-1 truncate"
        onPointerEnter={titleWhenCut}
      >
        {children}
      </SelectPrimitive.ItemText>
      <SelectPrimitive.ItemIndicator
        render={<span className={popupIndicatorClass} />}
      >
        <CheckIcon />
      </SelectPrimitive.ItemIndicator>
    </SelectPrimitive.Item>
  )
}

function SelectSeparator({
  className,
  ...props
}: SelectPrimitive.Separator.Props) {
  return (
    <SelectPrimitive.Separator
      className={cn(popupSeparatorClass, className)}
      {...props}
    />
  )
}

export {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectLabel,
  SelectSeparator,
  SelectTrigger,
  SelectValue,
}
