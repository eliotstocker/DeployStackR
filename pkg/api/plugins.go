package api

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"deploystackr/pkg/auth"
	"deploystackr/pkg/config"
	"deploystackr/pkg/plugin"
)

func (s *Server) handlePluginsList(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.pluginMgr == nil {
		writeJSON(w, http.StatusOK, []plugin.PluginStatus{})
		return
	}
	writeJSON(w, http.StatusOK, s.pluginMgr.ListPlugins())
}

func (s *Server) handlePluginEvents(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.pluginMgr == nil || s.pluginMgr.Bus() == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "plugin event bus unavailable"})
		return
	}

	serviceFilter := strings.TrimSpace(r.URL.Query().Get("service"))
	extendWriteDeadline(w, 24*time.Hour)

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	flusher, _ := w.(http.Flusher)
	ch, unsub := s.pluginMgr.Bus().Subscribe(serviceFilter)
	defer unsub()

	_, _ = fmt.Fprint(w, ": connected\n\n")
	if flusher != nil {
		flusher.Flush()
	}

	ticker := time.NewTicker(25 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
			_, _ = fmt.Fprint(w, ": keepalive\n\n")
			if flusher != nil {
				flusher.Flush()
			}
		case ev, ok := <-ch:
			if !ok {
				return
			}
			data, err := json.Marshal(ev)
			if err != nil {
				continue
			}
			_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev.Kind, string(data))
			if flusher != nil {
				flusher.Flush()
			}
		}
	}
}

func (s *Server) handlePluginSubroutes(w http.ResponseWriter, r *http.Request) {
	//Expected: /api/plugins/{id}/actions/{action}
	path := strings.TrimPrefix(r.URL.Path, "/api/plugins/")
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) != 3 || parts[1] != "actions" || parts[0] == "" || parts[2] == "" {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.pluginMgr == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "plugins are not enabled"})
		return
	}

	pluginID := parts[0]
	actionID := parts[2]

	actSpec, ok := s.pluginMgr.GetAction(pluginID, actionID)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": fmt.Sprintf("action '%s/%s' not found", pluginID, actionID)})
		return
	}

	var req plugin.ActionInvokeRequest
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "failed to read request body"})
		return
	}
	if len(strings.TrimSpace(string(body))) > 0 {
		if err := json.Unmarshal(body, &req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json: " + err.Error()})
			return
		}
	}

	user := s.authMgr.GetUserFromDeploymentRequest(r)
	if actSpec.RequiredPermission == "deploy" {
		if req.Service != "" {
			svcCfg, exists := s.cfg.Services[req.Service]
			if !exists {
				writeJSON(w, http.StatusNotFound, map[string]string{"error": fmt.Sprintf("service '%s' not found", req.Service)})
				return
			}
			var envCfg *config.EnvironmentConfig
			if req.Environment != "" {
				var envOK bool
				envCfg, envOK = svcCfg.Environments[req.Environment]
				if !envOK {
					writeJSON(w, http.StatusNotFound, map[string]string{"error": fmt.Sprintf("environment '%s' not found for service '%s'", req.Environment, req.Service)})
					return
				}
			}
			if allowed, reason := auth.EvaluatePermission(user, svcCfg, envCfg); !allowed {
				writeJSON(w, http.StatusForbidden, map[string]string{"error": "Forbidden: " + reason})
				return
			}
		} else if user == nil {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "Forbidden: authentication required"})
			return
		}
	}

	if user != nil {
		req.User = &plugin.ActionUserInfo{
			Username: user.Username,
			Name:     user.Name,
			Email:    user.Email,
		}
	}

	res, err := s.pluginMgr.InvokeAction(r.Context(), pluginID, actionID, req)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, res)
}
