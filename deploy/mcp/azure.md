# Connect Azure

With this recipe, an agent can look at metrics and logs in Azure Monitor, at the activity log, and at the health of resources and of Azure itself.
It can't change anything.

It uses the [Azure MCP Server](https://github.com/microsoft/mcp/tree/main/servers/Azure.Mcp.Server) 3.0.3 and two files:

| File | What it holds |
| --- | --- |
| [`azure.server.yaml`](azure.server.yaml) | The MCP server, for Kubernetes |
| [`azure.values.yaml`](azure.values.yaml) | Values for the Observebase chart: the source, its secret and the tools to approve |

The MCP server signs in to Azure itself, so whoever can call it can read what it reads.
It therefore listens only inside its pod, behind a small nginx that refuses every request without the token that you create below.

The recipe is tested without an Azure account: the tools are found and approved, and a call gets as far as the sign-in to Azure.
The role and the steps for AKS come from the Azure documentation.

## Before you start

- Observebase runs from its [Helm chart](https://docs.observebase.com/operate/kubernetes/) in the namespace `observebase`.
- The cluster can reach the Azure APIs.
- You can create a managed identity and assign a role to it.

Run the commands in this folder.

## Set it up

1. Create an identity for the MCP server that can only read monitoring data.
   On AKS with [Microsoft Entra Workload ID](https://learn.microsoft.com/en-us/azure/aks/workload-identity-deploy-cluster):

   ```sh
   az identity create --name observebase-reader --resource-group my-group
   az role assignment create --role "Monitoring Reader" --scope /subscriptions/SUBSCRIPTION_ID \
     --assignee-object-id "$(az identity show --name observebase-reader --resource-group my-group --query principalId --output tsv)" \
     --assignee-principal-type ServicePrincipal
   az identity federated-credential create --name azure-mcp-server \
     --identity-name observebase-reader --resource-group my-group \
     --issuer "$(az aks show --name my-cluster --resource-group my-group --query oidcIssuerProfile.issuerUrl --output tsv)" \
     --subject system:serviceaccount:azure-mcp-server:azure-mcp-server \
     --audience api://AzureADTokenExchange
   ```

   To let the agent see less, use a resource group as the scope.
   Tools that ask about the whole subscription, such as `resourcehealth_health-events_list`, may then fail or show less.
   In any other cluster, create a service principal with the role instead, and [store its secret](#outside-aks).

2. In `azure.server.yaml`, add the client ID of the identity to the ServiceAccount:

   ```yaml
   annotations:
     azure.workload.identity/client-id: CLIENT_ID
   ```

3. Create the namespace, and a token that only Observebase and the MCP server know:

   ```sh
   kubectl create namespace azure-mcp-server
   TOKEN="$(openssl rand -hex 32)"
   printf 'Bearer %s' "$TOKEN" | kubectl -n azure-mcp-server create secret generic azure-mcp-server-access \
     --from-file=authorization=/dev/stdin
   printf 'Bearer %s' "$TOKEN" | kubectl -n observebase create secret generic observebase-azure \
     --from-file=authorization=/dev/stdin
   ```

4. Install the MCP server:

   ```sh
   kubectl apply -f azure.server.yaml
   kubectl -n azure-mcp-server rollout status deployment azure-mcp-server
   ```

5. Allow the domain `azure-mcp-server.azure-mcp-server.svc.cluster.local`, so that Observebase can connect to it.
   If your values set `outboundDomains`, add it to that list.
   Otherwise, add it in **Settings** > **Outbound access**.

6. Copy `env` and `mcpSources` from `azure.values.yaml` into your own values file, and upgrade Observebase with it.
   Add the entries to the lists that you already have, because Helm replaces a list instead of joining two.

   At its start, the server discovers the tools and approves the ones in the file.

7. On the **Datasources** page, check that the source **Azure** has 11 approved tools.

If the source has no approved tools, see [Troubleshoot a source](https://docs.observebase.com/operate/mcp-sources/#troubleshoot-a-source).
After you fix the cause, restart Observebase, because it approves the tools in the file only when it starts.

To try it, ask Observer on the **Home** page: "What changed in the resource group shop today, and is any resource unhealthy?"

## What the agent can see

- The role decides what the agent can read.
  **Monitoring Reader** can also see the settings of all resources in its scope, but not the content of a storage account or a Key Vault.
- Logs can hold personal data and secrets.
  To leave them out, remove `monitor_workspace_log_query` and `monitor_resource_log_query` from both lists of tools.
- The recipe turns off the telemetry that the MCP server sends to Microsoft.
- Observebase cuts a result at 12 KiB.
  The agent gets better answers when it asks for one resource and a short time.

## Outside AKS

After step 3, store the sign-in data of the service principal in a Secret that the MCP server reads:

```sh
kubectl -n azure-mcp-server create secret generic azure-mcp-server \
  --from-literal=AZURE_TENANT_ID=... --from-literal=AZURE_CLIENT_ID=... --from-literal=AZURE_CLIENT_SECRET=...
```

Then go on with step 4.

## Remove it

Remove the entries from your values, and upgrade Observebase.
Then remove the server and the token:

```sh
kubectl delete -f azure.server.yaml
kubectl -n observebase delete secret observebase-azure
```

Then delete the identity in Azure.
