---
title: Deploy Guide
description: Configure user authentication (GitHub OAuth, Google OAuth, or Auth Proxy), repository credentials, and run DeployStackr on Kubernetes (Helm), Docker, or as a standalone binary.
---

# Deploy DeployStackr.

**Set up user authentication, supply your GitOps credentials, and run DeployStackr on Kubernetes, Docker, or as a standalone binary.**

DeployStackr runs as a single self-contained binary or container with zero external database. Git history is the audit log, and downstream GitOps controllers (**ArgoCD**, **Flux**) or CI pipelines handle rollout execution.

:::cta
- [Kubernetes (Helm)](#helm){.btn-primary}
- [Docker](#docker)
- [Standalone Binary](#binary)
:::

## Configure User Authentication {#user-auth}

Choose one primary login method for the dashboard UI (at most one OAuth provider is active at a time):

:::tabs User authentication providers
### GitHub OAuth {#auth-github}
:::callout Permissions model
Requests `read:user`, `user:email`, `read:org`, and `repo`. Enforces `permissions.github_teams` and `permissions.require_repo_access` (`read`, `write`, `admin`) per service or environment, and uses the signed-in user's OAuth token when opening promotion Pull Requests. Also powers MCP OAuth 2.1 (CIMD) browser auto-login automatically with no extra callback URLs (while still accepting GitHub PATs for headless MCP clients).
:::

1. Open **GitHub Settings -> Developer settings -> OAuth Apps -> New OAuth App**.
2. Set **Homepage URL** to your DeployStackr host, e.g. `https://deploystackr.example.com`.
3. Set **Authorization callback URL** to `https://deploystackr.example.com/api/auth/callback/github`.
4. Generate a client secret and save the credentials in your Secrets Manager (see [Secrets Manager (External Secrets)](#secrets-manager)) or create a Kubernetes Secret:

```bash Kubernetes Secret (or configure externalSecrets.githubOAuth)
kubectl create namespace deploystackr

kubectl create secret generic deploystackr-github-oauth \
  --namespace deploystackr \
  --from-literal=client-id="Iv1.yourClientId" \
  --from-literal=client-secret="yourClientSecret"
```

### Google OAuth {#auth-google}
:::callout Permissions model
Requests `openid email profile` and derives domain groups (`all@<workspace-domain>` and `team@<email-domain>`) matched against `permissions.google_groups` (if `permissions` is omitted, any signed-in Google user can promote). Git commits and PRs use the server's `GITHUB_TOKEN` or SSH key, attributed to the Google user's name and email. Also powers MCP OAuth 2.1 (CIMD) browser auto-login automatically with no extra callback URLs.
:::

1. Open **Google Cloud Console -> APIs & Services -> Credentials -> Create Credentials -> OAuth client ID** (Web application).
2. Add your DeployStackr origin, e.g. `https://deploystackr.example.com`, under **Authorized JavaScript origins**.
3. Set **Authorized redirect URI** to `https://deploystackr.example.com/api/auth/callback/google`.
4. Store the Client ID and Client Secret in your Secrets Manager (`externalSecrets.googleOAuth`) or create a Kubernetes Secret, and configure `auth.googleOAuth`:

:::columns
```bash Kubernetes Secret
kubectl create secret generic deploystackr-google-oauth \
  --namespace deploystackr \
  --from-literal=client-id="123456.apps.googleusercontent.com" \
  --from-literal=client-secret="GOCSPX-yourClientSecret"
```

```yaml values.yaml + .deploystackr.yaml
# In deploystackr-values.yaml
auth:
  googleOAuth:
    existingSecret: "deploystackr-google-oauth"

# In .deploystackr.yaml (optional domain RBAC)
permissions:
  google_groups:
    - "all@example.com"
```
:::

### Auth Proxy {#auth-proxy}
:::callout Permissions model
Trusts the `X-Forwarded-User` header from an upstream authenticating proxy (`oauth2-proxy`, Authelia, Authentik, or Cloudflare Access). Access control is enforced at the proxy (leave `permissions` unset on services), and commits/PRs use the server's Git credentials attributed to the forwarded username.
:::

```yaml deploystackr-values.yaml (NGINX Ingress + oauth2-proxy)
ingress:
  enabled: true
  className: "nginx"
  annotations:
    nginx.ingress.kubernetes.io/auth-url: "https://auth.example.com/oauth2/auth"
    nginx.ingress.kubernetes.io/auth-signin: "https://auth.example.com/oauth2/start?rd=$escaped_request_uri"
    nginx.ingress.kubernetes.io/auth-response-headers: "X-Forwarded-User"
  hosts:
    - host: deploystackr.example.com
      paths:
        - path: /
          pathType: Prefix
```
:::

## Configure GitOps Repository Access {#repo-auth}

DeployStackr needs credentials to clone your GitOps repository, query upstream releases or registries, and open promotion PRs or commits. Choose how to supply them:

:::tabs GitOps repository credential methods
### Manual Kubernetes Secrets {#secrets-manual}
Create Kubernetes Secrets directly for your GitHub Personal Access Token (`Contents: Read and write`, `Pull requests: Read and write`, plus `Metadata` / `Packages: Read` for upstream discovery) and any optional SSH deploy key, private OCI registry credentials, or GPG signing key.

:::columns
```bash Required: GitHub Token (deploystackr-github-token)
kubectl create secret generic deploystackr-github-token \
  --namespace deploystackr \
  --from-literal=token="ghp_yourPersonalAccessToken"
```

```bash Optional: SSH Key, OCI Registry & GPG Key
# SSH deploy key for git@ remotes
kubectl create secret generic deploystackr-ssh-key \
  --namespace deploystackr \
  --from-file=id_ed25519=~/.ssh/id_ed25519

# Private OCI registry auth (GHCR, ECR, Harbor)
kubectl create secret docker-registry deploystackr-registry-auth \
  --namespace deploystackr \
  --docker-server=ghcr.io \
  --docker-username=your-user \
  --docker-password=ghp_yourToken

# GPG key for signed promotion commits
kubectl create secret generic deploystackr-gpg-key \
  --namespace deploystackr \
  --from-file=signing.key=/path/to/private.key
```
:::

### Secrets Manager (External Secrets) {#secrets-manager}
Use **External Secrets Operator** to pull OAuth, Git, SSH, GPG, and OCI registry credentials directly from AWS Secrets Manager, GCP Secret Manager, HashiCorp Vault, or Azure Key Vault via a `ClusterSecretStore` or `SecretStore`. The Helm chart renders the `ExternalSecret` resources and wires them into the Deployment automatically so you can omit `auth.*.existingSecret`.

```yaml deploystackr-values.yaml (External Secrets Operator)
externalSecrets:
  enabled: true
  secretStoreRef:
    name: aws-secrets-manager
    kind: ClusterSecretStore
  githubOAuth:
    enabled: true
    clientId:
      key: "deploystackr/prod/github-oauth"
      property: "client_id"
    clientSecret:
      key: "deploystackr/prod/github-oauth"
      property: "client_secret"
  githubToken:
    enabled: true
    key: "deploystackr/prod/github-token"
    property: "token"
  sshKey:
    enabled: true
    key: "deploystackr/prod/gitops-ssh-key"
    keyFile: "id_ed25519"
  registryAuth:
    enabled: true
    key: "deploystackr/prod/registry-dockerconfig"
```

Using the **Secrets Store CSI Driver** instead? Sync secrets into `auth.*.existingSecret` via `secretObjects` or attach your `SecretProviderClass` using `extraVolumes`, `extraVolumeMounts`, and `serviceAccount.annotations` (for IRSA / Workload Identity).
:::

## Add `.deploystackr.yaml` to Your GitOps Repo {#config}

Commit a `.deploystackr.yaml` file at the root of your GitOps repository. DeployStackr auto-discovers it on boot and reloads service definitions automatically on `git push`:

```yaml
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
    permissions:
      github_teams:
        - "my-org/platform-team"
    environments:
      production:
        branch: "main"
        target:
          file: "apps/api/production/deployment.yaml"
          path: "$.spec.template.spec.containers[?@.name == 'api'].image"
        write_strategy:
          mode: "pull_request"
          title: "Promote api-service to {{ .TargetVersion }}"
```

See the [IaC Config Examples](examples.html) page for ready-to-copy configs covering Kubernetes, Helm, Kustomize, ArgoCD, WebApp Operator, Terraform/OpenTofu, Nomad, AWS ECS, CloudFormation, and Docker Compose.

## Deploy on Kubernetes (Helm) {#helm}

Create `deploystackr-values.yaml` for the [Helm chart on GitHub](https://github.com/eliotstocker/deploystackr/tree/main/deploy/helm/deploystackr), referencing your GitOps repository, Ingress host, and either manual `auth.*.existingSecret` references below or the `externalSecrets` block from Section 2:

```yaml
gitops:
  repo: "git@github.com:my-org/gitops-manifests.git"
  branch: "main"

auth:
  githubOAuth:
    existingSecret: "deploystackr-github-oauth"
  githubToken:
    existingSecret: "deploystackr-github-token"
  sshKey:
    existingSecret: "deploystackr-ssh-key"
    keyFile: "id_ed25519"
  registryAuth:
    existingSecret: "deploystackr-registry-auth"

ingress:
  enabled: true
  className: "nginx"
  hosts:
    - host: deploystackr.example.com
      paths:
        - path: /
          pathType: Prefix
  tls:
    - secretName: deploystackr-tls
      hosts:
        - deploystackr.example.com

# Or expose via Gateway API HTTPRoute instead of Ingress (ingress.enabled: false)
# gateway:
#   enabled: true
#   parentRefs:
#     - name: eg-gateway
#       namespace: envoy-gateway-system
#   hostnames:
#     - deploystackr.example.com
# certificate:
#   enabled: true
#   issuerRef:
#     name: letsencrypt
#   referenceGrant:
#     enabled: true

# Optional: read-only in-cluster Deployment rollout status (adds minimal RBAC)
# clusterStatus:
#   enabled: true
#   namespaces: ["production", "staging"] # omit for cluster-wide read-only access

# Optional: persist bare Git clones across restarts (uses emptyDir by default)
# persistence:
#   enabled: true
#   size: 5Gi

# Optional: fetch WebAssembly plugins at pod startup via initContainer (read-only caps auto-granted; add http_egress/config inline)
# plugins:
#   enabled: true
#   installed:
#     repo-inspector:
#       version: "v0.1.0"
#       url: "https://github.com/eliotstocker/deploystackr-plugin-example/releases/download/{{ .version }}/repo-inspector.wasm"
```

See the [WebAssembly Plugins guide](plugins.html) for capability overrides, `http_egress` allowlists, and `.deploystackr.yaml` per-service settings.

Install or upgrade the release from GitHub Packages (GHCR):

```bash
helm upgrade --install deploystackr oci://ghcr.io/eliotstocker/charts/deploystackr \
  --namespace deploystackr \
  --create-namespace \
  -f deploystackr-values.yaml
```

## Run with Docker {#docker}

For a single-container setup outside Kubernetes, pass the same environment variables directly to `docker run`:

```bash
docker run -p 8080:8080 \
  -e GITOPS_REPO="git@github.com:my-org/gitops-manifests.git" \
  -e AUTH_PROVIDER="github" \
  -e GITHUB_CLIENT_ID="Iv1.yourClientId" \
  -e GITHUB_CLIENT_SECRET="yourClientSecret" \
  -e GITHUB_TOKEN="ghp_yourPersonalAccessToken" \
  -v ~/.ssh/id_ed25519:/etc/deploystackr/ssh/id_ed25519:ro \
  -v deploystackr_scratch:/data/scratch \
  eliotstocker/deploystackr:latest
```

## Run as a Standalone Binary {#binary}

DeployStackr compiles into a single binary with the web UI embedded and requires no Docker or external database. Download prebuilt archives for **macOS, Linux, and Windows** (`amd64` and `arm64`) from the **[latest GitHub Release](https://github.com/eliotstocker/deploystackr/releases/latest)**, or build from source. On the host machine, ensure `git` is available on `PATH` (plus `openssh-client` for `git@` SSH remotes and `gpg` if commit signing is enabled).

:::tabs Standalone binary installation
### Download Release {#binary-download}

Grab the `.tar.gz` (Linux / macOS) or `.zip` (Windows) archive matching your OS and architecture—plus `checksums.txt`—from the **[Download latest release](https://github.com/eliotstocker/deploystackr/releases/latest)** page on GitHub:

```bash Linux / macOS quick install
# Example for Linux amd64 (swap darwin/arm64 or windows_amd64.zip as needed)
VERSION="1.5.0"
OS="linux"
ARCH="amd64"

curl -fsSLO "https://github.com/eliotstocker/deploystackr/releases/download/v${VERSION}/deploystackr_${VERSION}_${OS}_${ARCH}.tar.gz"
tar -xzf "deploystackr_${VERSION}_${OS}_${ARCH}.tar.gz"
sudo install -m 0755 deploystackr /usr/local/bin/deploystackr
```

### Build from Source {#binary-source}

Build the embedded web UI and Go binary with **Node 20+** and **Go 1.22+** (or run `make build-release` to cross-compile archives for all OS/architecture targets into `dist/`):

```bash Build from source
git clone https://github.com/eliotstocker/deploystackr.git
cd deploystackr

npm --prefix web ci && npm --prefix web run build
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o deploystackr ./cmd/server
sudo install -m 0755 deploystackr /usr/local/bin/deploystackr
```
:::

:::columns
```bash Run directly
export GITOPS_REPO="git@github.com:my-org/gitops-manifests.git"
export AUTH_PROVIDER="github"
export GITHUB_CLIENT_ID="Iv1.yourClientId"
export GITHUB_CLIENT_SECRET="yourClientSecret"
export GITHUB_TOKEN="ghp_yourPersonalAccessToken"
export SSH_KEY_PATH="$HOME/.ssh/id_ed25519"

deploystackr \
  -gitops "$GITOPS_REPO" \
  -branch main \
  -port 8080 \
  -scratch /var/lib/deploystackr/scratch
# Or load a local config file instead of -gitops:
# deploystackr -config /etc/deploystackr/config.yaml
```

```ini /etc/systemd/system/deploystackr.service
[Unit]
Description=DeployStackr GitOps Promotion Dashboard
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
User=deploystackr
Group=deploystackr
EnvironmentFile=/etc/deploystackr/env
ExecStart=/usr/local/bin/deploystackr \
  -gitops git@github.com:my-org/gitops-manifests.git \
  -branch main \
  -port 8080 \
  -scratch /var/lib/deploystackr/scratch
Restart=on-failure
RestartSec=5s

[Install]
WantedBy=multi-user.target
```
:::

File-backed secret environment variables (`GITHUB_TOKEN_FILE`, `GITHUB_CLIENT_ID_FILE`, `GITHUB_CLIENT_SECRET_FILE`, `GOOGLE_CLIENT_ID_FILE`, `GOOGLE_CLIENT_SECRET_FILE`, `SSH_KEY_PATH`, and `GPG_KEY_FILE`) are also supported on VM or bare-metal hosts. Enable the systemd service with `sudo systemctl enable --now deploystackr` and place a TLS reverse proxy (such as Caddy, NGINX, or Traefik) in front for HTTPS OAuth callbacks.
