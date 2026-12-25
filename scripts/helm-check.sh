#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"
CHART="deploy/helm/observebase"
KIND_VALUES="deploy/helm/kind/values.yaml"
KUBERNETES_MCP="deploy/mcp/kubernetes.values.yaml"
TWO_SERVERS="deploy/helm/examples/two-servers.yaml"

helm() {
  go tool -modfile=tools/helm/go.mod helm "$@"
}

die() {
  printf 'helm-check: %s\n' "$1" >&2
  exit 1
}

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

cat >"$work/required.yaml" <<'EOF'
publicURL: https://observebase.example.com
database:
  existingSecret: observebase-database
oidc:
  issuerURL: https://idp.example.com
  clientID: observebase
  existingSecret: observebase-oidc
auth:
  allowedEmailDomains: [example.com]
secretKey:
  existingSecret: observebase-secret-key
EOF

cat >"$work/everything.yaml" <<'EOF'
database:
  directUrlKey: direct-url
image:
  digest: sha256:0000000000000000000000000000000000000000000000000000000000000000
imagePullSecrets:
  - name: registry
auth:
  adminEmails: [admin@example.com]
llm:
  provider: anthropic
  model: claude-sonnet-5-5
  effort: medium
  apiKey:
    existingSecret: observebase-llm
outboundDomains: [hooks.example.com]
trustedProxies: [10.0.0.0/8, 2001:db8::/32]
env:
  - name: OBSERVEBASE_CLICKHOUSE_PASSWORD
    valueFrom:
      secretKeyRef:
        name: observebase-clickhouse
        key: password
  - name: OBSERVEBASE_SESSION_TTL
    value: 24h
datasources:
  existingConfigMap: observebase-datasources
mcpSources:
  existingConfigMap: observebase-mcp-sources
serviceAccounts:
  existingSecret: observebase-service-accounts
provisioning:
  folders:
    - directory: Team %2F Payments
      configMap: payments-dashboards
metrics:
  serviceMonitor:
    enabled: true
    labels:
      release: prometheus
ingress:
  enabled: true
  className: nginx
  annotations:
    nginx.ingress.kubernetes.io/proxy-buffering: "off"
  tlsSecretName: observebase-tls
podAnnotations:
  team: observability
resources:
  limits:
    memory: 256Mi
nodeSelector:
  kubernetes.io/os: linux
tolerations:
  - key: dedicated
    operator: Equal
    value: observability
    effect: NoSchedule
affinity:
  nodeAffinity: {}
EOF

run() {
  local out
  if ! out="$("$@" 2>&1)"; then
    printf '%s\n' "$out" >&2
    die "failed: $*"
  fi
  printf '%s\n' "$out"
}

run helm lint --strict "$CHART" -f "$KIND_VALUES" >/dev/null
run helm lint --strict "$CHART" -f "$work/required.yaml" -f "$work/everything.yaml" >/dev/null

for values in required everything; do
  args=(-f "$work/required.yaml")
  [[ "$values" == everything ]] && args+=(-f "$work/everything.yaml")
  run helm template t "$CHART" "${args[@]}" >"$work/$values.out"
  if grep -q '^kind: Secret$' "$work/$values.out"; then
    die "the $values render creates a Secret"
  fi
done

grep -q 'OBSERVEBASE_DATABASE_DIRECT_URL' "$work/everything.out" || die "the everything render has no OBSERVEBASE_DATABASE_DIRECT_URL"
! grep -q 'OBSERVEBASE_DATABASE_DIRECT_URL' "$work/required.out" || die "the required render sets OBSERVEBASE_DATABASE_DIRECT_URL"

grep -q 'value: "10.0.0.0/8,2001:db8::/32"' "$work/everything.out" || die "the everything render does not set OBSERVEBASE_TRUSTED_PROXIES"
! grep -q 'OBSERVEBASE_TRUSTED_PROXIES' "$work/required.out" || die "the required render sets OBSERVEBASE_TRUSTED_PROXIES"

grep -A1 'name: OBSERVEBASE_MCP_SOURCES_FILE$' "$work/everything.out" | grep -q 'value: /etc/observebase/mcp-sources/mcp-sources.yaml$' || die "the everything render does not set OBSERVEBASE_MCP_SOURCES_FILE"
grep -A3 '^        - name: mcp-sources$' "$work/everything.out" | grep -q 'name: observebase-mcp-sources$' || die "the MCP sources volume does not come from mcpSources.existingConfigMap"
! grep -q 'mcp-sources.yaml' "$work/required.out" || die "the required render sets an MCP sources file"
run helm lint --strict "$CHART" -f "$work/required.yaml" -f "$KUBERNETES_MCP" >/dev/null
run helm template t "$CHART" -f "$work/required.yaml" -f "$KUBERNETES_MCP" >"$work/mcp.out"
for values in deploy/mcp/*.values.yaml; do
  run helm template t "$CHART" -f "$work/required.yaml" -f "$values" >"$work/recipe.out"
  grep -A3 '^  mcp-sources.yaml: |$' "$work/recipe.out" | grep -q '^    mcpSources:$' || die "$values renders no MCP sources file"
done
grep -A2 '^            - name: mcp-sources$' "$work/mcp.out" | grep -q 'readOnly: true' || die "the MCP sources file is not mounted read-only"

! grep -qi 'license\|observebase-ee' "$work/required.out" || die "the default render names a license or the Enterprise image"
printf 'edition: enterprise\n' >"$work/enterprise.yaml"
run helm template t "$CHART" -f "$work/required.yaml" -f "$work/enterprise.yaml" >"$work/enterprise.out"
diff <(sed 's#ghcr.io/observebase/observebase:#ghcr.io/observebase/observebase-ee:#' "$work/required.out") "$work/enterprise.out" >&2 || die "edition: enterprise changes more than the image repository"
run helm template t "$CHART" -f "$work/required.yaml" -f "$work/enterprise.yaml" --set image.repository=registry.example.com/observebase-ee >"$work/mirrored.out"
grep -q 'image: "registry.example.com/observebase-ee:' "$work/mirrored.out" || die "edition: enterprise changes a repository that already names the Enterprise image"
printf 'license:\n  existingSecret: observebase-license\n  key: customer.license\n' >"$work/license.yaml"
run helm lint --strict "$CHART" -f "$work/required.yaml" -f "$work/enterprise.yaml" -f "$work/license.yaml" >/dev/null
run helm template t "$CHART" -f "$work/required.yaml" -f "$work/enterprise.yaml" -f "$work/license.yaml" >"$work/license.out"
grep -A1 'name: OBSERVEBASE_LICENSE_FILE$' "$work/license.out" | grep -q 'value: /etc/observebase/license/license$' || die "the license render does not set OBSERVEBASE_LICENSE_FILE"
grep -A2 '^            - name: license$' "$work/license.out" | grep -q 'readOnly: true' || die "the license render does not mount the license read-only"
grep -A6 '^        - name: license$' "$work/license.out" >"$work/license-volume.out"
grep -q 'secretName: observebase-license$' "$work/license-volume.out" || die "the license volume does not come from license.existingSecret"
grep -A1 'key: customer.license$' "$work/license-volume.out" | grep -q 'path: license$' || die "the license volume does not mount license.key at the path OBSERVEBASE_LICENSE_FILE names"

grep -q 'value: ":9464"' "$work/required.out" || die "the default render sets no OBSERVEBASE_METRICS_ADDR"
grep -q 'prometheus.io/port: "9464"' "$work/required.out" || die "the scrape annotation does not name the metrics port"
grep -q '^  name: t-observebase-metrics$' "$work/required.out" || die "the default render has no metrics Service"
grep -q '    - port: metrics$' "$work/everything.out" || die "the ServiceMonitor does not scrape the metrics port"
[[ "$(grep -c '^      port: 9464$' "$work/everything.out")" == 1 ]] || die "a Service other than the metrics Service carries the metrics port"
run helm template t "$CHART" -f "$work/required.yaml" --set metrics.enabled=false >"$work/no-metrics.out"
! grep -q '9464' "$work/no-metrics.out" || die "metrics.enabled=false still renders the metrics port"

run helm lint --strict "$CHART" -f "$work/required.yaml" -f "$TWO_SERVERS" >/dev/null
run helm template t "$CHART" -f "$work/required.yaml" -f "$TWO_SERVERS" >"$work/scaling.out"
grep -q '^  replicas: 2$' "$work/scaling.out" || die "the two-server example's values do not render replicas: 2"
grep -q 'OBSERVEBASE_DATABASE_DIRECT_URL' "$work/scaling.out" || die "the two-server example's values do not set OBSERVEBASE_DATABASE_DIRECT_URL"

grep -q '^kind: PodDisruptionBudget$' "$work/scaling.out" || die "the two-server example's values render no PodDisruptionBudget"
grep -q '^  maxUnavailable: 1$' "$work/scaling.out" || die "the PodDisruptionBudget does not allow one pod down"
grep -q '^  unhealthyPodEvictionPolicy: AlwaysAllow$' "$work/scaling.out" || die "the PodDisruptionBudget can hold back the eviction of a pod that is not ready"
! grep -q '^kind: PodDisruptionBudget$' "$work/required.out" || die "one replica renders a PodDisruptionBudget"
run helm template t "$CHART" -f "$work/required.yaml" -f "$TWO_SERVERS" --set podDisruptionBudget.enabled=false >"$work/no-pdb.out"
! grep -q '^kind: PodDisruptionBudget$' "$work/no-pdb.out" || die "podDisruptionBudget.enabled=false still renders a PodDisruptionBudget"
run helm template t "$CHART" -f "$work/required.yaml" -f "$TWO_SERVERS" --set podDisruptionBudget.maxUnavailable=50% >"$work/pdb-percent.out"
grep -q '^  maxUnavailable: 50%$' "$work/pdb-percent.out" || die "a percentage maxUnavailable does not render"

awk '/^kind: NetworkPolicy$/ {p=1} p && /^---$/ {exit} p' "$work/required.out" >"$work/networkpolicy.out"
[[ -s "$work/networkpolicy.out" ]] || die "the default render has no NetworkPolicy"
grep -qx '              - 169.254.0.0/16' "$work/networkpolicy.out" || die "the NetworkPolicy does not deny egress to 169.254.0.0/16"
grep -qx '    - Egress' "$work/networkpolicy.out" || die "the NetworkPolicy does not govern egress"
! grep -q 'Ingress' "$work/networkpolicy.out" || die "the NetworkPolicy restricts ingress"
grep -qx '          port: 53' "$work/networkpolicy.out" || die "the NetworkPolicy blocks DNS to a link-local resolver"
run helm template t "$CHART" -f "$work/required.yaml" --set networkPolicy.enabled=false >"$work/no-networkpolicy.out"
! grep -q '^kind: NetworkPolicy$' "$work/no-networkpolicy.out" || die "networkPolicy.enabled=false still renders a NetworkPolicy"

grep -A6 '^          resources:$' "$work/required.out" >"$work/resources.out"
grep -q 'cpu: 250m' "$work/resources.out" || die "the default render requests no CPU"
grep -q 'memory: 256Mi' "$work/resources.out" || die "the default render requests no memory"
grep -q 'memory: 1Gi' "$work/resources.out" || die "the default render has no memory limit"
[[ "$(grep -c 'cpu:' "$work/resources.out")" == 1 ]] || die "the default render sets a CPU limit"
grep -A6 '^          resources:$' "$work/scaling.out" | grep -q 'cpu: "1"' || die "the two-server example's CPU request does not replace the default"

go_memory_limit() {
  awk '/name: GOMEMLIMIT$/ {getline; print $2}' "$1"
}
[[ "$(go_memory_limit "$work/required.out")" == 768MiB ]] || die "GOMEMLIMIT is not 75% of the default 1Gi limit"
[[ "$(go_memory_limit "$work/everything.out")" == 192MiB ]] || die "GOMEMLIMIT is not 75% of a 256Mi limit"
for limit in 512M=366MiB 1.5Gi=1152MiB 1073741824=768MiB 1e9=715MiB null= 2000000000000m=; do
  run helm template t "$CHART" -f "$work/required.yaml" --set "resources.limits.memory=${limit%=*}" >"$work/limit.out"
  [[ "$(go_memory_limit "$work/limit.out")" == "${limit#*=}" ]] || die "a memory limit of ${limit%=*} does not render GOMEMLIMIT '${limit#*=}'"
done

cat >"$work/sign-in-off.yaml" <<'EOF2'
publicURL: https://observebase.example.com
database:
  existingSecret: observebase-database
secretKey:
  existingSecret: observebase-secret-key
serviceAccounts:
  existingSecret: observebase-service-accounts
EOF2
run helm lint --strict "$CHART" -f "$work/sign-in-off.yaml" >/dev/null
run helm template t "$CHART" -f "$work/sign-in-off.yaml" >"$work/sign-in-off.out"
! grep -q 'OBSERVEBASE_OIDC_\|OBSERVEBASE_AUTH_ALLOWED_EMAIL_DOMAINS' "$work/sign-in-off.out" || die "the sign-in off render sets an OIDC or sign-in variable"
grep -q 'OBSERVEBASE_SERVICE_ACCOUNTS_FILE' "$work/sign-in-off.out" || die "the sign-in off render does not set OBSERVEBASE_SERVICE_ACCOUNTS_FILE"
grep -q 'OBSERVEBASE_OIDC_CLIENT_SECRET' "$work/required.out" || die "the required render does not set OBSERVEBASE_OIDC_CLIENT_SECRET"

refused() {
  local name="$1" want="$2"
  shift 2
  local out
  if out="$(helm template t "$CHART" -f "$work/required.yaml" "$@" 2>&1)"; then
    die "the chart renders with $name"
  fi
  grep -q "$want" <<<"$out" || die "the render with $name does not say '$want'"
}
refused "only some OIDC settings" "missing oidc.clientID" --set oidc.clientID=
refused "blank allowed email domains" "auth.allowedEmailDomains is required" --set-json 'auth.allowedEmailDomains=[" "]'
refused "no allowed email domains" "auth.allowedEmailDomains is required" --set-json 'auth.allowedEmailDomains=[]'
refused "no secret key" "secretKey.existingSecret is required" --set secretKey.existingSecret=
refused "a license on the open edition" "only applies to the Enterprise edition" --set license.existingSecret=observebase-license
refused "an unknown edition" "edition" --set edition=pro
refused "a zero maxUnavailable" "maxUnavailable" --set podDisruptionBudget.maxUnavailable=0
run helm template t "$CHART" -f "$work/sign-in-off.yaml" --set-json 'serviceAccounts.existingSecret=""' >/dev/null

sso=(-f "$work/sign-in-off.yaml" --set 'auth.allowedEmailDomains={example.com,example.org}' --set 'auth.adminEmails={a@example.com}' --set 'serviceAccounts.existingSecret=')
run helm lint --strict "$CHART" "${sso[@]}" >/dev/null
run helm template t "$CHART" "${sso[@]}" >"$work/sso.out"
grep -A1 'name: OBSERVEBASE_AUTH_ALLOWED_EMAIL_DOMAINS$' "$work/sso.out" | grep -q 'value: "example.com,example.org"' || die "allowed email domains without OIDC do not reach the server"
grep -A1 'name: OBSERVEBASE_ADMIN_EMAILS$' "$work/sso.out" | grep -q 'value: "a@example.com"' || die "admin emails without OIDC do not reach the server"
! grep -q 'OBSERVEBASE_OIDC_' "$work/sso.out" || die "a render without OIDC sets an OIDC variable"

if helm template t "$CHART" >/dev/null 2>&1; then
  die "the chart renders without its required values"
fi
