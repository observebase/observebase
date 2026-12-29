export function loadRichField() {
  return import("./rich-field").then(({ RichField }) => RichField)
}
