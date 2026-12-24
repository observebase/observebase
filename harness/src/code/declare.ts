import { isRecord } from "../narrow"

const maxDepth = 4
const maxEnum = 12
const identifier = /^[A-Za-z_$][\w$]*$/

export type Declared = {
  name: string
  inputSchema: Record<string, unknown>
  outputSchema?: Record<string, unknown> | undefined
}

function keyOf(name: string): string {
  return identifier.test(name) ? name : JSON.stringify(name)
}

function union(types: readonly string[]): string {
  const unique = [...new Set(types)]
  return unique.includes("unknown") ? "unknown" : unique.join(" | ")
}

function grouped(type: string): string {
  return type.includes(" | ") ? `(${type})` : type
}

function typed(schema: Record<string, unknown>): boolean {
  return [
    "type",
    "properties",
    "items",
    "enum",
    "const",
    "anyOf",
    "oneOf",
  ].some((key) => key in schema)
}

function literal(value: unknown): string {
  const text = JSON.stringify(value)
  return typeof text === "string" ? text : "unknown"
}

function kindOf(value: unknown): string {
  switch (typeof value) {
    case "string":
      return "string"
    case "number":
      return "number"
    case "boolean":
      return "boolean"
  }
  return "unknown"
}

function objectType(schema: Record<string, unknown>, depth: number): string {
  const properties = schema["properties"]
  const required = Array.isArray(schema["required"])
    ? schema["required"].filter((r): r is string => typeof r === "string")
    : []
  if (!isRecord(properties) || Object.keys(properties).length === 0) {
    const extra = schema["additionalProperties"]
    const value = isRecord(extra) ? typeOf(extra, depth + 1) : "unknown"
    return `Record<string, ${value}>`
  }
  const fields = Object.entries(properties).map(
    ([name, property]) =>
      `${keyOf(name)}${required.includes(name) ? "" : "?"}: ${typeOf(property, depth + 1)}`
  )
  return `{ ${fields.join("; ")} }`
}

function namedType(
  name: unknown,
  schema: Record<string, unknown>,
  depth: number
): string {
  switch (name) {
    case "string":
      return "string"
    case "number":
    case "integer":
      return "number"
    case "boolean":
      return "boolean"
    case "null":
      return "null"
    case "array": {
      const items = schema["items"]
      return `${grouped(isRecord(items) ? typeOf(items, depth + 1) : "unknown")}[]`
    }
    case "object":
      return objectType(schema, depth)
  }
  return "unknown"
}

export function typeOf(schema: unknown, depth = 0): string {
  if (!isRecord(schema) || depth > maxDepth) {
    return "unknown"
  }
  if ("const" in schema) {
    return literal(schema["const"])
  }
  const values = schema["enum"]
  if (Array.isArray(values) && values.length > maxEnum) {
    return union(values.map(kindOf))
  }
  if (Array.isArray(values) && values.length > 0) {
    return union(values.map(literal))
  }
  const type = schema["type"]
  if (Array.isArray(type)) {
    return union(type.map((t) => namedType(t, schema, depth)))
  }
  if (typeof type === "string") {
    return namedType(type, schema, depth)
  }
  if ("properties" in schema) {
    return objectType(schema, depth)
  }
  if ("items" in schema) {
    return namedType("array", schema, depth)
  }
  for (const key of ["anyOf", "oneOf"]) {
    const members = schema[key]
    if (Array.isArray(members)) {
      const kinds = members.filter(
        (m): m is Record<string, unknown> => isRecord(m) && typed(m)
      )
      if (kinds.length > 0) {
        return union(kinds.map((m) => typeOf(m, depth)))
      }
    }
  }
  return "unknown"
}

export function declarations(tools: readonly Declared[]): string {
  const lines = tools.map((tool) => {
    const output =
      tool.outputSchema === undefined ? "any" : typeOf(tool.outputSchema)
    return `  ${keyOf(tool.name)}(input: ${typeOf(tool.inputSchema)}): Promise<${output}>`
  })
  return [
    "declare const tools: {",
    ...lines,
    "}",
    "declare const console: { log(...values: unknown[]): void }",
  ].join("\n")
}
