package api

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"deploystackr/pkg/auth"
	"deploystackr/pkg/cluster"
	"deploystackr/pkg/deployer"
	"deploystackr/pkg/store"
	"deploystackr/pkg/webhook"
)

func (s *Server) handlePromote(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var req deployer.PromotionRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json: " + err.Error()})
		return
	}

	if req.Service == "" || req.Environment == "" || req.TargetVersion == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "service, environment, and target_version are required"})
		return
	}

	user := s.authMgr.GetUserFromDeploymentRequest(r)

	svcCfg, exists := s.cfg.Services[req.Service]
	if !exists {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": fmt.Sprintf("service '%s' not found", req.Service)})
		return
	}
	envCfg, envExists := svcCfg.Environments[req.Environment]
	if !envExists {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": fmt.Sprintf("environment '%s' not found for service '%s'", req.Environment, req.Service)})
		return
	}

	allowed, reason := auth.EvaluatePermission(user, svcCfg, envCfg)
	if !allowed {
		log.Printf("[promote] permission denied for user %v on %s/%s: %s", user, req.Service, req.Environment, reason)
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "Forbidden: " + reason})
		return
	}

	if user != nil && req.User == "" {
		if user.Name != "" {
			req.User = user.Name
		} else {
			req.User = user.Username
		}
	} else if userHeader := r.Header.Get("X-Forwarded-User"); userHeader != "" && req.User == "" {
		req.User = userHeader
	}
	if user != nil {
		if req.Email == "" && user.Email != "" {
			req.Email = user.Email
		}
		if req.GitHubToken == "" && user.Token != "" {
			req.GitHubToken = user.Token
		}
	}

	s.dispatcher.Dispatch(webhook.EventDeploymentRequested, webhook.DeploymentRequestedEvent{
		Event:         webhook.EventDeploymentRequested,
		Service:       req.Service,
		Environment:   req.Environment,
		TargetVersion: req.TargetVersion,
		User:          req.User,
		Timestamp:     time.Now(),
	}, req.Service)

	result, err := s.deployer.Promote(r.Context(), req)
	if err != nil {
		log.Printf("[promote] error promoting %s to %s (%s): %v", req.Service, req.Environment, req.TargetVersion, err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	if result.Mode == "pull_request" {
		s.store.SetPendingPR(req.Service, req.Environment, &store.PendingPR{
			Service:       req.Service,
			Environment:   req.Environment,
			TargetVersion: req.TargetVersion,
			Branch:        result.Branch,
			PRNumber:      result.PRNumber,
			PRURL:         result.PRURL,
			User:          req.User,
			CreatedAt:     time.Now(),
		})
	}

	s.dispatcher.Dispatch(webhook.EventDeploymentCompleted, webhook.DeploymentCompletedEvent{
		Event:         webhook.EventDeploymentCompleted,
		Service:       req.Service,
		Environment:   req.Environment,
		TargetVersion: req.TargetVersion,
		User:          req.User,
		CommitSHA:     result.CommitSHA,
		PRNumber:      result.PRNumber,
		PRURL:         result.PRURL,
		Timestamp:     time.Now(),
	}, req.Service)

	if (r.URL.Query().Get("watch") == "true" || r.URL.Query().Get("wait") == "true") && result.Mode == "direct" && s.clusterChecker != nil && s.clusterChecker.IsAvailable() {
		timeoutSec := 300
		if tStr := r.URL.Query().Get("timeout"); tStr != "" {
			if val, err := strconv.Atoi(tStr); err == nil && val > 0 {
				timeoutSec = val
			}
		}
		if timeoutSec > 900 {
			timeoutSec = 900
		}

		extendWriteDeadline(w, time.Duration(timeoutSec+30)*time.Second)

		finalStatus, err := cluster.Watch(r.Context(), timeoutSec, 2*time.Second, func(ctx context.Context) *cluster.Status {
			return s.resolveClusterStatus(ctx, req.Service, req.Environment, req.TargetVersion, svcCfg, envCfg)
		}, nil)
		if err != nil {
			statusHTTP := http.StatusExpectationFailed
			if strings.Contains(err.Error(), "timed out") {
				statusHTTP = http.StatusGatewayTimeout
			}
			writeJSON(w, statusHTTP, map[string]any{
				"status":     "failed",
				"promotion":  result,
				"deployment": finalStatus,
				"error":      err.Error(),
			})
			return
		}

		writeJSON(w, http.StatusOK, map[string]any{
			"status":     "ready",
			"promotion":  result,
			"deployment": finalStatus,
		})
		return
	}

	writeJSON(w, http.StatusOK, result)
}
