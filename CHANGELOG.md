## [1.8.4](https://github.com/eliotstocker/DeployStackR/compare/v1.8.3...v1.8.4) (2026-12-16)


### Bug Fixes

* shallow-clone promotions, support HTTPRoute timeouts, and handle non-JSON errors ([#9](https://github.com/eliotstocker/DeployStackR/issues/9)) ([edb0889](https://github.com/eliotstocker/DeployStackR/commit/edb0889575b2907f7d050a4afb8dbc0381913b14))

## [1.8.3](https://github.com/eliotstocker/DeployStackR/compare/v1.8.2...v1.8.3) (2026-12-16)


### Bug Fixes

* **provider:** show errors instead of mock fallback versions ([#8](https://github.com/eliotstocker/DeployStackR/issues/8)) ([2a7901e](https://github.com/eliotstocker/DeployStackR/commit/2a7901ec24abcd9177d007d53b66dc5d2c8b227a))

## [1.8.2](https://github.com/eliotstocker/deploystackr/compare/v1.8.1...v1.8.2) (2026-12-16)


### Bug Fixes

* **auth:** use request origin for OAuth callbacks and update bot email ([ff187e1](https://github.com/eliotstocker/deploystackr/commit/ff187e1890d9bfb141419ee25e232985309fc9b3))

## [1.8.1](https://github.com/eliotstocker/deploystackr/compare/v1.8.0...v1.8.1) (2026-12-16)


### Bug Fixes

* **release:** retry helm push on GHCR tag race ([505cc1d](https://github.com/eliotstocker/deploystackr/commit/505cc1d7b500d59d783c65f63857f3bde7d66d69))

# [1.8.0](https://github.com/eliotstocker/deploystackr/compare/v1.7.0...v1.8.0) (2026-12-16)


### Features

* **mcp:** add OAuth 2.1 (CIMD) login with existing auth providers ([#7](https://github.com/eliotstocker/deploystackr/issues/7)) ([b891c58](https://github.com/eliotstocker/deploystackr/commit/b891c58c0bb3239d1baed4c2297e61f5d29fbd5f))

# [1.7.0](https://github.com/eliotstocker/deploystackr/compare/v1.6.0...v1.7.0) (2026-12-15)


### Features

* **ast:** add HCL (.tf, .tfvars, .hcl) parser and mutator ([#4](https://github.com/eliotstocker/deploystackr/issues/4)) ([5fd42a7](https://github.com/eliotstocker/deploystackr/commit/5fd42a740a551809f12c16cdb1ab926611b7e188))

# [1.6.0](https://github.com/eliotstocker/deploystackr/compare/v1.5.1...v1.6.0) (2026-12-15)


### Features

* add version caching, OCI timestamps, and optimistic rollout status updates ([#5](https://github.com/eliotstocker/deploystackr/issues/5)) ([0a9bccd](https://github.com/eliotstocker/deploystackr/commit/0a9bccdfa7ba452dc989c0446f46d7ba0b792b78))

## [1.5.1](https://github.com/eliotstocker/deploystackr/compare/v1.5.0...v1.5.1) (2026-12-15)


### Bug Fixes

* **test:** use main branch in indexer test and drain background reindex on cleanup ([c5f37c9](https://github.com/eliotstocker/deploystackr/commit/c5f37c9c94b4e5fd270afa521646d8fe90be1906))

# [1.5.0](https://github.com/eliotstocker/deploystackr/compare/v1.4.2...v1.5.0) (2026-12-15)


### Features

* multi-target path support, multi-match selectors, and MCP options ([#3](https://github.com/eliotstocker/deploystackr/issues/3)) ([311ff62](https://github.com/eliotstocker/deploystackr/commit/311ff62b522b231ea5658bde380312961e63abf1))

## [1.4.2](https://github.com/eliotstocker/deploystackr/compare/v1.4.1...v1.4.2) (2026-11-15)


### Bug Fixes

* **web:** render embed deploy confirmation as a non-reflowing overlay ([b2f07bd](https://github.com/eliotstocker/deploystackr/commit/b2f07bdaba9bf5a8b70b441948068359ef959a56))

## [1.4.1](https://github.com/eliotstocker/deploystackr/compare/v1.4.0...v1.4.1) (2026-11-15)


### Bug Fixes

* tint outdated badge versions and add hover env drawer ([1d01c69](https://github.com/eliotstocker/deploystackr/commit/1d01c69de7a567a57c0e8cad51fb2b392763d3ad))

# [1.4.0](https://github.com/eliotstocker/deploystackr/compare/v1.3.0...v1.4.0) (2026-11-15)


### Features

* add clickable SVG status badges for services ([e3f0549](https://github.com/eliotstocker/deploystackr/commit/e3f05496f2ac3029b8a81b06f4d2c504febc82c5))

# [1.3.0](https://github.com/eliotstocker/deploystackr/compare/v1.2.5...v1.3.0) (2026-11-15)


### Features

* **web:** add embeddable GitOps promotion widget ([#2](https://github.com/eliotstocker/deploystackr/issues/2)) ([427e519](https://github.com/eliotstocker/deploystackr/commit/427e519e6d75542f459ec4e1456693619bca9618))

## [1.2.5](https://github.com/eliotstocker/deploystackr/compare/v1.2.4...v1.2.5) (2026-11-15)


### Bug Fixes

* **web:** strip trailing tags from semver versions in summary views ([efe47b5](https://github.com/eliotstocker/deploystackr/commit/efe47b5f508b4300c5d6acca2536fc65aec29713))

## [1.2.4](https://github.com/eliotstocker/deploystackr/compare/v1.2.3...v1.2.4) (2026-11-15)


### Bug Fixes

* populate upstream versions on index and avoid fake latest fallback ([bacdffa](https://github.com/eliotstocker/deploystackr/commit/bacdffaf2ca6810eadf1da5ce80be04babcda0c3))

## [1.2.3](https://github.com/eliotstocker/deploystackr/compare/v1.2.2...v1.2.3) (2026-11-15)


### Bug Fixes

* **provider:** deduplicate OCI versions sharing the same digest ([3cffeac](https://github.com/eliotstocker/deploystackr/commit/3cffeacb7ba63e86072fbee19d1dd8162a3d4d31))

## [1.2.2](https://github.com/eliotstocker/deploystackr/compare/v1.2.1...v1.2.2) (2026-11-15)


### Bug Fixes

* **ui:** search all Iconify collections for service icons ([d13714e](https://github.com/eliotstocker/deploystackr/commit/d13714e231608120fbb9f15152b3e83bc87cb2b6))

## [1.2.1](https://github.com/eliotstocker/deploystackr/compare/v1.2.0...v1.2.1) (2026-11-15)


### Bug Fixes

* **ui:** default version list to date published with sort toggle ([cbc8c9c](https://github.com/eliotstocker/deploystackr/commit/cbc8c9ca73d3b01f970c739058144c7463629656))

# [1.2.0](https://github.com/eliotstocker/deploystackr/compare/v1.1.0...v1.2.0) (2026-11-15)


### Features

* **ui:** resolve service icons from Iconify with SVG fallback ([18274f9](https://github.com/eliotstocker/deploystackr/commit/18274f9c499205008f5d29779b26b25ad4996a82))

# [1.1.0](https://github.com/eliotstocker/deploystackr/compare/v1.0.0...v1.1.0) (2026-11-15)


### Features

* **mcp:** add Streamable HTTP MCP server, web UI setup modal, and site docs ([f21e5f9](https://github.com/eliotstocker/deploystackr/commit/f21e5f98b6e235311c02a6e8e7849a0e313566d0))

# 1.0.0 (2026-11-15)


### Features

* **ci:** add semantic-release and docker publishing ([650d238](https://github.com/eliotstocker/deploystackr/commit/650d2387e2f83dd06bf9c3822a094a7cd90b66d5))
