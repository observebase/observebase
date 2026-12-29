export const messageActionClass =
  "size-7 rounded-control text-muted-foreground hover:text-foreground"

export const shownOnHoverClass =
  "opacity-0 group-has-focus-visible/entry:opacity-100 group-has-focus-visible/message:opacity-100 group-hover/entry:opacity-100 group-hover/message:opacity-100 data-popup-open:opacity-100 [@media(hover:none)]:opacity-100"

export const messageActionsClass = `flex items-center ${shownOnHoverClass}`

export const floatingActionsClass =
  "pointer-events-none absolute -top-2.5 right-0 z-10 flex items-center rounded-control border bg-popover p-0.5 opacity-0 shadow-sm group-has-focus-visible/entry:pointer-events-auto group-has-focus-visible/entry:opacity-100 group-hover/entry:pointer-events-auto group-hover/entry:opacity-100 has-data-popup-open:pointer-events-auto has-data-popup-open:opacity-100 [@media(hover:none)]:pointer-events-auto [@media(hover:none)]:static [@media(hover:none)]:self-start [@media(hover:none)]:opacity-100"
