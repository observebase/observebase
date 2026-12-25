# Connect GitHub

With this recipe, an agent can look at commits, pull requests, files, releases, and GitHub Actions runs and their logs in the repositories that you choose.
It can't change anything.

It uses [GitHub's MCP server](https://github.com/github/github-mcp-server) 2.4.2, which runs in your own network, and two files:

| File | What it holds |
| --- | --- |
| [`github.server.yaml`](github.server.yaml) | The MCP server, for Kubernetes |
| [`github.values.yaml`](github.values.yaml) | Values for the Observebase chart: the source, its secret and the tools to approve |

Observebase sends a GitHub token with each request, and the MCP server passes it on to the GitHub API.
The MCP server has no token of its own, so a request without one is refused.

## Before you start

- Observebase runs from its [Helm chart](https://docs.observebase.com/operate/kubernetes/) in the namespace `observebase`.
- The cluster can reach `https://api.github.com`, or your own GitHub Enterprise Server.

Run the commands in this folder.

## Set it up

1. In GitHub, create a [fine-grained personal access token](https://docs.github.com/en/authentication/keeping-your-account-and-data-secure/managing-your-personal-access-tokens), if you can from an account that is only for Observebase:

   - Under **Repository access**, choose only the repositories that the agent may see.
   - Under **Permissions**, choose **Read-only** for **Actions**, **Commit statuses**, **Contents** and **Pull requests**.
     GitHub adds **Metadata** by itself.

2. Store it in a Secret.
   In bash or zsh, run this, paste the token, and press Enter.
   Nothing appears while you do:

   ```sh
   read -rs TOKEN
   ```

   Then create the Secret:

   ```sh
   printf 'Bearer %s' "$TOKEN" | kubectl -n observebase create secret generic observebase-github \
     --from-file=authorization=/dev/stdin
   ```

3. Install the MCP server:

   ```sh
   kubectl apply -f github.server.yaml
   kubectl -n github-mcp-server rollout status deployment github-mcp-server
   ```

4. Allow the domain `github-mcp-server.github-mcp-server.svc.cluster.local`, so that Observebase can connect to it.
   If your values set `outboundDomains`, add it to that list.
   Otherwise, add it in **Settings** > **Outbound access**.

5. Copy `env` and `mcpSources` from `github.values.yaml` into your own values file, and upgrade Observebase with it.
   Add the entries to the lists that you already have, because Helm replaces a list instead of joining two.
   Name your main repositories in the `description`, so that the agent knows where to look.

   At its start, the server discovers the tools and approves the ones in the file.

6. On the **Datasources** page, check that the source **GitHub** has 12 approved tools.

If the source has no approved tools, see [Troubleshoot a source](https://docs.observebase.com/operate/mcp-sources/#troubleshoot-a-source).
After you fix the cause, restart Observebase, because it approves the tools in the file only when it starts.
The list of tools doesn't show whether the token is right: a wrong token fails at the first call.

To try it, ask Observer on the **Home** page: "What was merged in acme/checkout in the last day?"

## What the agent can see

- The token decides which private repositories it can read.
  Any token can also read public repositories.
- GitHub doesn't let a fine-grained token read check runs in private repositories, so `pull_request_read` can't list them there.
  This doesn't affect the runs of GitHub Actions and their logs.
- `--lockdown-mode` makes the server leave out much of what people without push access wrote in public repositories, because such text can try to steer the agent.
  It is a filter, not a limit on access.
- Files and logs can hold secrets.
  To leave out logs, remove `get_job_logs` from the lists in both files.
- Observebase cuts a result at 12 KiB.
  The agent gets better answers when it asks for one file, or for the last lines of a log.

## GitHub Enterprise Server

Add the address of your server to `args` in `github.server.yaml`:

```yaml
- --gh-host=https://github.example.com
```

It has to be `https`.
The recipe isn't tested with GitHub Enterprise Server.

## Without internet access

GitHub.com needs internet access, but GitHub Enterprise Server doesn't.
Copy the image to your registry, and change `image` in `github.server.yaml`:

```sh
docker pull ghcr.io/github/github-mcp-server:v2.4.2@sha256:ee8e77d5aef64020a222d95900fc91064259dfd683b71db315c79a618d8eec97
docker tag ghcr.io/github/github-mcp-server@sha256:ee8e77d5aef64020a222d95900fc91064259dfd683b71db315c79a618d8eec97 \
  registry.example.com/github/github-mcp-server:v2.4.2
docker push registry.example.com/github/github-mcp-server:v2.4.2
```

The copy can have another digest, so leave out the pinned one.

## Replace the token

A fine-grained token can expire.
Before it does, create a new one.
In bash or zsh, run this, paste the token, and press Enter:

```sh
read -rs TOKEN
```

Then replace the Secret, and restart Observebase:

```sh
kubectl -n observebase delete secret observebase-github
printf 'Bearer %s' "$TOKEN" | kubectl -n observebase create secret generic observebase-github \
  --from-file=authorization=/dev/stdin
kubectl -n observebase rollout restart deployment observebase
```

Then delete the old token in GitHub.

## Remove it

Remove the entries from your values, and upgrade Observebase.
Then remove the server and the Secret, and delete the token in GitHub:

```sh
kubectl delete -f github.server.yaml
kubectl -n observebase delete secret observebase-github
```
