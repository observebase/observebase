const methods = [
  "get",
  "put",
  "post",
  "delete",
  "options",
  "head",
  "patch",
  "trace",
]

const schemaRef = "#/components/schemas/"
const responseRef = "#/components/responses/"

function isJsonMedia(mediaType) {
  const base = mediaType.split(";")[0].trim().toLowerCase()
  return base === "application/json" || base.endsWith("+json")
}

function identifier(name) {
  return `schema${name.replace(/[^A-Za-z0-9_$]/g, "_")}`
}

function key(name) {
  if (/^[1-9][0-9]*$/.test(name)) return name
  return /^[A-Za-z_$][A-Za-z0-9_$]*$/.test(name) ? name : JSON.stringify(name)
}

function refName(ref, prefix) {
  if (typeof ref !== "string" || !ref.startsWith(prefix)) {
    throw new Error(`unsupported $ref ${JSON.stringify(ref)}`)
  }
  return ref.slice(prefix.length).replace(/~1/g, "/").replace(/~0/g, "~")
}

function literal(value) {
  return value === null ? "z.null()" : `z.literal(${JSON.stringify(value)})`
}

function union(members) {
  return members.length === 1 ? members[0] : `z.union([${members.join(", ")}])`
}

export function zodModule(document, { header = "" } = {}) {
  const schemas = document.components?.schemas ?? {}
  const emitted = new Set()
  const visiting = new Set()
  const lazy = new Set()
  const definitions = new Map()

  function reference(name) {
    if (!Object.hasOwn(schemas, name)) {
      throw new Error(`$ref to unknown schema ${JSON.stringify(name)}`)
    }
    if (emitted.has(name)) return identifier(name)
    if (!visiting.has(name)) {
      visit(name)
      return identifier(name)
    }
    lazy.add(name)
    return `z.lazy(() => ${identifier(name)})`
  }

  function objectExpr(schema) {
    const properties = Object.entries(schema.properties ?? {})
    const required = new Set(schema.required ?? [])
    const extra = schema.additionalProperties
    if (properties.length === 0) {
      if (extra === false) return "z.strictObject({})"
      const values =
        extra === undefined || extra === true ? "z.unknown()" : expr(extra)
      return `z.record(z.string(), ${values})`
    }
    const shape = properties
      .map(([name, property]) => {
        const value = expr(property)
        return `${key(name)}: ${required.has(name) || property.default !== undefined ? value : `z.exactOptional(${value})`}`
      })
      .join(", ")
    if (extra === false) return `z.strictObject({ ${shape} })`
    if (extra === true) return `z.looseObject({ ${shape} })`
    if (extra === undefined) return `z.object({ ${shape} })`
    return `z.catchall(z.object({ ${shape} }), ${expr(extra)})`
  }

  function baseExpr(schema) {
    if (schema.$ref !== undefined)
      return reference(refName(schema.$ref, schemaRef))
    if (schema.allOf !== undefined) {
      const parts = schema.allOf.map(expr)
      return parts.reduce((left, right) => `z.intersection(${left}, ${right})`)
    }
    if (schema.oneOf !== undefined) return union(schema.oneOf.map(expr))
    if (schema.anyOf !== undefined) return union(schema.anyOf.map(expr))
    if (schema.enum !== undefined) {
      if (
        schema.enum.length > 0 &&
        schema.enum.every((v) => typeof v === "string")
      ) {
        return schema.enum.length === 1
          ? literal(schema.enum[0])
          : `z.enum(${JSON.stringify(schema.enum)})`
      }
      return union(schema.enum.map(literal))
    }
    switch (schema.type) {
      case "string":
        return "z.string()"
      case "integer":
      case "number":
        return "z.number()"
      case "boolean":
        return "z.boolean()"
      case "array":
        return `z.array(${expr(schema.items ?? {})})`
      case "object":
        return objectExpr(schema)
      case undefined:
        if (
          schema.properties !== undefined ||
          schema.additionalProperties !== undefined
        ) {
          return objectExpr(schema)
        }
        return "z.unknown()"
      default:
        throw new Error(
          `unsupported schema type ${JSON.stringify(schema.type)}`
        )
    }
  }

  function expr(schema) {
    const base = baseExpr(schema)
    if (schema.nullable !== true || base === "z.unknown()") return base
    if (schema.enum !== undefined && schema.enum.includes(null)) return base
    return `z.nullable(${base})`
  }

  function visit(name) {
    visiting.add(name)
    const body = expr(schemas[name])
    visiting.delete(name)
    emitted.add(name)
    definitions.set(name, body)
  }

  for (const name of Object.keys(schemas)) {
    if (!emitted.has(name)) visit(name)
  }

  const componentResponses = document.components?.responses ?? {}
  function responseExpr(response) {
    if (response.$ref !== undefined) {
      const name = refName(response.$ref, responseRef)
      if (!Object.hasOwn(componentResponses, name)) {
        throw new Error(`$ref to unknown response ${JSON.stringify(name)}`)
      }
      return responseExpr(componentResponses[name])
    }
    const json = Object.entries(response.content ?? {}).filter(([media]) =>
      isJsonMedia(media)
    )
    if (json.length === 0) return "null"
    return expr(json[0][1].schema ?? {})
  }

  const operations = []
  for (const [path, item] of Object.entries(document.paths ?? {})) {
    if (item.$ref !== undefined) throw new Error(`unresolved path item ${path}`)
    const entries = []
    for (const method of methods) {
      const operation = item[method]
      if (operation === undefined) continue
      const statuses = Object.entries(operation.responses ?? {}).map(
        ([status, response]) => `${key(status)}: ${responseExpr(response)}`
      )
      entries.push(`${method}: { ${statuses.join(", ")} }`)
    }
    if (entries.length > 0)
      operations.push(`  ${JSON.stringify(path)}: { ${entries.join(", ")} },`)
  }

  const lines = []
  if (header !== "") lines.push(header)
  lines.push('import * as z from "zod/mini"', "")
  if (lazy.size > 0)
    lines.push('import type { components } from "./schema.gen"', "")
  for (const [name, body] of definitions) {
    const type = lazy.has(name)
      ? `: z.ZodMiniType<components["schemas"][${JSON.stringify(name)}]>`
      : ""
    lines.push(`const ${identifier(name)}${type} = ${body}`)
  }
  lines.push("", "export const componentSchemas = {")
  for (const name of definitions.keys())
    lines.push(`  ${key(name)}: ${identifier(name)},`)
  lines.push(
    "}",
    "",
    "export const responseSchemas = {",
    ...operations,
    "}",
    ""
  )
  return lines.join("\n")
}
