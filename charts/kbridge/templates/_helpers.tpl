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
