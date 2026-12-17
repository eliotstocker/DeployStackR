---
title: WebAssembly Plugins
description: Extend DeployStackr with sandboxed WebAssembly plugins for read-only model enrichment, declarative UI slots, and optional MCP tools.
---

# WebAssembly Plugins

DeployStackr supports language-agnostic **WebAssembly (Wasm)** plugins executed inside a pure-Go `wazero` sandbox (`CGO_ENABLED=0`). Plugins enrich DeployStackr models with read-only, clearly attributed data and render declarative UI additions across the dashboard—without external databases, artifact hosting, or direct Git mutations.

---

## Core Guarantees

1. **Read-Only, Namespaced Enrichment:** Plugins never mutate core DeployStackr fields (`active_version`, `target_file`, `commits`, etc.) or other plugins' data. Every plugin's output lives exclusively under `plugins.<plugin_id>` on the enriched model (`ServiceResponse`, `EnvironmentView`, `VersionInfo`, `DeploymentEvent`, `ChangelogDiff`).
2. **Least-Privilege Capability Grants:** Plugins run with zero filesystem mounts and zero host credentials. Access to `git_read` (`context` / `gitops` bare clones), `upstream_read`, allowlisted `http_egress` (with private/metadata IP SSRF protection), and `mcp_tools` must be explicitly granted in server `config.yaml`.
3. **Fault & Resource Isolation:** Each plugin runs with strict memory page caps, execution timeouts, and concurrency limits. A trap, panic, or OOM inside one plugin never crashes the server or affects other plugins.

---

## Running Plugins Locally or in Docker

Pass `-plugins-dir` (or set `PLUGINS_DIR`) pointing to a directory of `*.wasm` files:

```bash
deploystackr \
  -config config.yaml \
  -plugins-dir ./plugins
```

In `config.yaml`, grant capabilities and optional plugin settings:

```yaml
plugins:
  dir: "/etc/deploystackr/plugins"
  defaults:
    max_memory_mb: 64
    timeout_seconds: 30
    max_concurrency: 4
  installed:
    sbom-cve:
      enabled: true
      capabilities:
        git_read:
          repos: ["context"]
          max_file_bytes: 2097152
        http_egress:
          allowed_hosts: ["api.osv.dev"]
          max_requests_per_run: 20
        mcp_tools: true
      config:
        fail_severity: "high"
```

Per-service non-privileged overrides can be placed in your in-repo `.deploystackr.yaml` (hot-reloaded on `git push` without allowing repo committers to load arbitrary `.wasm` URLs or escalate capabilities):

```yaml
services:
  billing-service:
    plugins:
      sbom-cve:
        enabled: true
        config:
          lockfiles: ["go.sum"]
```

---

## Kubernetes (Helm Init Container + Dogfooding)

In Kubernetes, configure public release `.wasm` downloads in the Helm chart `values.yaml`. An init container fetches each plugin into a shared `emptyDir` mounted read-only into DeployStackr:

```yaml
plugins:
  enabled: true
  mountPath: /etc/deploystackr/plugins
  fetcherImage: curlimages/curl:8.11.1
  installed:
    sbom-cve:
      version: "v1.0.0"
      url: "https://github.com/org/deploystackr-plugin-sbom/releases/download/{{ .version }}/sbom-cve.wasm"
      sha256: "..." # optional SHA-256 verification
```

Because `plugins.installed` is a keyed map with a dedicated `version` field, you can point DeployStackr itself at your Helm `values.yaml` in `.deploystackr.yaml` to trigger audited promotions for plugin versions:

```yaml
services:
  sbom-cve-plugin:
    source:
      type: "github_releases"
      repository: "org/deploystackr-plugin-sbom"
    environments:
      production:
        target:
          file: "deploy/deploystackr/values.yaml"
          path: "$.plugins.installed.sbom-cve.version"
        write_strategy:
          mode: "pull_request"
```

---

## API, SSE & MCP Endpoints

- `GET /api/plugins` — Lists discovered plugins, manifests, declared UI slots/views, and load status.
- `GET /api/plugins/events` — Server-Sent Events stream (`?service=<slug>` optional) pushing live `progress`, `enrichment`, `completed`, `error`, and `plugins_reloaded` events.
- `POST /api/plugins/{id}/actions/{action}` — Invokes an interactive plugin action (RBAC-checked against `auth.EvaluatePermission` when `required_permission: "deploy"`).
- **MCP Integration (`/mcp`):** Plugins granted `capabilities.mcp_tools: true` with `expose_mcp: true` on an action are exposed as `plugin_<id>_<action>` tools. Core tools `list_services` and `get_deployed` accept `include_plugins: true` to include cached `plugins` maps on demand.

For building your own plugins, see the [Plugin Authoring Guide](plugin-authoring.html).
