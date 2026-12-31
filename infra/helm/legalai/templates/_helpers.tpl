{{/* Values each service receives. A setting it asks for but the cell has not set is left out. */}}
{{- define "legalai.env" -}}
{{- $root := .root -}}{{- $s := .service -}}
- { name: HEALTH_ADDR, value: ":{{ $root.Values.healthPort }}" }
{{- with $root.Values.monitoring.collector.host }}
- { name: OTEL_EXPORTER_OTLP_ENDPOINT, value: "http://{{ . }}:{{ $root.Values.monitoring.collector.port }}" }
{{- end }}
- { name: MODEL_PROFILE, value: {{ $root.Values.modelProfile | quote }} }
{{- range $name, $port := $s.listen }}
- { name: {{ $name }}, value: ":{{ index $s.ports $port }}" }
{{- end }}
{{- range $name := $s.settings }}
{{- with index $root.Values.settings $name }}
- { name: {{ $name }}, value: {{ . | quote }} }
{{- end }}
{{- end }}
{{- range $name := concat ($s.secrets | default list) ($s.extraSecrets | default list) }}
- { name: {{ $name }}, valueFrom: { secretKeyRef: { name: {{ required "secretName must name the cell's secret" $root.Values.secretName }}, key: {{ $name }} } } }
{{- end }}
{{- end -}}
{{- define "legalai.locked" -}}
{ allowPrivilegeEscalation: false, readOnlyRootFilesystem: true, capabilities: { drop: [ALL] } }
{{- end -}}
{{- define "legalai.podLocked" -}}
{ runAsNonRoot: true, runAsUser: 65532, runAsGroup: 65532, fsGroup: 65532, seccompProfile: { type: RuntimeDefault } }
{{- end -}}
{{/* One allowed way out, or nothing at all when the cell has not said where it is. */}}
{{- define "legalai.outside" -}}
{{- if or .cidrs .namespace -}}
- ports: [{ port: {{ .port }} }]
  to:
    {{- range .cidrs }}
    - { ipBlock: { cidr: {{ . }}{{ with $.except }}, except: {{ toJson . }}{{ end }} } }
    {{- end }}
    {{- with .namespace }}
    - { namespaceSelector: { matchLabels: { kubernetes.io/metadata.name: {{ . }} } } }
    {{- end }}
{{- end -}}
{{- end -}}
{{- define "legalai.migrate" -}}
{{- $v := .root.Values -}}
- name: {{ .name }}
  image: "{{ $v.image.registry }}/{{ .name }}:{{ $v.image.tag }}"
  imagePullPolicy: {{ $v.image.pullPolicy }}
  args: [migrate]
  env: [{ name: DB_MIGRATE_URL, valueFrom: { secretKeyRef: { name: {{ $v.migrateSecretName | default $v.secretName }}, key: DB_MIGRATE_URL } } }]
  securityContext: {{ include "legalai.locked" .root }}
  resources: {{ toJson $v.defaults.resources }}
{{- end -}}
