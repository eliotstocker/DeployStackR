---
title: WebAssembly Plugins
description: Extend DeployStackr with sandboxed WebAssembly plugins for read-only model enrichment, declarative UI slots, and optional MCP tools.
---

# WebAssembly Plugins

DeployStackr supports language-agnostic **WebAssembly (Wasm)** plugins executed inside a pure-Go `wazero` sandbox (`CGO_ENABLED=0`). Plugins enrich DeployStackr models with read-only, clearly attributed data and render declarative UI additions across the dashboard—without external databases, artifact hosting, or direct Git mutations.

---

## Core Guarantees

1. **Read-Only, Namespaced Enrichment:** Plugins never mutate core DeployStackr fields (`active_version`, `target_file`, `commits`, etc.) or other plugins' data. Every plugin's output lives exclusively under `plugins.<plugin_id>` on the enriched model (`ServiceResponse`, `EnvironmentView`, `VersionInfo`, `DeploymentEvent`, `ChangelogDiff`).
2. **Least-Privilege Capability Grants:** Plugins run with zero filesystem mounts and zero host credentials. Read-only capabilities (`git_read`, `upstream_read`, `mcp_tools`) declared in a plugin's manifest are auto-granted for installed plugins in `PLUGINS_DIR` (and can be narrowed or revoked anytime), while outbound `http_egress` (with private/metadata IP SSRF protection) always requires an explicit `allowed_hosts` grant in Helm `values.yaml`, `PLUGINS_CONFIG`, or server `config.yaml`.
3. **Fault & Resource Isolation:** Each plugin runs with strict memory page caps, execution timeouts, and concurrency limits. A trap, panic, or OOM inside one plugin never crashes the server or affects other plugins.

---

## Running Plugins Locally or in Docker

Pass `-plugins-dir` (or set `PLUGINS_DIR`) pointing to a directory of `*.wasm` files:

```bash
deploystackr \
  -gitops https://github.com/org/gitops.git \
  -plugins-dir ./plugins
```

Read-only capabilities (`git_read`, `upstream_read`, `mcp_tools`) are auto-granted from each installed plugin's manifest. To grant outbound `http_egress`, narrow/revoke auto-granted capabilities, or pass global plugin settings without a `config.yaml`, set the `PLUGINS_CONFIG` env var (JSON/YAML), or add a `plugins:` block to `config.yaml`:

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
        http_egress:
          allowed_hosts: ["api.osv.dev"]
          max_requests_per_run: 20
        # Optional: narrow/revoke auto-granted defaults (e.g. mcp_tools: false)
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

In Kubernetes, configure plugins directly in the Helm chart `values.yaml`. An init container fetches each `.wasm` release binary into a shared `emptyDir` mounted read-only into DeployStackr, and the chart serializes `plugins.defaults` + `plugins.installed` into `PLUGINS_CONFIG` automatically (no `config.yaml` required):

```yaml
plugins:
  enabled: true
  mountPath: /etc/deploystackr/plugins
  fetcherImage: curlimages/curl:8.11.1
  installed:
    repo-inspector:
      version: "v0.1.0"
      url: "https://github.com/eliotstocker/deploystackr-plugin-example/releases/download/{{ .version }}/repo-inspector.wasm"
    sbom-cve:
      version: "v1.0.0"
      url: "https://github.com/org/deploystackr-plugin-sbom/releases/download/{{ .version }}/sbom-cve.wasm"
      sha256: "..." # optional SHA-256 verification
      capabilities:
        http_egress:
          allowed_hosts: ["api.osv.dev"]
      config:
        fail_severity: "high"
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
