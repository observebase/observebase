export const popupSideOffset = 4

export const popupClass =
  "origin-(--transform-origin) rounded-card border border-border bg-popover text-popover-foreground outline-hidden transition-[opacity,scale] duration-(--duration-fast) ease-out data-ending-style:opacity-0 data-ending-style:duration-100 data-starting-style:opacity-0 motion-safe:data-ending-style:scale-96 motion-safe:data-starting-style:scale-96"

export const popupListClass = "flex flex-col gap-0.5 p-1"

export const popupGroupClass = "flex flex-col gap-0.5"

export const popupItemClass =
  "relative flex min-h-7 w-full shrink-0 cursor-default items-center gap-2 rounded-item px-1.5 py-1 text-13 outline-hidden select-none data-disabled:pointer-events-none data-disabled:opacity-50 data-highlighted:bg-accent data-highlighted:text-accent-foreground [&_svg]:pointer-events-none [&_svg]:shrink-0 [&_svg:not([class*='size-'])]:size-4"

export const popupCheckableItemClass = `${popupItemClass} pr-8`

export const popupIndicatorClass =
  "pointer-events-none absolute right-2 flex size-4 items-center justify-center"

export const popupLabelClass = "px-1.5 py-1 text-xs text-muted-foreground"

export const popupSeparatorClass = "-mx-1 my-0.5 h-px shrink-0 bg-border"
