{{/* Labels of every object the chart writes itself. */}}
{{- define "kbridge.labels" -}}
app.kubernetes.io/name: kbridge
app.kubernetes.io/part-of: kbridge
app.kubernetes.io/version: {{ include "kbridge.version" . | quote }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
helm.sh/chart: {{ printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" }}
{{- end }}

{{/* Labels the Deployment and the Service select pods with; they match deploy/controller.yaml. */}}
{{- define "kbridge.selectorLabels" -}}
app.kubernetes.io/name: kbridge
{{- end }}

{{/* Version of kbridge that runs: the image tag, or the version of the chart. */}}
{{- define "kbridge.version" -}}
{{- .Values.image.tag | default .Chart.AppVersion }}
{{- end }}

{{/*
What the release installs, as JSON: "crds" names the CRDs, and "resources" lists the provider/resource
keys the controller is limited to, empty when the "providers" value selects everything.
A CRD of files/generated.yaml carries the provider and the resource it serves as labels.
*/}}
{{- define "kbridge.selection" -}}
{{- $wanted := .Values.providers | default list }}
{{- $crds := list }}
{{- $resources := list }}
{{- $matched := dict }}
{{- range $document := splitList "\n---\n" (.Files.Get "files/generated.yaml") }}
{{- $object := fromYaml $document }}
{{- if eq (get $object "kind") "CustomResourceDefinition" }}
{{- $provider := get $object.metadata.labels "kbridge.io/provider" }}
{{- $key := printf "%s/%s" $provider (get $object.metadata.labels "kbridge.io/resource") }}
{{- if not $provider }}
{{- $crds = append $crds $object.metadata.name }}
{{- else if not $wanted }}
{{- $crds = append $crds $object.metadata.name }}
{{- else }}
{{- range $entry := $wanted }}
{{- if or (eq $entry $provider) (eq $entry $key) }}
{{- $_ := set $matched $entry true }}
{{- $crds = append $crds $object.metadata.name }}
{{- $resources = append $resources $key }}
{{- end }}
{{- end }}
{{- end }}
{{- end }}
{{- end }}
{{- range $entry := $wanted }}
{{- if not (hasKey $matched $entry) }}
{{- fail (printf "providers: %q is neither a provider nor a provider/resource of this chart" $entry) }}
{{- end }}
{{- end }}
{{- dict "crds" ($crds | uniq) "resources" ($resources | uniq) | toJson }}
{{- end }}
