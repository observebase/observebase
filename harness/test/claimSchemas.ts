import { readdirSync, readFileSync } from "node:fs"
import { join } from "node:path"
import { ToolError } from "../src/protocol"

type Schema = {
  type?: string
  properties?: Record<string, Schema>
  required?: string[]
  additionalProperties?: boolean
  items?: Schema
  enum?: unknown[]
  minimum?: number
  maximum?: number
  minLength?: number
  maxLength?: number
  minItems?: number
  maxItems?: number
  format?: string
}

const schemasDir = join(
  import.meta.dir,
  "..",
  "..",
  "spec",
  "examples",
  "agent",
  "claims"
)

const schemas = new Map<string, Schema>(
  readdirSync(schemasDir)
    .filter((file) => file.endsWith(".json"))
    .map((file): [string, Schema] => [
      file.slice(0, -".json".length),
      JSON.parse(readFileSync(join(schemasDir, file), "utf8")) as Schema,
    ])
)

export const claimTools: ReadonlySet<string> = new Set(schemas.keys())

const uuid = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i

function problemOf(path: string, value: unknown, schema: Schema): string {
  if (value === undefined) {
    return ""
  }
  switch (schema.type) {
    case "object": {
      if (typeof value !== "object" || value === null || Array.isArray(value)) {
        return `${path} must be an object`
      }
      const record = value as Record<string, unknown>
      for (const key of schema.required ?? []) {
        if (record[key] === undefined) {
          return `${path}.${key} is required`
        }
      }
      for (const [key, item] of Object.entries(record)) {
        const sub = schema.properties?.[key]
        if (sub === undefined) {
          if (schema.additionalProperties === false && item !== undefined) {
            return `unknown field ${JSON.stringify(key)} at ${path}`
          }
          continue
        }
        const problem = problemOf(`${path}.${key}`, item, sub)
        if (problem !== "") {
          return problem
        }
      }
      return ""
    }
    case "array": {
      if (!Array.isArray(value)) {
        return `${path} must be an array`
      }
      if (schema.minItems !== undefined && value.length < schema.minItems) {
        return `${path} takes at least ${String(schema.minItems)} items`
      }
      if (schema.maxItems !== undefined && value.length > schema.maxItems) {
        return `${path} takes at most ${String(schema.maxItems)} items`
      }
      for (const [i, item] of value.entries()) {
        const problem =
          schema.items === undefined
            ? ""
            : problemOf(`${path}[${String(i)}]`, item, schema.items)
        if (problem !== "") {
          return problem
        }
      }
      return ""
    }
    case "string": {
      if (typeof value !== "string") {
        return `${path} must be a string`
      }
      const runes = Array.from(value).length
      if (schema.minLength !== undefined && runes < schema.minLength) {
        return `${path} is too short`
      }
      if (schema.maxLength !== undefined && runes > schema.maxLength) {
        return `${path} must be at most ${String(schema.maxLength)} characters`
      }
      if (schema.format === "uuid" && !uuid.test(value)) {
        return `${path} must be a UUID`
      }
      break
    }
    case "integer":
    case "number": {
      if (typeof value !== "number" || !Number.isFinite(value)) {
        return `${path} must be a number`
      }
      if (schema.type === "integer" && !Number.isInteger(value)) {
        return `${path} must be an integer`
      }
      if (schema.minimum !== undefined && value < schema.minimum) {
        return `${path} must be at least ${String(schema.minimum)}`
      }
      if (schema.maximum !== undefined && value > schema.maximum) {
        return `${path} must be at most ${String(schema.maximum)}`
      }
      break
    }
    case "boolean":
      if (typeof value !== "boolean") {
        return `${path} must be a boolean`
      }
      break
  }
  if (schema.enum !== undefined && !schema.enum.includes(value)) {
    return `${path} must be one of ${schema.enum.join(", ")}`
  }
  return ""
}

export function checkClaimInput(tool: string, input: unknown): void {
  const schema = schemas.get(tool)
  if (schema === undefined) {
    throw new Error(`no exported schema for ${tool}`)
  }
  const problem = problemOf(tool, JSON.parse(JSON.stringify(input)), schema)
  if (problem !== "") {
    throw new ToolError("invalid_request", problem)
  }
}
