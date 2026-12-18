<p align="center">
  <img src="site/assets/logo.svg" alt="DeployStackr logo" width="112" />
</p>

# DeployStackr

**ArgoCD is for Kubernetes. DeployStackr is for Humans.**

The lightweight GitOps promotion dashboard that kills the 6-tab release ritual. Safely bump version strings or image tags in any YAML, JSON, or HCL file in Git with 1 click, preview exact commit diffs, and inspect audit tenure with zero database overhead.

> **Note on Creation & AI Assistance:**  
> The idea, problem definition, and architectural direction behind `DeployStackr` were conceived, designed, and guided by human engineers. The underlying implementation, unit/E2E test suites, deployment manifests, and documentation were developed with strong assistance and augmentation from AI. All code is reviewed by humans before release.

[Live Demo](https://deploystac.kr/demo/) | [Website](https://deploystac.kr)

---

## Core Philosophy

1. **Do One Thing Well:** DeployStackr's sole job is to safely edit a file in Git to bump a version or image tag (via direct commit or Pull Request). It does not manage clusters or orchestrate rollouts. Execution belongs to **ArgoCD**, **Flux**, or **GitHub Actions**.
2. **Index Upstream, Don't Host:** Queries OCI registries, GitHub Releases, or Git tags for candidate versions. Stores no binaries or container images.
3. **Git History as Audit Log:** Zero external database required. Parses commit metadata, author signatures, and PR history directly from Git to track who promoted what, when, and how long it ran.

---

## Features

* **AST-Preserving Mutator:** Updates version strings or image tags in any YAML (including multi-document), JSON, or HCL (`.tf`, `.tfvars`, `.hcl`) file without wiping comments, indentation, or key ordering—with support for JSONPath filters, wildcards, and multiple target paths per file.
* **Instant Commit & File Diffs:** Inspect exact Git commits and line-by-line diffs between what is running live and what you are about to promote.
* **Deployment Status Dots:** Colored dots show active environments, pulsing rings show open promotion PRs, and grey dots let you inspect previous release lifespans.
* **1-Click Rollbacks:** Review the last 5 versions on any environment and revert with one click.
* **Embeddable Widget:** Drop a compact promotion switch into Backstage, Notion, Confluence, or internal dashboards via `/embed/<service>`.
* **Built-in MCP Server:** Streamable HTTP at `/mcp` (or `/api/mcp`) with OAuth 2.1 (CIMD) auto-login for GitHub and Google auth—or optional GitHub PAT—so AI agents can inspect promotion state and trigger promotions under your RBAC.
* **WebAssembly Plugins:** Sandboxed pure-Go (`wazero`) Wasm plugins for read-only, per-plugin attributed model enrichment, declarative UI slots, live SSE updates, and opt-in MCP tools (see [Plugins](site/plugins.md) and [Plugin Authoring](site/plugin-authoring.md)).
* **Single Self-Contained Binary:** Go binary with an embedded Svelte 5 UI. Zero Redis, zero database, zero runtime dependencies.

---

## Supported Config Targets

DeployStackr is platform- and orchestrator-agnostic. As a GitOps version promotion trigger, it works with **any YAML, JSON, or HCL config file** in Git whose versions are reconciled downstream by ArgoCD, Flux, Terraform/OpenTofu, Nomad, CloudFormation, or CI/CD pipelines.

| Config Type | Example File | Example `target.path` |
| :--- | :--- | :--- |
| **Kubernetes Manifests** (`Deployment`, `StatefulSet`, `CronJob`) | `deployment.yaml` | `$.spec.template.spec.containers[?@.name == 'api'].image` |
| **Helm Values** | `values.yaml` | `$.image.tag` |
| **Helm Chart Versions** (`Chart.yaml`, Flux `HelmRelease`) | `Chart.yaml` / `helmrelease.yaml` | `$.dependencies[?@.name == 'api'].version` or `$.spec.chart.spec.version` |
| **ArgoCD Applications** | `application.yaml` | `$.spec.source.targetRevision` (or `$.spec.sources[?@.chart == 'api'].targetRevision`) |
| **Kustomize** | `kustomization.yaml` | `$.images[?@.name == 'ghcr.io/org/api'].newTag` |
| **AWS ECS / Fargate** (Task Definition JSON or CloudFormation YAML) | `taskdef.json` / `template.yaml` | `$.containerDefinitions[?@.name == 'api'].image` or `$.Resources.TaskDef.Properties.ContainerDefinitions[?@.Name == 'api'].Image` |
| **AWS Lambda** (Container Images / Template Parameters in CloudFormation/SAM) | `template.yaml` | `$.Resources.MyFn.Properties.Code.ImageUri` or `$.Parameters.AppVersion.Default` |
| **Terraform / OpenTofu / Nomad / Packer** (HCL) | `main.tf` / `terraform.tfvars` / `app.nomad.hcl` | `$.module.api.version`, `$.resource.aws_lambda_function.api.image_uri`, `$.variable.api_tag.default`, or `$.api_tag` |
| **Docker Compose** | `compose.yaml` | `$.services.api.image` |

**Multiple targets & multi-match selectors:** If a filter (`[?...]`) or wildcard (`[*]`) matches multiple entries—or if you specify `target.paths` for several fields in one file—DeployStackr bumps every matching value together. The UI displays the first target's version and flags a misalignment warning if the values diverge:

```yaml
target:
  file: "kustomization.yaml"
  paths:
    - "$.images[?@.name == 'ghcr.io/org/api'].newTag"
    - "$.images[?@.name == 'ghcr.io/org/worker'].newTag"
```

---

## Quick Setup

### 1. Deploy & Run

**Kubernetes (Helm):**

```bash
helm upgrade --install deploystackr oci://ghcr.io/eliotstocker/charts/deploystackr \
  --namespace deploystackr --create-namespace \
  --set gitops.repo="git@github.com:my-org/gitops-manifests.git"
```

See the [Deploy Guide](https://deploystac.kr/deploy.html), [`deploy/helm/deploystackr/`](deploy/helm/deploystackr/), and [`values.yaml`](deploy/helm/deploystackr/values.yaml) for GitHub OAuth, repository secrets, ingress, persistence, and inline config options.

**Docker:**

```bash
docker run -p 8080:8080 \
  -e GITOPS_REPO="git@github.com:my-org/gitops-manifests.git" \
  -e GITHUB_TOKEN="ghp_yourToken" \
  -v ~/.ssh/id_rsa:/etc/deploystackr/ssh/id_rsa:ro \
  -v deploystackr_scratch:/data/scratch \
  eliotstocker/deploystackr:latest
```

**From Source:**

```bash
npm --prefix web run build
CGO_ENABLED=0 go build -o deploystackr ./cmd/server
./deploystackr -gitops git@github.com:my-org/gitops-manifests.git
```

Open `http://localhost:8080`.

### 2. Configure `.deploystackr.yaml`

Drop a `.deploystackr.yaml` in the root of your GitOps repository (auto-discovered and reloaded on push), or pass a local/remote file with `-config`:

```yaml
version: "1"

gitops:
  repo: "git@github.com:my-org/gitops-manifests.git"
  branch: "main"

services:
  api-service:
    display_name: "Core API"
    source:
      type: "oci" # oci | github_releases | git_tags
      repository: "ghcr.io/my-org/api-service"
      filter: "^v[0-9]+\\.[0-9]+\\.[0-9]+$"
    context:
      repo: "my-org/api-service"
      changelog_strategy: "git_diff"
    environments:
      staging:
        branch: "main"
        target:
          file: "apps/api-service/staging/values.yaml"
          path: "$.image.tag"
        write_strategy:
          mode: "direct"
          commit_message: "chore(staging): bump api-service to {{ .TargetVersion }}"
      production:
        branch: "main"
        target:
          file: "apps/api-service/production/deployment.yaml"
          path: "$.spec.template.spec.containers[?@.name == 'api'].image"
        write_strategy:
          mode: "pull_request"
          title: "Promote api-service to {{ .TargetVersion }}"
          body: "Promoted via DeployStackr by {{ .User }}"
```

### 3. Optional: Connect an AI Agent (MCP)

When GitHub or Google OAuth is configured, MCP clients that support OAuth 2.1 with Client ID Metadata Documents (CIMD) automatically open your browser to sign in with your configured provider:

```json
{
  "mcpServers": {
    "deploystackr": {
      "url": "https://your-deploystackr-host/mcp"
    }
  }
}
```

When using **GitHub auth**, headless or non-OAuth clients can also authenticate with a GitHub Personal Access Token (`Authorization: Bearer YOUR_GITHUB_TOKEN` or `X-GitHub-Token`).

---

## License

MIT
