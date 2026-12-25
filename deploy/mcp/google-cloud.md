# Connect Google Cloud

With this recipe, an agent can look at logs in Cloud Logging, which include the audit logs of what changed, and at metrics in Cloud Monitoring.
It can't change anything.

It uses [MCP Toolbox](https://github.com/googleapis/mcp-toolbox) 1.21.0 from Google and two files:

| File | What it holds |
| --- | --- |
| [`google-cloud.server.yaml`](google-cloud.server.yaml) | The MCP server, for Kubernetes |
| [`google-cloud.values.yaml`](google-cloud.values.yaml) | Values for the Observebase chart: the source, its secret and the tools to approve |

The MCP server signs in to Google Cloud itself, so whoever can call it can read what it reads.
It therefore listens only inside its pod, behind a small nginx that refuses every request without the token that you create below.

The recipe is tested without a Google Cloud account: the tools are found and approved, and a call gets as far as the sign-in to Google Cloud.
The roles and the steps for GKE come from the Google Cloud documentation.

## Before you start

- Observebase runs from its [Helm chart](https://docs.observebase.com/operate/kubernetes/) in the namespace `observebase`.
- The cluster can reach `https://logging.googleapis.com` and `https://monitoring.googleapis.com`.
- You can grant roles in the project.

Run the commands in this folder.

## Set it up

1. Let the MCP server read logs and metrics.
   On GKE with [Workload Identity Federation](https://docs.cloud.google.com/kubernetes-engine/docs/how-to/workload-identity), grant two roles to its service account:

   ```sh
   for role in roles/logging.viewer roles/monitoring.viewer; do
     gcloud projects add-iam-policy-binding projects/PROJECT_ID --role=$role --condition=None \
       --member=principal://iam.googleapis.com/projects/PROJECT_NUMBER/locations/global/workloadIdentityPools/PROJECT_ID.svc.id.goog/subject/ns/google-cloud-mcp-server/sa/google-cloud-mcp-server
   done
   ```

   In any other cluster, grant them to an IAM service account instead, and [store its key](#outside-gke).

2. In `google-cloud.server.yaml`, set `project` to your project.

3. Create the namespace, and a token that only Observebase and the MCP server know:

   ```sh
   kubectl create namespace google-cloud-mcp-server
   TOKEN="$(openssl rand -hex 32)"
   printf 'Bearer %s' "$TOKEN" | kubectl -n google-cloud-mcp-server create secret generic google-cloud-mcp-server-access \
     --from-file=authorization=/dev/stdin
   printf 'Bearer %s' "$TOKEN" | kubectl -n observebase create secret generic observebase-google-cloud \
     --from-file=authorization=/dev/stdin
   ```

4. Install the MCP server:

   ```sh
   kubectl apply -f google-cloud.server.yaml
   kubectl -n google-cloud-mcp-server rollout status deployment google-cloud-mcp-server
   ```

5. Allow the domain `google-cloud-mcp-server.google-cloud-mcp-server.svc.cluster.local`, so that Observebase can connect to it.
   If your values set `outboundDomains`, add it to that list.
   Otherwise, add it in **Settings** > **Outbound access**.

6. Copy `env` and `mcpSources` from `google-cloud.values.yaml` into your own values file, and upgrade Observebase with it.
   Add the entries to the lists that you already have, because Helm replaces a list instead of joining two.

   At its start, the server discovers the tools and approves the ones in the file.

7. On the **Datasources** page, check that the source **Google Cloud** has 3 approved tools.

If the source has no approved tools, see [Troubleshoot a source](https://docs.observebase.com/operate/mcp-sources/#troubleshoot-a-source).
After you fix the cause, restart Observebase, because it approves the tools in the file only when it starts.

To try it, ask Observer on the **Home** page: "Which errors did the checkout service log in the last hour, and what changed before them?"

## What the agent can see

- The roles decide what the agent can read.
  **Logs Viewer** leaves out the Data Access audit logs, which can hold personal data.
- Logs can hold secrets too.
  To leave them out, don't grant `roles/logging.viewer`, and remove the logging tools from both files.
- `query_metrics` takes the project in each call, so name the project in the `description`.
- Observebase cuts a result at 12 KiB.
  The agent gets better answers when it asks for one resource and a short time.

## Outside GKE

After step 3, store a key of the IAM service account in a Secret that the MCP server reads:

```sh
kubectl -n google-cloud-mcp-server create secret generic google-cloud-mcp-server \
  --from-file=application_default_credentials.json=key.json
```

Then go on with step 4.
Without a way to sign in, the server doesn't start.

## Why not Google's own MCP servers

Google hosts [MCP servers](https://docs.cloud.google.com/mcp/supported-products) for many products.
They want an access token that is valid for hours at most, and Observebase sends a secret that stays the same.

## Remove it

Remove the entries from your values, and upgrade Observebase.
Then remove the server and the token:

```sh
kubectl delete -f google-cloud.server.yaml
kubectl -n observebase delete secret observebase-google-cloud
```

Then remove the roles in Google Cloud.
