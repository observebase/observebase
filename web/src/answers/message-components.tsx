import { useEffect, useState, type ComponentProps } from "react"
import type { Components } from "react-markdown"

import { CopyButton } from "@/chat/copy-message"
import { cn } from "@/lib/utils"
import { components, type HastElement, type HastNode } from "@/panels/text/html"

import type { ColoredPart } from "./code-colors"

function textOf(node: HastNode): string {
  if (node.type === "text") return node.value
  return "children" in node ? node.children.map(textOf).join("") : ""
}

function languageOf(code: HastElement | undefined): string | null {
  const names = code?.properties.className
  if (!Array.isArray(names)) return null
  const name = names.map(String).find((each) => each.startsWith("language-"))
  return name?.slice("language-".length) ?? null
}

function useColoredParts(
  code: string,
  language: string | null
): ColoredPart[] | null {
  const [colored, setColored] = useState<{
    code: string
    parts: ColoredPart[]
  } | null>(null)
  useEffect(() => {
    if (language === null) return
    let current = true
    void import("./code-colors")
      .then(({ coloredParts }) => {
        if (current) setColored({ code, parts: coloredParts(code, language) })
      })
      .catch(() => {})
    return () => {
      current = false
    }
  }, [code, language])
  return colored?.code === code ? colored.parts : null
}

function CodeBlock({
  code,
  language,
}: {
  code: string
  language: string | null
}) {
  const parts = useColoredParts(code, language)
  return (
    <div className="group/code relative my-2 w-fit max-w-full min-w-[min(100%,var(--container-message))] rounded-control border bg-background first:mt-0 last:mb-0">
      {language === null ? null : (
        <p className="px-3 pt-2 text-11 text-muted-foreground">{language}</p>
      )}
      <pre
        tabIndex={0}
        aria-label={language === null ? "Code" : `Code, ${language}`}
        className="overflow-x-auto px-3 py-2 font-mono text-xs leading-[1.6] whitespace-pre outline-none focus-visible:ring-2 focus-visible:ring-ring"
      >
        <code>
          {parts === null
            ? code
            : parts.map((part, index) => (
                <span key={index} className={part.className ?? undefined}>
                  {part.text}
                </span>
              ))}
        </code>
      </pre>
      <div className="absolute top-1 right-1 rounded-control bg-background opacity-0 group-hover/code:opacity-100 focus-within:opacity-100 pointer-coarse:opacity-100">
        <CopyButton text={code} label="Copy code" icon="text" />
      </div>
    </div>
  )
}

function ListItem({ className, children }: ComponentProps<"li">) {
  const task = className?.includes("task-list-item") === true
  return (
    <li
      className={cn(
        task && "-ml-[18px] list-none [&_input]:mr-1 [&_input]:align-[-2px]"
      )}
    >
      {children}
    </li>
  )
}

export const messageComponents: Components = {
  ...components,
  code: ({ children }) => (
    <code className="rounded-chip bg-foreground/8 px-1 py-px font-mono text-xs">
      {children}
    </code>
  ),
  pre: ({ node }) => {
    const [code] = (node?.children ?? []).filter(
      (child) => child.type === "element"
    )
    return (
      <CodeBlock
        code={(node === undefined ? "" : textOf(node)).replace(/\n$/, "")}
        language={languageOf(code)}
      />
    )
  },
  li: ListItem,
}
