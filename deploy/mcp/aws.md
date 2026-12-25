# Connect AWS

With this recipe, an agent can look at CloudWatch alarms, metrics and logs, at what changed in CloudTrail and CloudFormation, and at the state of EC2, ECS, EKS, load balancers and RDS.
It can't change anything.

It uses the [AWS API MCP Server](https://github.com/awslabs/mcp/tree/main/src/aws-api-mcp-server) 1.6.2, which runs AWS CLI commands, and three files:

| File | What it holds |
| --- | --- |
| [`aws.policy.json`](aws.policy.json) | An IAM policy that lists what the agent may read |
| [`aws.server.yaml`](aws.server.yaml) | The MCP server, for Kubernetes |
| [`aws.values.yaml`](aws.values.yaml) | Values for the Observebase chart: the source, its secret and the tools to approve |

The MCP server signs in to AWS itself, so whoever can call it can read what it reads.
It therefore listens only inside its pod, behind a small nginx that refuses every request without the token that you create below.

The recipe is tested against an emulated AWS API, not against a real AWS account.
The IAM policy and the steps for EKS come from the AWS documentation.

## Before you start

- Observebase runs from its [Helm chart](https://docs.observebase.com/operate/kubernetes/) in the namespace `observebase`.
- The cluster can reach the AWS APIs, and `https://servicereference.us-east-1.amazonaws.com`.
  At its start, the MCP server gets the list of read-only operations from there, and it doesn't start without it.
- You can create an IAM role.

Run the commands in this folder.

## Set it up

1. Create an IAM role for the MCP server with the policy in `aws.policy.json`:

   ```sh
   aws iam create-policy --policy-name observebase-reader --policy-document file://aws.policy.json
   ```

   On EKS with [Pod Identity](https://docs.aws.amazon.com/eks/latest/userguide/pod-id-role.html), create a role that trusts `pods.eks.amazonaws.com`, attach the policy, and give the role to the service account:

   ```sh
   aws eks create-pod-identity-association --cluster-name my-cluster \
     --namespace aws-mcp-server --service-account aws-mcp-server \
     --role-arn arn:aws:iam::123456789012:role/observebase-reader
   ```

   In any other cluster, create a user with the policy instead, and [store its access key](#outside-eks).

2. In `aws.server.yaml`, set `AWS_REGION` to your main region.

3. Create the namespace, and a token that only Observebase and the MCP server know:

   ```sh
   kubectl create namespace aws-mcp-server
   TOKEN="$(openssl rand -hex 32)"
   printf 'Bearer %s' "$TOKEN" | kubectl -n aws-mcp-server create secret generic aws-mcp-server-access \
     --from-file=authorization=/dev/stdin
   printf 'Bearer %s' "$TOKEN" | kubectl -n observebase create secret generic observebase-aws \
     --from-file=authorization=/dev/stdin
   ```

4. Install the MCP server:

   ```sh
   kubectl apply -f aws.server.yaml
   kubectl -n aws-mcp-server rollout status deployment aws-mcp-server
   ```

5. Allow the domain `aws-mcp-server.aws-mcp-server.svc.cluster.local`, so that Observebase can connect to it.
   If your values set `outboundDomains`, add it to that list.
   Otherwise, add it in **Settings** > **Outbound access**.

6. Copy `env` and `mcpSources` from `aws.values.yaml` into your own values file, and upgrade Observebase with it.
   Add the entries to the lists that you already have, because Helm replaces a list instead of joining two.

   At its start, the server discovers the tools and approves the ones in the file.

7. On the **Datasources** page, check that the source **AWS** has 1 approved tool, `call_aws`.

If the source has no approved tools, see [Troubleshoot a source](https://docs.observebase.com/operate/mcp-sources/#troubleshoot-a-source).
After you fix the cause, restart Observebase, because it approves the tools in the file only when it starts.

To try it, ask Observer on the **Home** page: "Which CloudWatch alarms fired today, and what changed before them?"

## What the agent can see

- The IAM policy decides what the agent can read, so keep it small.
  The MCP server also refuses every command that isn't on its list of read-only operations.
  That list alone isn't enough: it lets a command read a secret from Secrets Manager.
- Some commands make a sign-in token or a signed link without asking AWS, so no IAM policy stops them.
  `denyList` in `aws.server.yaml` refuses them, such as `aws eks get-token`.
  If you give the role more access, check for such commands too.
- The policy leaves out Lambda, task definitions, the overrides of tasks, the events of CloudFormation stacks and the user data of instances, because they often hold passwords in plain text.
  It also leaves out Secrets Manager, Parameter Store and the content of S3 buckets.
- Logs can hold personal data and secrets.
  To leave them out, remove the actions that start with `logs:` from the policy.
  CloudTrail events show who called what, with the parameters of the call.
  To leave them out, remove `cloudtrail:LookupEvents`.
- To add an action, look it up in the [Service Authorization Reference](https://docs.aws.amazon.com/service-authorization/latest/reference/reference_policies_actions-resources-contextkeys.html), and add only those with the access level **List** or **Read**.
- Leave the other tool of the server, `suggest_aws_commands`, unapproved.
  It sends the agent's question to a service of AWS.
- Observebase cuts a result at 12 KiB.
  The agent gets better answers when it asks for one resource and a short time.

## Outside EKS

After step 3, store the access key of the user in a Secret that the MCP server reads:

```sh
kubectl -n aws-mcp-server create secret generic aws-mcp-server \
  --from-literal=AWS_ACCESS_KEY_ID=... --from-literal=AWS_SECRET_ACCESS_KEY=...
```

Then go on with step 4.

## Remove it

Remove the entries from your values, and upgrade Observebase.
Then remove the server and the token:

```sh
kubectl delete -f aws.server.yaml
kubectl -n observebase delete secret observebase-aws
```

Then delete the role, its policy and any access key in AWS.
