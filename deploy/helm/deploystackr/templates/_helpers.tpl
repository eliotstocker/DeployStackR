{{/*
Expand the name of the chart.
*/}}
{{- define "deploystackr.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" }}
{{- end }}

{{/*
Create a default fully qualified app name.
We truncate at 63 chars because some Kubernetes name fields are limited to this (by the DNS naming spec).
If release name contains chart name it will be used as a full name.
*/}}
{{- define "deploystackr.fullname" -}}
{{- if .Values.fullnameOverride }}
{{- .Values.fullnameOverride | trunc 63 | trimSuffix "-" }}
{{- else }}
{{- $name := default .Chart.Name .Values.nameOverride }}
{{- if contains $name .Release.Name }}
{{- .Release.Name | trunc 63 | trimSuffix "-" }}
{{- else }}
{{- printf "%s-%s" .Release.Name $name | trunc 63 | trimSuffix "-" }}
{{- end }}
{{- end }}
{{- end }}

{{/*
Create chart name and version as used by the chart label.
*/}}
{{- define "deploystackr.chart" -}}
{{- printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" }}
{{- end }}

{{/*
Common labels
*/}}
{{- define "deploystackr.labels" -}}
helm.sh/chart: {{ include "deploystackr.chart" . }}
{{ include "deploystackr.selectorLabels" . }}
{{- if .Chart.AppVersion }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
{{- end }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
app.kubernetes.io/component: gitops-dashboard
{{- end }}

{{/*
Selector labels
*/}}
{{- define "deploystackr.selectorLabels" -}}
app.kubernetes.io/name: {{ include "deploystackr.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end }}

{{/*
Create the name of the service account to use
*/}}
{{- define "deploystackr.serviceAccountName" -}}
{{- if .Values.serviceAccount.create }}
{{- default (include "deploystackr.fullname" .) .Values.serviceAccount.name }}
{{- else }}
{{- default "default" .Values.serviceAccount.name }}
{{- end }}
{{- end }}

{{/*
Create the name of the ConfigMap to use
*/}}
{{- define "deploystackr.configMapName" -}}
{{- if .Values.config.existingConfigMap }}
{{- .Values.config.existingConfigMap }}
{{- else }}
{{- printf "%s-config" (include "deploystackr.fullname" .) }}
{{- end }}
{{- end }}

{{/*
Create the name of the PersistentVolumeClaim to use
*/}}
{{- define "deploystackr.pvcName" -}}
{{- if .Values.persistence.existingClaim }}
{{- .Values.persistence.existingClaim }}
{{- else }}
{{- printf "%s-scratch" (include "deploystackr.fullname" .) }}
{{- end }}
{{- end }}

{{/*
Create the name of the GitHub token Secret to use
*/}}
{{- define "deploystackr.githubTokenSecretName" -}}
{{- if .Values.auth.githubToken.existingSecret }}
{{- .Values.auth.githubToken.existingSecret }}
{{- else }}
{{- printf "%s-github-token" (include "deploystackr.fullname" .) }}
{{- end }}
{{- end }}

{{/*
Create the name of the GitHub OAuth Secret to use
*/}}
{{- define "deploystackr.githubOAuthSecretName" -}}
{{- if .Values.auth.githubOAuth.existingSecret }}
{{- .Values.auth.githubOAuth.existingSecret }}
{{- else if and .Values.externalSecrets.enabled .Values.externalSecrets.githubOAuth.enabled }}
{{- printf "%s-github-oauth" (include "deploystackr.fullname" .) }}
{{- end }}
{{- end }}

{{/*
Create the name of the Google OAuth Secret to use
*/}}
{{- define "deploystackr.googleOAuthSecretName" -}}
{{- if .Values.auth.googleOAuth.existingSecret }}
{{- .Values.auth.googleOAuth.existingSecret }}
{{- else if and .Values.externalSecrets.enabled .Values.externalSecrets.googleOAuth.enabled }}
{{- printf "%s-google-oauth" (include "deploystackr.fullname" .) }}
{{- end }}
{{- end }}

{{/*
Create the name of the SSH key Secret to use
*/}}
{{- define "deploystackr.sshKeySecretName" -}}
{{- if .Values.auth.sshKey.existingSecret }}
{{- .Values.auth.sshKey.existingSecret }}
{{- else if and .Values.externalSecrets.enabled .Values.externalSecrets.sshKey.enabled }}
{{- printf "%s-ssh-key" (include "deploystackr.fullname" .) }}
{{- end }}
{{- end }}

{{/*
Create the name of the GPG signing key Secret to use
*/}}
{{- define "deploystackr.gpgKeySecretName" -}}
{{- if .Values.auth.gpgKey.existingSecret }}
{{- .Values.auth.gpgKey.existingSecret }}
{{- else if and .Values.externalSecrets.enabled .Values.externalSecrets.gpgKey.enabled }}
{{- printf "%s-gpg-key" (include "deploystackr.fullname" .) }}
{{- end }}
{{- end }}

{{/*
Create the name of the OCI registry auth Secret to use
*/}}
{{- define "deploystackr.registryAuthSecretName" -}}
{{- if .Values.auth.registryAuth.existingSecret }}
{{- .Values.auth.registryAuth.existingSecret }}
{{- else if and .Values.externalSecrets.enabled .Values.externalSecrets.registryAuth.enabled }}
{{- printf "%s-registry-auth" (include "deploystackr.fullname" .) }}
{{- end }}
{{- end }}
