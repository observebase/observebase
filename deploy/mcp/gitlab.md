# Connect GitLab

With this recipe, an agent can look at commits, merge requests, files, releases, and pipelines with their jobs and logs in the projects that you choose.
It can't change anything.

It uses the [MCP server that is part of GitLab](https://docs.gitlab.com/user/model_context_protocol/mcp_server/), so there is nothing to install.
It is tested with GitLab 19.7.
Older versions have other tools, and before 19.5 the MCP server can be off.

[`gitlab.values.yaml`](gitlab.values.yaml) holds values for the Observebase chart: the source, its secret and the tools to approve.

The server also offers tools that write, and Observebase can't ask it to leave them out.
Two things keep them from the agent: Observebase calls only the approved tools, and the token has no permission to change anything.

## Before you start

- Observebase runs from its [Helm chart](https://docs.observebase.com/operate/kubernetes/) in the namespace `observebase`.
- GitLab is reachable over `https`, at a name that Observebase can look up and with a certificate that it trusts.
- An administrator hasn't turned off [access to the MCP server](https://docs.gitlab.com/administration/settings/visibility_and_access_controls/#allow-access-to-the-mcp-server).

Run the commands in this folder.

## Set it up

1. In GitLab, create a user that is only for Observebase, and give it the role **Reporter** in the projects that the agent may see.

2. As that user, create a [fine-grained personal access token](https://docs.gitlab.com/auth/tokens/fine_grained_access_tokens/) for these projects or their group, with these permissions:

   | Tab | Resource | Permission |
   | --- | --- | --- |
   | User | MCP tool | Execute |
   | Group and project | Code | Read |
   | Group and project | Global Search | Use |
   | Group and project | Job | Read |
   | Group and project | Merge Request | Read |
   | Group and project | Pipeline | Read |
   | Group and project | Project | Read |
   | Group and project | Release | Read |
   | Group and project | Repository | Read |

   The MCP server refuses every other kind of access token, also those of a project or a group.

3. Store it in a Secret.
   In bash or zsh, run this, paste the token, and press Enter.
   Nothing appears while you do:

   ```sh
   read -rs TOKEN
   ```

   Then create the Secret:

   ```sh
   printf 'Bearer %s' "$TOKEN" | kubectl -n observebase create secret generic observebase-gitlab \
     --from-file=authorization=/dev/stdin
   ```

4. Allow the domain of your GitLab, so that Observebase can connect to it.
   If your values set `outboundDomains`, add it to that list.
   Otherwise, add it in **Settings** > **Outbound access**.

5. Copy `env` and `mcpSources` from `gitlab.values.yaml` into your own values file, and set `url` to the address of your GitLab.
   For GitLab.com, use `https://gitlab.com/api/v4/mcp` and remove `allowPrivate`.
   Add the entries to the lists that you already have, because Helm replaces a list instead of joining two.
   Name your main projects in the `description`, so that the agent knows where to look.

6. Upgrade Observebase with your values file.
   At its start, the server discovers the tools and approves the ones in the file.

7. On the **Datasources** page, check that the source **GitLab** has 13 approved tools.

If the source has no approved tools, see [Troubleshoot a source](https://docs.observebase.com/operate/mcp-sources/#troubleshoot-a-source).
After you fix the cause, restart Observebase, because it approves the tools in the file only when it starts.

To try it, ask Observer on the **Home** page: "Why did the last pipeline of shop/checkout fail?"

## What the agent can see

- The token reads only the projects that it is made for, and only as far as the role of its user allows.
  For any other private project, GitLab answers that it isn't found.
- The token can also read public projects.
- When a permission is missing, most answers name it.
  Some leave out the data instead, and a public project can answer with only what everybody sees.
  So if something seems to be missing, check the permissions first.
- Files and logs can hold secrets.
  To leave out logs, remove the permission **Job** from the token.
  Removing `get_job` from the file isn't enough: a tool that is already approved stays approved until an Admin withdraws it on the **Datasources** page.
- Observebase cuts a result at 12 KiB.
  The agent gets better answers when it asks for one file or one job.

After an upgrade of GitLab, look at the source on the **Datasources** page.
Observebase stops using a tool whose description or parameters changed, until an Admin approves the change.

## Without internet access

Observebase connects only to your GitLab, so the recipe works as it is.

## Replace the token

The token expires after at most 365 days, unless an administrator allows a longer time.
Before it does, create a new one.
In bash or zsh, run this, paste the token, and press Enter:

```sh
read -rs TOKEN
```

Then replace the Secret, and restart Observebase:

```sh
kubectl -n observebase delete secret observebase-gitlab
printf 'Bearer %s' "$TOKEN" | kubectl -n observebase create secret generic observebase-gitlab \
  --from-file=authorization=/dev/stdin
kubectl -n observebase rollout restart deployment observebase
```

Then revoke the old token in GitLab.
It stops working at once.

## Remove it

Remove the entries from your values, and upgrade Observebase.
Then delete the Secret, and revoke the token in GitLab:

```sh
kubectl -n observebase delete secret observebase-gitlab
```
