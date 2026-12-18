---
title: Plugin Authoring Guide
description: Build DeployStackr WebAssembly plugins in any language using the deploystackr_v1 ABI, JSON Schemas, and declarative UI descriptors.
---

# Plugin Authoring Guide

DeployStackr plugins are standard **Core WebAssembly + WASI Preview 1** (`.wasm`) modules communicating over a minimal 5-function JSON ABI (`deploystackr_v1`). Because the contract is pure Wasm + JSON Schema, **Rust, TinyGo/Go, AssemblyScript, Zig, and C/C++** are all first-class citizens—no language-specific host SDK is required.

Machine-readable JSON Schemas:
- [`schemas/plugin/v1/manifest.schema.json`](https://github.com/eliotstocker/deploystackr/blob/main/schemas/plugin/v1/manifest.schema.json)
- [`schemas/plugin/v1/protocol.schema.json`](https://github.com/eliotstocker/deploystackr/blob/main/schemas/plugin/v1/protocol.schema.json)

---

## 1. The `deploystackr_v1` Wasm ABI

### Guest Exports (Plugin -> Host)
- `ds_alloc(size: i32) -> i32` *(required)* — Allocate `size` bytes in guest linear memory.
- `ds_call(req_ptr: i32, req_len: i32) -> i64` *(required)* — Handle a JSON `GuestRequest` (`{"op": "...", "params": ...}`) and return packed `(resp_ptr << 32) | resp_len`.
- `ds_dealloc(ptr: i32, size: i32)` *(optional)* — Free request/response buffers if exported.

### Host Imports (Host -> Plugin, module `"deploystackr_v1"`)
Both host imports are optional—zero-import plugins that only inspect input snapshots work with zero host imports:
- `host_call(req_ptr: i32, req_len: i32) -> i32` — Execute a JSON `HostRequest` (`{"op": "...", "params": ...}`) and return `resp_len`.
- `host_read_response(dst_ptr: i32, dst_len: i32) -> i32` — Copy the `resp_len` bytes into a guest-allocated buffer.

---

## 2. Minimal Starter Snippets

:::tabs Language Starters
### TinyGo / Go (`tinygo build -target=wasip1`) {#starter-tinygo}

```go
package main

import "unsafe"

var memBufs = map[uint32][]byte{}

//export ds_alloc
func ds_alloc(size uint32) uint32 {
    b := make([]byte, size)
    ptr := uint32(uintptr(unsafe.Pointer(&b[0])))
    memBufs[ptr] = b
    return ptr
}

//export ds_dealloc
func ds_dealloc(ptr, _ uint32) { delete(memBufs, ptr) }

//export ds_call
func ds_call(reqPtr, reqLen uint32) uint64 {
    req := unsafe.Slice((*byte)(unsafe.Pointer(uintptr(reqPtr))), reqLen)
    resp := handleJSON(req) // switch on op: "manifest", "init", "enrich.versions", "action"
    outPtr := ds_alloc(uint32(len(resp)))
    copy(unsafe.Slice((*byte)(unsafe.Pointer(uintptr(outPtr))), len(resp)), resp)
    return (uint64(outPtr) << 32) | uint64(len(resp))
}

func main() {}
```

### Rust (`wasm32-wasip1`) {#starter-rust}

```rust
use std::alloc::{alloc, dealloc, Layout};

#[no_mangle]
pub extern "C" fn ds_alloc(size: usize) -> *mut u8 {
    unsafe { alloc(Layout::from_size_align_unchecked(size.max(1), 1)) }
}

#[no_mangle]
pub extern "C" fn ds_dealloc(ptr: *mut u8, size: usize) {
    if !ptr.is_null() && size > 0 {
        unsafe { dealloc(ptr, Layout::from_size_align_unchecked(size, 1)) }
    }
}

#[no_mangle]
pub extern "C" fn ds_call(req_ptr: *const u8, req_len: usize) -> u64 {
    let req = unsafe { std::slice::from_raw_parts(req_ptr, req_len) };
    let resp: Vec<u8> = handle_json(req);
    let out_ptr = ds_alloc(resp.len());
    unsafe { std::ptr::copy_nonoverlapping(resp.as_ptr(), out_ptr, resp.len()) };
    ((out_ptr as u64) << 32) | (resp.len() as u64)
}
```

### AssemblyScript {#starter-as}

```ts
export function ds_alloc(size: i32): usize {
  return heap.alloc(size);
}

export function ds_dealloc(ptr: usize, _size: i32): void {
  heap.free(ptr);
}

export function ds_call(reqPtr: usize, reqLen: i32): u64 {
  const req = String.UTF8.decodeUnsafe(reqPtr, reqLen);
  const resp = handleJSON(req);
  const encoded = String.UTF8.encode(resp);
  const outPtr = ds_alloc(encoded.byteLength);
  memory.copy(outPtr, changetype<usize>(encoded), encoded.byteLength);
  return (u64(outPtr) << 32) | u64(encoded.byteLength);
}
```
:::

---

## 3. Guest & Host Operations

### Guest Ops (`ds_call`)
| `op` | Purpose |
| --- | --- |
| `manifest` | *(required)* Return `Manifest` JSON (`api_version: "deploystackr.plugin/v1"`). Runs in a zero-capability sandbox. |
| `handshake` | *(optional)* Negotiate `abi_version` (`"v1"`). |
| `init` | *(optional)* Receive merged plugin `config` and `granted_capabilities`. |
| `enrich.service` | Hook `service.indexed`: return `{"service": {...}, "environments": {"prod": {...}}}`. |
| `enrich.versions` | Hook `versions.loaded`: return `{"versions": {"v1.0.0": {...}}}` and/or stream via `event.emit`. |
| `enrich.diff` | Hook `diff.computed`: return `{"data": {...}}`. |
| `action` | Interactive UI / MCP action call: return `{"result": {...}, "enrichment": {"entity_kind": "...", "entity_key": "...", "data": {...}}}`. |
| `teardown` | *(optional)* Graceful cleanup before unload. |

### Host Ops (`host_call`)
- `log`: `{"level": "info|warn|error", "message": "..."}`
- `is_cancelled`: returns `{"cancelled": true|false}`
- `event.emit`: push `progress`, `enrichment`, `ui_patch`, or `diagnostic` events to the host SSE bus (rate-limited at 10/s burst 20; `enrichment` always stores strictly under your own `plugin_id`).
- `plugin.get_data`: read-only lookup of another plugin's enrichment: `{"entity_kind": "version", "entity_key": "billing@v1.0.0", "plugin_id": "sbom"}` (combine with `depends_on: ["sbom"]` in your manifest for guaranteed execution wave ordering).
- `cache.get`: read from your plugin's isolated in-memory cache (`{"key": "repo:billing@v1.0.0"}`) -> `{"hit": true, "value": ...}`.
- `cache.set`: write any JSON value to your plugin's isolated in-memory LRU/TTL cache (`{"key": "...", "value": {...}, "ttl_seconds": 600}`) -> `{"stored": true, "ttl_seconds": 600}` (default 15m TTL, max 24h TTL, 256 KB max value, 512 entries & 8 MB cap per plugin).
- `cache.delete`: delete a key from your plugin's cache (`{"key": "..."}`) -> `{"deleted": true|false}`.
- `git.read_file` / `git.list_tree`: *(requires `git_read`)* read repository files/trees at any tag/commit SHA from `context` or `gitops` bare clones.
- `upstream.meta`: *(requires `upstream_read`)* read service source config and discovered versions.
- `http.request`: *(requires `http_egress`)* allowlisted `GET`/`POST`/`HEAD` with SSRF blocking on loopback, private, and cloud metadata IPs. Set `"cacheable": true` to cache `2xx` responses per plugin under an auto-computed SHA-256 key (`method`, `url`, canonicalized `headers`, `body`) for `300s` (5m) by default or `"cache_ttl_seconds"` per request; cache hits return `"cached": true` and do not consume `max_requests_per_run`.

---

## 4. Declarative UI Descriptors, Pointers & Styling

Plugins never ship JavaScript. Instead, declare `ui.views` and `ui.slots` in your manifest bound to your data via RFC 6901 JSON Pointers:

- `/summary` resolves inside `model.plugins.<your-id>.data`.
- `@sbom/package_count` resolves read-only from another plugin (`model.plugins.sbom.data`).
- Template strings interpolate pointers and context vars: `"Security Report — {{version}} ({{/high}} High)"`.

### Supported UI Slots (11)
| Slot ID | Location |
| --- | --- |
| `overview.stats.card` | Release Health fleet KPI cards |
| `overview.table.column` | Release Health fleet table column |
| `service.header.action` | Action icon button in service detail header |
| `service.meta.pill` | Pill in service metadata strip |
| `service.section` | Full floating card (`position`: `after_environments` \| `after_releases`) |
| `environment.card.badge` | Compact badge next to active version on environment cards |
| `environment.card.menu` | Item in environment card `⋮` kebab menu |
| `releases.table.column` | Extra column in Artifacts & Release History table |
| `releases.row.menu` | Item in release row `⋮` kebab menu |
| `releases.row.drawer` | Inline expandable drawer inside release row |
| `diff.panel` | Panel inside inline Git diff viewer |

### Semi-Custom CSS (`style`) & Conditional `rules`
You can attach allowlisted inline CSS properties (`color`, `background`, `backgroundColor`, `border`, `borderColor`, `borderRadius`, `fontSize`, `fontWeight`, `fontFamily`, `letterSpacing`, `padding`, `margin`, `gap`, `opacity`, `textAlign`, `whiteSpace`, `minWidth`, `maxWidth`, `display`, `alignItems`, `justifyContent`, `gridTemplateColumns`) on slots, blocks, table columns, and conditional `rules`. Values support DeployStackr CSS variables (`var(--accent-coral)`, `var(--text-muted)`, `currentColor`), while unsafe constructs (`url(`, `expression(`, `;`, `{`, `}`) are stripped by the UI sanitizer.

---

## 5. Validate & Publish

Validate your compiled `.wasm` locally or in CI using DeployStackr itself:

```bash
deploystackr -validate-plugin ./dist/my-plugin.wasm
```

Test live in the dashboard with:

```bash
AUTH_DEV_MODE=true deploystackr -plugins-dir ./dist
```

Publish `my-plugin.wasm` as a GitHub Release asset so Kubernetes users can install and promote it directly via Helm `values.yaml`.
