import { lineAndColumn } from "@/query-editor/line-column"

export type JsonSyntaxError = { line: number; column: number; message: string }

class Stop extends Error {
  readonly offset: number
  readonly reason: string

  constructor(offset: number, reason: string) {
    super(reason)
    this.offset = offset
    this.reason = reason
  }
}

const whitespace = new Set([" ", "\t", "\n", "\r"])
const escapes = new Set(['"', "\\", "/", "b", "f", "n", "r", "t"])
const digits = /[0-9]/
const hexDigit = /[0-9a-fA-F]/
const literals = ["true", "false", "null"]
const maxDepth = 512

const shownEscapes = new Map([
  ["\n", "\\n"],
  ["\r", "\\r"],
  ["\t", "\\t"],
])

function shown(char: string | undefined): string {
  if (char === undefined) return "the end of the text"
  return `'${shownEscapes.get(char) ?? char}'`
}

class Scanner {
  private at = 0
  private depth = 0
  private readonly text: string

  constructor(text: string) {
    this.text = text
  }

  run() {
    this.skip()
    if (this.at >= this.text.length) {
      throw new Stop(this.at, "The JSON is empty.")
    }
    this.value()
    this.skip()
    if (this.at < this.text.length) {
      throw new Stop(
        this.at,
        `Unexpected character ${shown(this.peek())} after the end of the JSON.`
      )
    }
  }

  private peek(): string | undefined {
    return this.text[this.at]
  }

  private skip() {
    while (
      this.at < this.text.length &&
      whitespace.has(this.text[this.at] ?? "")
    ) {
      this.at += 1
    }
  }

  private unexpected(expected?: string): never {
    const found = this.peek()
    if (found === undefined) throw new Stop(this.at, "The JSON ends too soon.")
    throw new Stop(
      this.at,
      expected === undefined
        ? `Unexpected character ${shown(found)}.`
        : `Unexpected character ${shown(found)}. ${expected}`
    )
  }

  private value() {
    const char = this.peek()
    if (char === "{" || char === "[") {
      this.nested(char)
    } else if (char === '"') {
      this.string()
    } else if (char === "-" || (char !== undefined && digits.test(char))) {
      this.number()
    } else {
      const literal = literals.find((word) =>
        this.text.startsWith(word, this.at)
      )
      if (literal === undefined) this.unexpected()
      this.at += literal.length
    }
  }

  private nested(open: string) {
    if (this.depth >= maxDepth) {
      throw new Stop(this.at, "The JSON is nested too deeply.")
    }
    this.depth += 1
    if (open === "{") this.object()
    else this.array()
    this.depth -= 1
  }

  private object() {
    this.at += 1
    this.skip()
    if (this.peek() === "}") {
      this.at += 1
      return
    }
    for (;;) {
      if (this.peek() !== '"') {
        this.unexpected("Expected a double-quoted property name.")
      }
      this.string()
      this.skip()
      if (this.peek() !== ":") {
        this.unexpected("Expected a colon after the property name.")
      }
      this.at += 1
      this.skip()
      this.value()
      this.skip()
      const next = this.peek()
      if (next === "}") {
        this.at += 1
        return
      }
      if (next !== ",") this.unexpected("Expected a comma or a closing }.")
      this.at += 1
      this.skip()
    }
  }

  private array() {
    this.at += 1
    this.skip()
    if (this.peek() === "]") {
      this.at += 1
      return
    }
    for (;;) {
      this.value()
      this.skip()
      const next = this.peek()
      if (next === "]") {
        this.at += 1
        return
      }
      if (next !== ",") this.unexpected("Expected a comma or a closing ].")
      this.at += 1
      this.skip()
    }
  }

  private string() {
    const start = this.at
    this.at += 1
    for (;;) {
      const char = this.peek()
      if (char === undefined) {
        throw new Stop(start, "This string is never closed.")
      }
      if (char === '"') {
        this.at += 1
        return
      }
      if (char === "\n" || char === "\r") {
        throw new Stop(this.at, "A string cannot hold a raw line break.")
      }
      if (char < " ") {
        throw new Stop(
          this.at,
          "A string cannot hold a raw tab or control character."
        )
      }
      if (char !== "\\") {
        this.at += 1
        continue
      }
      this.at += 1
      const escaped = this.peek()
      if (escaped === "u") {
        for (let index = 1; index <= 4; index += 1) {
          if (!hexDigit.test(this.text[this.at + index] ?? "")) {
            throw new Stop(
              this.at + index,
              "Expected four hex digits after \\u."
            )
          }
        }
        this.at += 5
      } else if (escaped !== undefined && escapes.has(escaped)) {
        this.at += 1
      } else {
        throw new Stop(this.at, `Unknown escape ${shown(escaped)} in a string.`)
      }
    }
  }

  private number() {
    if (this.peek() === "-") this.at += 1
    if (this.peek() === "0") this.at += 1
    else this.digits("Expected a digit.")
    if (this.peek() === ".") {
      this.at += 1
      this.digits("Expected a digit after the decimal point.")
    }
    const exponent = this.peek()
    if (exponent === "e" || exponent === "E") {
      this.at += 1
      const sign = this.peek()
      if (sign === "+" || sign === "-") this.at += 1
      this.digits("Expected a digit in the exponent.")
    }
  }

  private digits(expected: string) {
    if (!digits.test(this.peek() ?? "")) this.unexpected(expected)
    while (digits.test(this.peek() ?? "")) this.at += 1
  }
}

export function jsonSyntaxError(text: string): JsonSyntaxError | null {
  try {
    new Scanner(text).run()
    return null
  } catch (error) {
    if (!(error instanceof Stop)) throw error
    return { ...lineAndColumn(text, error.offset), message: error.reason }
  }
}
