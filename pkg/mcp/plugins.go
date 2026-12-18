package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"deploystackr/pkg/auth"
	"deploystackr/pkg/config"
	"deploystackr/pkg/plugin"
)

func (s *Server) allTools() []Tool {
	if s.deps.Plugins == nil {
		return s.tools
	}
	bindings := s.deps.Plugins.MCPTools()
	if len(bindings) < 1 {
		return s.tools
	}

	out := make([]Tool, 0, len(s.tools)+len(bindings))
	out = append(out, s.tools...)
	for _, b := range bindings {
		desc := strings.TrimSpace(b.Action.Description)
		if desc == "" {
			desc = b.Action.Title
		}
		if b.Manifest != nil && b.Manifest.Name != "" {
			desc = fmt.Sprintf("[%s] %s", b.Manifest.Name, desc)
		}

		schema := buildPluginToolSchema(b.Action)
		readOnly := b.Action.RequiredPermission != "deploy"
		out = append(out, Tool{
			Name:        b.ToolName,
			Description: desc,
			InputSchema: schema,
			Annotations: &ToolAnnotations{
				Title:           b.Action.Title,
				ReadOnlyHint:    boolPtr(readOnly),
				DestructiveHint: boolPtr(false),
				IdempotentHint:  boolPtr(readOnly),
			},
		})
	}
	return out
}

func buildPluginToolSchema(act plugin.ActionSpec) map[string]any {
	schema := map[string]any{
		"type":       "object",
		"properties": map[string]any{},
	}
	if act.InputSchema != nil {
		for k, v := range act.InputSchema {
			if k == "properties" || k == "required" {
				continue
			}
			schema[k] = v
		}
		if rawReq, ok := act.InputSchema["required"].([]string); ok {
			reqCopy := make([]string, len(rawReq))
			copy(reqCopy, rawReq)
			schema["required"] = reqCopy
		} else if rawReqAny, ok := act.InputSchema["required"].([]any); ok {
			reqCopy := make([]any, len(rawReqAny))
			copy(reqCopy, rawReqAny)
			schema["required"] = reqCopy
		}
	}
	props := map[string]any{}
	if act.InputSchema != nil {
		if existing, ok := act.InputSchema["properties"].(map[string]any); ok {
			for k, v := range existing {
				props[k] = v
			}
		}
	}
	schema["properties"] = props
	if act.Scope != "global" {
		if _, exists := props["service"]; !exists {
			props["service"] = map[string]any{
				"type":        "string",
				"description": "Service slug or display name.",
			}
		}
		if _, exists := props["context_repo"]; !exists {
			props["context_repo"] = map[string]any{
				"type":        "string",
				"description": "Source context repository slug or URL.",
			}
		}
	}
	if act.Scope == "environment" {
		if _, exists := props["environment"]; !exists {
			props["environment"] = map[string]any{
				"type":        "string",
				"description": "Target environment name.",
			}
		}
	}
	if act.Scope == "version" {
		if _, exists := props["version"]; !exists {
			props["version"] = map[string]any{
				"type":        "string",
				"description": "Target release version.",
			}
		}
	}
	return schema
}

func (s *Server) findPluginTool(name string) (plugin.MCPToolBinding, bool) {
	if s.deps.Plugins == nil {
		return plugin.MCPToolBinding{}, false
	}
	for _, b := range s.deps.Plugins.MCPTools() {
		if b.ToolName == name {
			return b, true
		}
	}
	return plugin.MCPToolBinding{}, false
}

func (s *Server) callPluginTool(ctx context.Context, binding plugin.MCPToolBinding, raw json.RawMessage) CallToolResult {
	var args struct {
		Service     string          `json:"service"`
		ContextRepo string          `json:"context_repo"`
		Environment string          `json:"environment"`
		Version     string          `json:"version"`
		Input       json.RawMessage `json:"input"`
	}
	if len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, &args); err != nil {
			return toolError("invalid arguments: " + err.Error())
		}
	}

	svcName := strings.TrimSpace(args.Service)
	var svcCfg *config.ServiceConfig
	if svcName != "" || strings.TrimSpace(args.ContextRepo) != "" {
		resolvedName, resolvedCfg, err := ResolveSingleService(s.deps.Config, args.Service, args.ContextRepo)
		if err != nil {
			return toolError(err.Error())
		}
		svcName = resolvedName
		svcCfg = resolvedCfg
	}

	resolvedEnv := strings.TrimSpace(args.Environment)
	var envCfg *config.EnvironmentConfig
	if resolvedEnv != "" && svcCfg != nil {
		name, cfg, err := ResolveEnvironment(svcName, svcCfg, resolvedEnv)
		if err != nil {
			return toolError(err.Error())
		}
		resolvedEnv = name
		envCfg = cfg
	}

	ra := authFromContext(ctx)
	if binding.Action.RequiredPermission == "deploy" {
		if svcCfg != nil {
			if allowed, reason := auth.EvaluatePermission(ra.user, svcCfg, envCfg); !allowed {
				return toolError("Forbidden: " + reason)
			}
		} else if ra.user == nil {
			return toolError("Forbidden: authentication required")
		}
	}

	input := args.Input
	if len(input) < 1 {
		input = raw
	}

	var userInfo *plugin.ActionUserInfo
	if ra.user != nil {
		userInfo = &plugin.ActionUserInfo{
			Username: ra.user.Username,
			Name:     ra.user.Name,
			Email:    ra.user.Email,
		}
	}

	res, err := s.deps.Plugins.InvokeAction(ctx, binding.PluginID, binding.Action.ID, plugin.ActionInvokeRequest{
		Service:     svcName,
		Environment: resolvedEnv,
		Version:     strings.TrimSpace(args.Version),
		Input:       input,
		User:        userInfo,
	})
	if err != nil {
		return toolError(err.Error())
	}
	if res.Status == "error" {
		return toolError(res.Error)
	}
	return toolJSON(res)
}
