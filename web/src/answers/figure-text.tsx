import { figureParts } from "./readable-figures"

export function FigureText({ text }: { text: string }) {
  return figureParts(text).map((part, at) =>
    part.exact === undefined ? (
      part.text
    ) : (
      <span key={at} title={part.exact}>
        {part.text}
      </span>
    )
  )
}
