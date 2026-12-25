{{- define "observebase.name" -}}
{{- .Chart.Name | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{- define "observebase.fullname" -}}
{{- if contains .Chart.Name .Release.Name -}}
{{- .Release.Name | trunc 63 | trimSuffix "-" -}}
{{- else -}}
{{- printf "%s-%s" .Release.Name .Chart.Name | trunc 63 | trimSuffix "-" -}}
{{- end -}}
{{- end -}}

{{- define "observebase.selectorLabels" -}}
app.kubernetes.io/name: {{ include "observebase.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end -}}

{{- define "observebase.labels" -}}
helm.sh/chart: {{ printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" }}
{{ include "observebase.selectorLabels" . }}
app.kubernetes.io/version: {{ .Values.image.tag | default .Chart.AppVersion | trunc 63 | quote }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- end -}}

{{- define "observebase.serviceAccountName" -}}
{{- if .Values.serviceAccount.create -}}
{{- .Values.serviceAccount.name | default (include "observebase.fullname" .) -}}
{{- else -}}
{{- .Values.serviceAccount.name | default "default" -}}
{{- end -}}
{{- end -}}

{{- define "observebase.licenseSecret" -}}
{{- if and .Values.license.existingSecret (ne .Values.edition "enterprise") -}}
{{- fail "license.existingSecret only applies to the Enterprise edition: set edition: enterprise, or leave license.existingSecret empty" -}}
{{- end -}}
{{- .Values.license.existingSecret -}}
{{- end -}}

{{- define "observebase.image" -}}
{{- $repository := .Values.image.repository -}}
{{- if eq .Values.edition "enterprise" -}}
{{- $repository = printf "%s-ee" (trimSuffix "-ee" $repository) -}}
{{- end -}}
{{- $image := printf "%s:%s" $repository (.Values.image.tag | default .Chart.AppVersion) -}}
{{- if .Values.image.digest -}}
{{- $image = printf "%s@%s" $image .Values.image.digest -}}
{{- end -}}
{{- $image -}}
{{- end -}}

{{- define "observebase.datasourcesConfigMap" -}}
{{- if .Values.datasources.existingConfigMap -}}
{{- .Values.datasources.existingConfigMap -}}
{{- else if .Values.datasources.datasources -}}
{{- printf "%s-datasources" (include "observebase.fullname" .) -}}
{{- end -}}
{{- end -}}

{{- define "observebase.mcpSourcesConfigMap" -}}
{{- if .Values.mcpSources.existingConfigMap -}}
{{- .Values.mcpSources.existingConfigMap -}}
{{- else if .Values.mcpSources.mcpSources -}}
{{- printf "%s-mcp-sources" (include "observebase.fullname" .) -}}
{{- end -}}
{{- end -}}

{{- define "observebase.internalsConfigMap" -}}
{{- printf "%s-dashboards-observebase" (include "observebase.fullname" .) -}}
{{- end -}}

{{- define "observebase.provisionDir" -}}/provision{{- end -}}

{{- define "observebase.provisionFolders" -}}
{{- $folders := list -}}
{{- if .Values.provisioning.internals -}}
{{- $folders = append $folders (dict "directory" "Observebase" "configMap" (include "observebase.internalsConfigMap" .)) -}}
{{- end -}}
{{- $folders = concat $folders .Values.provisioning.folders -}}
{{- toJson $folders -}}
{{- end -}}

{{- define "observebase.signInOn" -}}
{{- $missing := list -}}
{{- if not .Values.oidc.issuerURL }}{{ $missing = append $missing "oidc.issuerURL" }}{{ end -}}
{{- if not .Values.oidc.clientID }}{{ $missing = append $missing "oidc.clientID" }}{{ end -}}
{{- if not .Values.oidc.existingSecret }}{{ $missing = append $missing "oidc.existingSecret" }}{{ end -}}
{{- if and $missing (lt (len $missing) 3) -}}
{{- fail (printf "set all of oidc.issuerURL, oidc.clientID and oidc.existingSecret for browser sign-in, or none of them for a server with no identity provider; missing %s" (join ", " $missing)) -}}
{{- else if not $missing -}}
{{- if not (trimAll ", " (join "," .Values.auth.allowedEmailDomains)) -}}
{{- fail "auth.allowedEmailDomains is required with browser sign-in: list the allowed domains or set it to [\"*\"]" -}}
{{- end -}}
true
{{- end -}}
{{- end -}}

{{- define "observebase.goMemoryLimit" -}}
{{- $quantity := toString . -}}
{{- $suffix := regexFind "([KMGTPE]i|[kMGTPE])$" $quantity -}}
{{- $number := trimSuffix $suffix $quantity -}}
{{- if regexMatch "^([0-9]+([.][0-9]*)?|[.][0-9]+)([eE][+-]?[0-9]+)?$" $number -}}
{{- $units := dict "" 1 "k" 1e3 "M" 1e6 "G" 1e9 "T" 1e12 "P" 1e15 "E" 1e18 "Ki" 1024 "Mi" 1048576 "Gi" 1073741824 "Ti" 1099511627776 "Pi" 1125899906842624 "Ei" 1152921504606846976 -}}
{{- printf "%dMiB" (int64 (floor (divf (mulf (float64 $number) (get $units $suffix) 0.75) 1048576))) -}}
{{- end -}}
{{- end -}}
