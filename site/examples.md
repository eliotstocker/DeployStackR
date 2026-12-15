---
title: IaC Config Examples
description: Copy-ready .deploystackr.yaml and target file examples for Kubernetes, Helm, Kustomize, ArgoCD, WebApp Operator, Terraform, OpenTofu, Nomad, AWS ECS, CloudFormation, and Docker Compose.
---

# Any YAML, JSON, or HCL in Git. One Promotion Switch.

**Copy-ready `.deploystackr.yaml` and target manifest examples for your GitOps repository.**

DeployStackr edits version strings and image tags in place using an AST-preserving mutator, leaving comments, formatting, and execution strictly to **ArgoCD**, **Flux**, **Terraform / OpenTofu**, **Nomad**, **CloudFormation**, or your CI/CD pipelines.

:::cta
- [Try Live Demo](/demo/){.btn-primary}
- [View on GitHub](https://github.com/eliotstocker/deploystackr)
:::

## Infrastructure as Code Configs {#configs}

Select a tool below to inspect the target file alongside the matching `.deploystackr.yaml` promotion config.

:::tabs Infrastructure as Code config examples
### Kubernetes {#kubernetes}
Targets a specific container inside a Kubernetes `Deployment` using an RFC 9535 filter at `$.spec.template.spec.containers[?@.name == 'api'].image`, leaving sidecars, comments, and formatting intact for ArgoCD or Flux to reconcile.

:::columns
```yaml apps/api/production/deployment.yaml
apiVersion: apps/v1
kind: Deployment
metadata:
  name: api-service
spec:
  replicas: 3
  template:
    spec:
      containers:
        - name: api
          # Bumped in place by DeployStackr
          image: ghcr.io/my-org/api-service:v2.4.1
          ports:
            - containerPort: 8080
        - name: envoy-sidecar
          image: envoyproxy/envoy:v1.31.0
```

```yaml .deploystackr.yaml
version: "1"

gitops:
  repo: "git@github.com:my-org/gitops-manifests.git"
  branch: "main"

services:
  api-service:
    display_name: "Core API"
    source:
      type: "oci"
      repository: "ghcr.io/my-org/api-service"
      filter: "^v[0-9]+\\.[0-9]+\\.[0-9]+$"
    context:
      repo: "my-org/api-service"
      changelog_strategy: "git_diff"
    environments:
      production:
        branch: "main"
        target:
          file: "apps/api/production/deployment.yaml"
          path: "$.spec.template.spec.containers[?@.name == 'api'].image"
        write_strategy:
          mode: "pull_request"
          title: "Promote api-service to {{ .TargetVersion }}"
          body: "Promoted via DeployStackr by {{ .User }}"
```
:::

### Helm {#helm}
Bumps `$.image.tag` in a Helm `values.yaml` file without touching comments or key order. You can also target `Chart.yaml` dependencies (`$.dependencies[?@.name == 'api'].version`) or Flux `HelmRelease` chart versions (`$.spec.chart.spec.version`).

:::columns
```yaml apps/billing/staging/values.yaml
replicaCount: 2

image:
  repository: ghcr.io/my-org/billing-service
  pullPolicy: IfNotPresent
  # Updated on staging promotion
  tag: "v1.9.0"

resources:
  requests:
    cpu: 100m
    memory: 128Mi
```

```yaml .deploystackr.yaml
version: "1"

gitops:
  repo: "git@github.com:my-org/gitops-manifests.git"
  branch: "main"

services:
  billing-service:
    display_name: "Billing Service"
    source:
      type: "oci"
      repository: "ghcr.io/my-org/billing-service"
      filter: "^v[0-9]+\\.[0-9]+\\.[0-9]+$"
    context:
      repo: "my-org/billing-service"
      changelog_strategy: "git_diff"
    environments:
      staging:
        branch: "main"
        target:
          file: "apps/billing/staging/values.yaml"
          path: "$.image.tag"
        write_strategy:
          mode: "direct"
          commit_message: "chore(staging): bump billing-service to {{ .TargetVersion }}"
```
:::

### Kustomize {#kustomize}
Uses `target.paths` to bump multiple `newTag` entries in one `kustomization.yaml` commit when your API and background worker share a release version, while Flux or ArgoCD reconciles the overlay.

:::columns
```yaml overlays/production/kustomization.yaml
apiVersion: kustomize.config.k8s.io/v1beta1
kind: Kustomization

resources:
  - ../../base

images:
  - name: ghcr.io/my-org/api-service
    newTag: v2.4.1
  - name: ghcr.io/my-org/worker-service
    newTag: v2.4.1
```

```yaml .deploystackr.yaml
version: "1"

gitops:
  repo: "git@github.com:my-org/gitops-manifests.git"
  branch: "main"

services:
  platform-suite:
    display_name: "Platform Suite"
    source:
      type: "github_releases"
      repository: "my-org/platform-suite"
      filter: "^v[0-9]+\\.[0-9]+\\.[0-9]+$"
    context:
      repo: "my-org/platform-suite"
      changelog_strategy: "github_releases"
    environments:
      production:
        branch: "main"
        target:
          file: "overlays/production/kustomization.yaml"
          paths:
            - "$.images[?@.name == 'ghcr.io/my-org/api-service'].newTag"
            - "$.images[?@.name == 'ghcr.io/my-org/worker-service'].newTag"
        write_strategy:
          mode: "pull_request"
          title: "Promote platform-suite to {{ .TargetVersion }}"
```
:::

### ArgoCD {#argocd}
Updates `$.spec.source.targetRevision` in an ArgoCD `Application` manifest (or `$.spec.sources[?@.chart == 'api'].targetRevision` for multi-source apps) so ArgoCD rolls out the newly selected Git tag or Helm chart version.

:::columns
```yaml argocd/apps/checkout-prod.yaml
apiVersion: argoproj.io/v1alpha1
kind: Application
metadata:
  name: checkout-prod
  namespace: argocd
spec:
  project: production
  source:
    repoURL: https://github.com/my-org/checkout-chart.git
    path: charts/checkout
    targetRevision: v3.1.2
  destination:
    server: https://kubernetes.default.svc
    namespace: checkout
```

```yaml .deploystackr.yaml
version: "1"

gitops:
  repo: "git@github.com:my-org/argocd-apps.git"
  branch: "main"

services:
  checkout:
    display_name: "Checkout Chart"
    source:
      type: "git_tags"
      repository: "https://github.com/my-org/checkout-chart.git"
      filter: "^v[0-9]+\\.[0-9]+\\.[0-9]+$"
    context:
      repo: "my-org/checkout-chart"
      changelog_strategy: "git_diff"
    environments:
      production:
        branch: "main"
        target:
          file: "argocd/apps/checkout-prod.yaml"
          path: "$.spec.source.targetRevision"
        write_strategy:
          mode: "pull_request"
          title: "Bump checkout targetRevision to {{ .TargetVersion }}"
```
:::

### WebApp Operator {#webapp-operator}
Bumps `$.spec.image` on a [webapp-operator](https://github.com/eliotstocker/webappoperator) `Website` CRD pointing to an OCI static build artifact, then ArgoCD or Flux syncs the manifest and `webapp-operator` pulls the new layer and promotes the `WebsiteRevision`. ([View webapp-operator on GitHub ↗](https://github.com/eliotstocker/webappoperator))

:::columns
```yaml apps/store/production/website.yaml
apiVersion: webapp.io/v1alpha1
kind: Website
metadata:
  name: store
  namespace: production
spec:
  # Bumped in place by DeployStackr
  image: ghcr.io/my-org/store-web:v2.4.1
  hostnames:
    - "store.example.com"
  env:
    API_URL: "https://api.example.com"
    ENVIRONMENT: "production"
  injection:
    mode: "endpoint"
    path: "/_config.js"
  ingress:
    enabled: true
    className: "nginx"
```

```yaml .deploystackr.yaml
version: "1"

gitops:
  repo: "git@github.com:my-org/gitops-manifests.git"
  branch: "main"

services:
  store-web:
    display_name: "Store Frontend"
    source:
      type: "oci"
      repository: "ghcr.io/my-org/store-web"
      filter: "^v[0-9]+\\.[0-9]+\\.[0-9]+$"
    context:
      repo: "my-org/store-web"
      changelog_strategy: "git_diff"
    environments:
      production:
        branch: "main"
        target:
          file: "apps/store/production/website.yaml"
          path: "$.spec.image"
        write_strategy:
          mode: "pull_request"
          title: "Promote store-web to {{ .TargetVersion }}"
```
:::

### Terraform / OpenTofu {#terraform}
Edits HCL AST nodes in `.tf` (`$.resource.aws_lambda_function.api.image_uri`, `$.module.api.version`, `$.variable.api_tag.default`, `$.locals.api_version`) or `.tfvars` (`$.api_version`, `$.images[?@.name == '...'].new_tag`) while preserving comments and alignment for Terraform or OpenTofu CI runs.

#### Variable Definitions (.tfvars)
:::columns
```hcl infra/production/prod.tfvars
# Production release pins
// Both # and // comments are preserved
api_version = "v2.4.1" # inline comment

services = {
  api = {
    tag     = "v2.4.1"
    enabled = true
  }
  worker = {
    tag     = "v2.4.1"
    enabled = true
  }
}
```

```yaml .deploystackr.yaml
version: "1"

gitops:
  repo: "git@github.com:my-org/terraform-live.git"
  branch: "main"

services:
  platform-suite:
    display_name: "Platform Suite"
    source:
      type: "github_releases"
      repository: "my-org/platform-suite"
      filter: "^v[0-9]+\\.[0-9]+\\.[0-9]+$"
    context:
      repo: "my-org/platform-suite"
      changelog_strategy: "github_releases"
    environments:
      production:
        branch: "main"
        target:
          file: "infra/production/prod.tfvars"
          paths:
            - "$.api_version"
            - "$.services.api.tag"
            - "$.services.worker.tag"
        write_strategy:
          mode: "pull_request"
          title: "Promote platform-suite to {{ .TargetVersion }}"
```
:::

#### Blocks & Modules (.tf)
:::columns
```hcl infra/production/main.tf
module "api" {
  source  = "git::https://github.com/my-org/tf-api.git"
  version = "2.4.1"
}

resource "aws_lambda_function" "api" {
  function_name = "api-service"
  package_type  = "Image"
  # Bumped in place by DeployStackr
  image_uri     = "123456789012.dkr.ecr.eu-west-1.amazonaws.com/api-service:v2.4.1"
}
```

```yaml .deploystackr.yaml
version: "1"

gitops:
  repo: "git@github.com:my-org/terraform-live.git"
  branch: "main"

services:
  api-service:
    display_name: "Core API"
    source:
      type: "oci"
      repository: "123456789012.dkr.ecr.eu-west-1.amazonaws.com/api-service"
      filter: "^v[0-9]+\\.[0-9]+\\.[0-9]+$"
    context:
      repo: "my-org/api-service"
      changelog_strategy: "git_diff"
    environments:
      production:
        branch: "main"
        target:
          file: "infra/production/main.tf"
          path: "$.resource.aws_lambda_function.api.image_uri"
        write_strategy:
          mode: "pull_request"
          title: "Promote api-service to {{ .TargetVersion }}"
```
:::

### Nomad {#nomad}
Updates Nomad HCL jobspecs at `$.job.api.group.web.task.api.config.image` (or filtered repeated blocks like `$.job.app.group.web.container[?@.name == 'api'].image`) before Nomad or your CD pipeline reconciles the job.

:::columns
```hcl jobs/production/api.nomad.hcl
job "api" {
  datacenters = ["dc1"]

  group "web" {
    count = 3

    task "api" {
      driver = "docker"

      config {
        # Bumped in place by DeployStackr
        image = "ghcr.io/my-org/api-service:v2.4.1"
        ports = ["http"]
      }
    }
  }
}
```

```yaml .deploystackr.yaml
version: "1"

gitops:
  repo: "git@github.com:my-org/nomad-jobs.git"
  branch: "main"

services:
  api-service:
    display_name: "Core API"
    source:
      type: "oci"
      repository: "ghcr.io/my-org/api-service"
      filter: "^v[0-9]+\\.[0-9]+\\.[0-9]+$"
    context:
      repo: "my-org/api-service"
      changelog_strategy: "git_diff"
    environments:
      production:
        branch: "main"
        target:
          file: "jobs/production/api.nomad.hcl"
          path: "$.job.api.group.web.task.api.config.image"
        write_strategy:
          mode: "pull_request"
          title: "Promote api-service to {{ .TargetVersion }}"
```
:::

### AWS ECS {#ecs}
Mutates the matching entry inside an AWS ECS task definition JSON file at `$.containerDefinitions[?@.name == 'api'].image` while preserving JSON key order and indentation for your CI/CD pipeline to register.

:::columns
```json ecs/production/taskdef.json
{
  "family": "payments-api",
  "networkMode": "awsvpc",
  "requiresCompatibilities": ["FARGATE"],
  "cpu": "512",
  "memory": "1024",
  "containerDefinitions": [
    {
      "name": "api",
      "image": "123456789012.dkr.ecr.eu-west-1.amazonaws.com/payments-api:v1.12.0",
      "essential": true,
      "portMappings": [
        { "containerPort": 8080, "protocol": "tcp" }
      ]
    }
  ]
}
```

```yaml .deploystackr.yaml
version: "1"

gitops:
  repo: "git@github.com:my-org/aws-infra.git"
  branch: "main"

services:
  payments-api:
    display_name: "Payments API"
    source:
      type: "oci"
      repository: "123456789012.dkr.ecr.eu-west-1.amazonaws.com/payments-api"
      filter: "^v[0-9]+\\.[0-9]+\\.[0-9]+$"
    context:
      repo: "my-org/payments-api"
      changelog_strategy: "git_diff"
    environments:
      production:
        branch: "main"
        target:
          file: "ecs/production/taskdef.json"
          path: "$.containerDefinitions[?@.name == 'api'].image"
        write_strategy:
          mode: "pull_request"
          title: "Deploy payments-api {{ .TargetVersion }} to ECS"
```
:::

### CloudFormation / SAM {#cloudformation}
Bumps a container-backed AWS Lambda `ImageUri` (or template parameter `$.Parameters.AppVersion.Default`) inside a CloudFormation or SAM template before your GitHub Actions or CodePipeline stack deploy runs.

:::columns
```yaml infra/production/template.yaml
AWSTemplateFormatVersion: "2010-09-09"
Transform: AWS::Serverless-2016-10-31

Resources:
  ApiFunction:
    Type: AWS::Serverless::Function
    Properties:
      PackageType: Image
      Code:
        ImageUri: 123456789012.dkr.ecr.eu-west-1.amazonaws.com/webhooks-fn:v1.4.0
      MemorySize: 512
      Timeout: 30
```

```yaml .deploystackr.yaml
version: "1"

gitops:
  repo: "git@github.com:my-org/sam-stacks.git"
  branch: "main"

services:
  webhooks-fn:
    display_name: "Webhooks Function"
    source:
      type: "oci"
      repository: "123456789012.dkr.ecr.eu-west-1.amazonaws.com/webhooks-fn"
      filter: "^v[0-9]+\\.[0-9]+\\.[0-9]+$"
    context:
      repo: "my-org/webhooks-fn"
      changelog_strategy: "git_diff"
    environments:
      production:
        branch: "main"
        target:
          file: "infra/production/template.yaml"
          path: "$.Resources.ApiFunction.Properties.Code.ImageUri"
        write_strategy:
          mode: "pull_request"
          title: "Bump webhooks-fn to {{ .TargetVersion }}"
```
:::

### Docker Compose {#compose}
Updates `$.services.api.image` in a Docker Compose stack file for single-host or swarm deployments pulled from Git.

:::columns
```yaml hosts/edge-01/compose.yaml
services:
  api:
    image: ghcr.io/my-org/edge-api:v1.6.2
    restart: unless-stopped
    ports:
      - "8080:8080"
  caddy:
    image: caddy:2.8-alpine
    restart: unless-stopped
```

```yaml .deploystackr.yaml
version: "1"

gitops:
  repo: "git@github.com:my-org/edge-hosts.git"
  branch: "main"

services:
  edge-api:
    display_name: "Edge API"
    source:
      type: "oci"
      repository: "ghcr.io/my-org/edge-api"
      filter: "^v[0-9]+\\.[0-9]+\\.[0-9]+$"
    context:
      repo: "my-org/edge-api"
      changelog_strategy: "git_diff"
    environments:
      edge-01:
        branch: "main"
        target:
          file: "hosts/edge-01/compose.yaml"
          path: "$.services.api.image"
        write_strategy:
          mode: "direct"
          commit_message: "chore(edge-01): bump edge-api to {{ .TargetVersion }}"
```
:::
:::

## Path Selectors & Multi-Target Bumps {#selectors}

Every `target` pairs a file path in your GitOps repo with one or more JSONPath expressions (`path` or `paths`) evaluated against YAML (including multi-document manifests), JSON, or HCL (`.tf`, `.tfvars`, `.hcl`).

- **Filter by field value (`[?@.<key> == '...']`)**: Target a named item inside arrays or repeated blocks such as `$.spec.template.spec.containers[?@.name == 'api'].image`, `$.images[?@.name == 'ghcr.io/my-org/api'].newTag`, or `$.job.app.group.web.container[?@.name == 'api'].image`.
- **HCL block & attribute paths**: Navigate labeled blocks (`$.module.api.version`, `$.resource.aws_lambda_function.api.image_uri`, `$.variable.api_tag.default`) or top-level `.tfvars` keys (`$.api_version`).
- **Wildcards (`[*]`)**: Update every matching entry across an array or block set, e.g. `$.images[*].newTag` or `$.module[*].version`, or across multi-document YAML files.
- **Lockstep bumps (`target.paths`)**: List multiple paths in the same file so paired components promote together in a single commit or Pull Request; DeployStackr surfaces a misalignment warning in the UI if values drift apart.
- **Version normalization (`source.trim_prefix`)**: Set `trim_prefix: "v"` on `source` when upstream tags use `v1.2.3` but your target chart or manifest expects `1.2.3`.
