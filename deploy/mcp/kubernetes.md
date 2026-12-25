# Connect a Kubernetes cluster

With this recipe, an agent can look at pods, logs, events, workloads, nodes, and CPU and memory use of the cluster that Observebase runs in.
It can't change anything, and it can't read Secrets or ConfigMaps.

It uses [kubernetes-mcp-server](https://github.com/containers/kubernetes-mcp-server) 0.2.0 and four files:

| File | What it holds |
| --- | --- |
| [`kubernetes.rbac.yaml`](kubernetes.rbac.yaml) | A service account that can only `get` and `list`, and its token |
| [`kubernetes.binding.yaml`](kubernetes.binding.yaml) | The binding that gives it this access in the whole cluster |
| [`kubernetes.server.yaml`](kubernetes.server.yaml) | Values for the chart of the MCP server |
| [`kubernetes.values.yaml`](kubernetes.values.yaml) | Values for the Observebase chart: the source, its secret and the tools to approve |

Observebase sends the token of the service account with each request, and the MCP server passes it on to the Kubernetes API.
The MCP server has no access of its own, so a request without a token gets nothing.

## Before you start

- Observebase runs from its [Helm chart](https://docs.observebase.com/operate/kubernetes/) in the namespace `observebase`.
  For another namespace, change it in `kubernetes.rbac.yaml` and `kubernetes.binding.yaml`.
- You can create a ClusterRole and a ClusterRoleBinding.
- For CPU and memory use, the cluster runs the [Metrics Server](https://github.com/kubernetes-sigs/metrics-server).

Run the commands in this folder.

## Set it up

1. Create the service account, its token, its role and the binding:

   ```sh
   kubectl apply -f kubernetes.rbac.yaml -f kubernetes.binding.yaml
   ```

   To let the agent see only some namespaces, leave out the binding, and [bind the role in each namespace](#limit-it-to-some-namespaces).

2. Install the MCP server:

   ```sh
   helm upgrade --install kubernetes-mcp-server \
     oci://ghcr.io/containers/charts/kubernetes-mcp-server --version 0.2.0 \
     --namespace kubernetes-mcp-server --create-namespace \
     --values kubernetes.server.yaml --wait
   ```

3. Allow the domain `kubernetes-mcp-server.kubernetes-mcp-server.svc.cluster.local`, so that Observebase can connect to it.
   If your values set `outboundDomains`, add it to that list.
   Otherwise, add it in **Settings** > **Outbound access**.

4. Copy `env` and `mcpSources` from `kubernetes.values.yaml` into your own values file, and upgrade Observebase with it.
   Add the entries to the lists that you already have, because Helm replaces a list instead of joining two.

   At its start, the server discovers the tools and approves the ones in the file.

5. On the **Datasources** page, check that the source **Kubernetes** has 11 approved tools.
   Without the Metrics Server, `nodes_top` and `pods_top` answer that the metrics API is not available.

If the source has no approved tools, see [Troubleshoot a source](https://docs.observebase.com/operate/mcp-sources/#troubleshoot-a-source).
After you fix the cause, restart Observebase, because it approves the tools in the file only when it starts.

To try it, ask Observer on the **Home** page: "Which pods restarted in the last hour, and why?"

## What the agent can see

- The role leaves out Secrets, ConfigMaps, `exec`, and the kubelet API of the nodes.
  To let the agent read another kind, such as a custom resource, add it to the role with the verbs `get` and `list`.
- A pod's description includes the environment variables written in its spec.
  A password there is visible to the agent and to the model provider, so keep passwords in Secrets.
- Logs can hold personal data and secrets too.
  To leave out logs, remove `pods/log` from the role and `pods_log` from both lists of tools.
- Observebase cuts a result at 12 KiB.
  In a large cluster, the agent gets better answers when it asks about one namespace.

### Limit it to some namespaces

Bind the role in each namespace that the agent may see, instead of applying `kubernetes.binding.yaml`:

```sh
kubectl -n shop create rolebinding observebase-kubernetes-reader \
  --clusterrole=observebase-kubernetes-reader \
  --serviceaccount=observebase:observebase-kubernetes-reader
```

If you applied that file before, delete its binding with `kubectl delete -f kubernetes.binding.yaml`.

The agent then has to name a namespace in each call, and can't see nodes or the list of namespaces.
Say in the `description` of the source which namespaces there are.

### Connect another cluster

Install the MCP server in the other cluster, and make it reachable over `https` at a name that Observebase can look up.
Create the service account there too, and store its token in a Secret beside Observebase.
Add a second source with its own `uid`, `url` and `secretEnv`.
This part isn't tested.

## Without internet access

On a machine with internet access, copy the image to your registry and download the chart:

```sh
docker pull quay.io/containers/kubernetes_mcp_server:v0.2.0@sha256:2435ffc744a763df4df29369b222ff4dac98a23ac10493ecf464b7ececd483e0
docker tag quay.io/containers/kubernetes_mcp_server@sha256:2435ffc744a763df4df29369b222ff4dac98a23ac10493ecf464b7ececd483e0 \
  registry.example.com/containers/kubernetes_mcp_server:v0.2.0
docker push registry.example.com/containers/kubernetes_mcp_server:v0.2.0
helm pull oci://ghcr.io/containers/charts/kubernetes-mcp-server --version 0.2.0
```

Then install the chart from the file `kubernetes-mcp-server-0.2.0.tgz`, with `--set image.registry=registry.example.com --set image.version=v0.2.0`.
The copy can have another digest, so this leaves out the pinned one.

## Replace the token

The token doesn't expire.
To replace it, delete its Secret, create it again, and restart Observebase:

```sh
kubectl -n observebase delete secret observebase-kubernetes-reader
kubectl apply -f kubernetes.rbac.yaml
kubectl -n observebase rollout restart deployment observebase
```

The old token stops working within seconds after the Secret is gone.

## Remove it

Remove the entries from your values, and upgrade Observebase.
Then remove the server and the role:

```sh
helm uninstall kubernetes-mcp-server --namespace kubernetes-mcp-server
kubectl delete --ignore-not-found -f kubernetes.binding.yaml -f kubernetes.rbac.yaml
```

If you bound the role in some namespaces, delete the RoleBinding in each:

```sh
kubectl -n shop delete rolebinding observebase-kubernetes-reader
```
