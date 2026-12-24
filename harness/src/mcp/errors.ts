export const connectionClosed = -32000
export const requestTimeout = -32001

export class McpError extends Error {
  readonly code: number

  constructor(code: number, message: string) {
    super(`MCP error ${code}: ${message}`)
    this.name = "McpError"
    this.code = code
  }
}

export class McpHttpError extends Error {
  readonly status: number

  constructor(status: number, message: string) {
    super(`MCP HTTP ${status}: ${message}`)
    this.name = "McpHttpError"
    this.status = status
  }
}
