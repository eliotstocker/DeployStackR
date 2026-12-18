package mcp

import (
	"encoding/json"
)

func boolPtr(b bool) *bool {
	return &b
}

func (s *Server) registerTools() {
	s.tools = []Tool{
		{
			Name:        "list_services",
			Description: "List configured services in DeployStackr with their service slug, display name, context repository, upstream source, environments, and promotion permissions. Use this for lightweight service discovery before inspecting or promoting a target.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"context_repo": map[string]any{
						"type":        "string",
						"description": "Optional source context repository slug or URL to filter matching services (e.g. 'org/billing-service', HTTPS URL, or SSH remote).",
					},
					"query": map[string]any{
						"type":        "string",
						"description": "Optional case-insensitive substring filter matched against service slug, display_name, context_repo, or source repository.",
					},
					"include_plugins": map[string]any{
						"type":        "boolean",
						"description": "Include cached plugin enrichment data under 'plugins' for each service. Defaults to false.",
					},
				},
			},
			Annotations: &ToolAnnotations{
				Title:           "List Services",
				ReadOnlyHint:    boolPtr(true),
				DestructiveHint: boolPtr(false),
				IdempotentHint:  boolPtr(true),
			},
		},
		{
			Name:        "get_deployed",
			Description: "Inspect active GitOps-declared versions, environment promotion state, audit metadata, pending pull requests, and optional live cluster rollout status. Filter by service name or context repository, or omit both to inspect all services.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"service": map[string]any{
						"type":        "string",
						"description": "Service slug or display name (e.g. 'billing-service'). Optional if context_repo is provided, or omit both to list all services.",
					},
					"context_repo": map[string]any{
						"type":        "string",
						"description": "Source context repository slug or URL (e.g. 'org/billing-service', 'https://github.com/org/billing-service.git', or 'git@github.com:org/billing-service.git').",
					},
					"environment": map[string]any{
						"type":        "string",
						"description": "Optional environment filter (e.g. 'staging', 'production').",
					},
					"include_cluster_status": map[string]any{
						"type":        "boolean",
						"description": "Include live Kubernetes cluster rollout status when cluster checking is enabled. Defaults to true when filtering by service or context_repo, false when listing all services.",
					},
					"include_history": map[string]any{
						"type":        "boolean",
						"description": "Include recent deployment history events (up to 10 per environment). Defaults to false.",
					},
					"include_plugins": map[string]any{
						"type":        "boolean",
						"description": "Include cached plugin enrichment data under 'plugins' for services and environments. Defaults to false.",
					},
				},
			},
			Annotations: &ToolAnnotations{
				Title:           "Get Deployed Versions",
				ReadOnlyHint:    boolPtr(true),
				DestructiveHint: boolPtr(false),
				IdempotentHint:  boolPtr(true),
			},
		},
		{
			Name:        "get_deploy_queue",
			Description: "Inspect the GitOps promotion queue across services or for a specific service/context repository: open promotion pull requests awaiting merge, in-flight cluster rollouts, unpromoted upstream candidate versions ahead of each environment's active version, and optionally older/past upstream deployable versions behind the active version.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"service": map[string]any{
						"type":        "string",
						"description": "Service slug or display name. Optional if context_repo is provided, or omit both to inspect all services.",
					},
					"context_repo": map[string]any{
						"type":        "string",
						"description": "Source context repository slug or URL (e.g. 'org/billing-service', HTTPS URL, or SSH remote).",
					},
					"environment": map[string]any{
						"type":        "string",
						"description": "Optional environment filter (e.g. 'staging', 'production').",
					},
					"only_queued": map[string]any{
						"type":        "boolean",
						"description": "When true, omit environments and services that are up to date with no pending promotion PR or active rollout.",
					},
					"include_past": map[string]any{
						"type":        "boolean",
						"description": "When true, also include up to 20 older upstream deployable versions behind each environment's active version in 'past_versions'. Defaults to false.",
					},
				},
			},
			Annotations: &ToolAnnotations{
				Title:           "Get Deploy Queue",
				ReadOnlyHint:    boolPtr(true),
				DestructiveHint: boolPtr(false),
				IdempotentHint:  boolPtr(true),
			},
		},
		{
			Name:        "get_version_diff",
			Description: "Compare Git commits and diff summary between two versions of a service (or between an environment's active version and a target version). Select the service by service name or context repository.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"service": map[string]any{
						"type":        "string",
						"description": "Service slug or display name. Required unless context_repo is provided.",
					},
					"context_repo": map[string]any{
						"type":        "string",
						"description": "Source context repository slug or URL. Required unless service is provided.",
					},
					"environment": map[string]any{
						"type":        "string",
						"description": "Optional environment used to infer from_version when from_version is omitted.",
					},
					"from_version": map[string]any{
						"type":        "string",
						"description": "Base version/tag to compare from. Defaults to the active version in environment (or the highest-priority environment).",
					},
					"to_version": map[string]any{
						"type":        "string",
						"description": "Target version/tag to compare to. Defaults to 'latest' upstream candidate version.",
					},
					"include_full_messages": map[string]any{
						"type":        "boolean",
						"description": "When true, include each commit's full multi-line commit message in the 'message' field in addition to the single-line 'subject'. Defaults to false.",
					},
				},
			},
			Annotations: &ToolAnnotations{
				Title:           "Get Version Diff",
				ReadOnlyHint:    boolPtr(true),
				DestructiveHint: boolPtr(false),
				IdempotentHint:  boolPtr(true),
			},
		},
		{
			Name:        "promote",
			Description: "Trigger a GitOps version promotion for a service to an environment (via direct commit or Pull Request). Select the service by service name or context repository.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"target_version"},
				"properties": map[string]any{
					"service": map[string]any{
						"type":        "string",
						"description": "Service slug or display name. Required unless context_repo is provided.",
					},
					"context_repo": map[string]any{
						"type":        "string",
						"description": "Source context repository slug or URL. Required unless service is provided.",
					},
					"environment": map[string]any{
						"type":        "string",
						"description": "Target environment (e.g. 'staging', 'production'). Optional only when the service defines a single environment.",
					},
					"target_version": map[string]any{
						"type":        "string",
						"description": "Exact version/tag to promote (e.g. 'v1.4.2'), or 'latest' to resolve the newest upstream candidate version.",
					},
					"mode": map[string]any{
						"type":        "string",
						"enum":        []string{"direct", "pull_request"},
						"description": "Optional write strategy override ('direct' commit or 'pull_request'). Defaults to the environment's configured write_strategy.mode.",
					},
					"comment": map[string]any{
						"type":        "string",
						"description": "Optional promotion comment appended to the commit message or pull request body.",
					},
					"watch": map[string]any{
						"type":        "boolean",
						"description": "When true for a direct promotion and cluster status is enabled, wait until the Kubernetes rollout reaches ready or fails.",
					},
					"timeout_seconds": map[string]any{
						"type":        "integer",
						"description": "Timeout in seconds when watch is true (default 300, max 900).",
					},
				},
			},
			Annotations: &ToolAnnotations{
				Title:           "Promote Service Version",
				ReadOnlyHint:    boolPtr(false),
				DestructiveHint: boolPtr(false),
				IdempotentHint:  boolPtr(false),
			},
		},
		{
			Name:        "get_history",
			Description: "Inspect paginated Git-derived promotion history for a specific service, ordered newest-first, with optional environment and date/time filters. Select the service by service name or context repository.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"service": map[string]any{
						"type":        "string",
						"description": "Service slug or display name. Required unless context_repo is provided.",
					},
					"context_repo": map[string]any{
						"type":        "string",
						"description": "Source context repository slug or URL. Required unless service is provided.",
					},
					"environment": map[string]any{
						"type":        "string",
						"description": "Optional environment filter (e.g. 'staging', 'production').",
					},
					"limit": map[string]any{
						"type":        "integer",
						"description": "Maximum number of events to return (default 20, max 100).",
					},
					"offset": map[string]any{
						"type":        "integer",
						"description": "Number of newest events to skip for pagination (default 0).",
					},
					"since": map[string]any{
						"type":        "string",
						"description": "Optional inclusive start timestamp (RFC3339 or 'YYYY-MM-DD').",
					},
					"until": map[string]any{
						"type":        "string",
						"description": "Optional inclusive end timestamp (RFC3339 or 'YYYY-MM-DD', treated as end of UTC day).",
					},
				},
			},
			Annotations: &ToolAnnotations{
				Title:           "Get Service History",
				ReadOnlyHint:    boolPtr(true),
				DestructiveHint: boolPtr(false),
				IdempotentHint:  boolPtr(true),
			},
		},
	}

	s.handlers["list_services"] = s.handleListServices
	s.handlers["get_deployed"] = s.handleGetDeployed
	s.handlers["get_deploy_queue"] = s.handleGetDeployQueue
	s.handlers["get_version_diff"] = s.handleGetVersionDiff
	s.handlers["get_history"] = s.handleGetHistory
	s.handlers["promote"] = s.handlePromote
}

func toolJSON(v any) CallToolResult {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return toolError("failed to marshal response: " + err.Error())
	}
	return CallToolResult{
		Content: []ContentBlock{{Type: "text", Text: string(b)}},
	}
}

func toolJSONWithError(v any) CallToolResult {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return toolError("failed to marshal response: " + err.Error())
	}
	return CallToolResult{
		Content: []ContentBlock{{Type: "text", Text: string(b)}},
		IsError: true,
	}
}

func toolError(msg string) CallToolResult {
	return CallToolResult{
		Content: []ContentBlock{{Type: "text", Text: msg}},
		IsError: true,
	}
}
