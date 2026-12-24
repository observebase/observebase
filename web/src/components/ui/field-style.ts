const focusRing = "outline-none focus-visible:ring-2 focus-visible:ring-ring"

const invalidRing =
  "aria-invalid:border-destructive aria-invalid:ring-2 aria-invalid:ring-destructive/20 aria-invalid:focus-visible:ring-destructive"

const fieldControl = `w-full rounded-control border border-input bg-transparent px-2.5 text-13 placeholder:text-muted-foreground disabled:bg-input/50 disabled:opacity-50 dark:disabled:bg-input/80 narrow:text-base ${focusRing} ${invalidRing}`

export { fieldControl, focusRing, invalidRing }
