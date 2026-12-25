# Setup recipes for MCP sources

Observer and your own agents can use the tools of other MCP servers, which Observebase calls [MCP sources](https://docs.observebase.com/operate/mcp-sources/).
Each recipe here runs one server in your own network, gives it read access only, and names the tools to approve.

| Recipe | Server | Tested with |
| --- | --- | --- |
| [AWS](aws.md) | [AWS API MCP Server](https://github.com/awslabs/mcp/tree/main/src/aws-api-mcp-server) | 1.6.2, with an emulated AWS API |
| [Kubernetes](kubernetes.md) | [kubernetes-mcp-server](https://github.com/containers/kubernetes-mcp-server) | 0.2.0, on Kubernetes 1.34 |

## What every recipe does

- It pins the server by version and digest, because a new version can change what a tool does.
  Observebase also stops using a tool whose description or parameters change, until an Admin approves the change.
- Read access comes from the credential, not from the MCP server's own read-only switch.
  The switch and the list of approved tools only narrow it further.
- The source starts with `audience: admins`.
  Everyone who can use a source sees what its credential can read, whatever access they have themselves.
  To open it to all users, set `audience: everyone`.
- It approves only tools that the server marks as read-only.
- It works without internet access, once the images are in your registry.

The MCP servers are separate projects with their own licenses and releases.
Before you update one, read its release notes, and test the recipe again.
