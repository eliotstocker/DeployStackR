package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"time"

	"deploystackr/pkg/webhook"
)

func (s *Server) triggerAsyncReindex(logMsg string) {
	if s.indexer == nil {
		return
	}
	go func() {
		log.Print(logMsg)
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		_ = s.indexer.ReindexAll(ctx)
	}()
}

func (s *Server) processReleaseWebhook(w http.ResponseWriter, rel *webhook.InboundReleasePayload) {
	s.dispatcher.Dispatch(webhook.EventNewVersionAvailable, webhook.NewVersionAvailableEvent{
		Event:       webhook.EventNewVersionAvailable,
		Service:     rel.Service,
		Version:     rel.Version,
		Description: rel.Description,
		Changelog:   rel.Changelog,
		Timestamp:   time.Now(),
	}, rel.Service)

	s.triggerAsyncReindex(fmt.Sprintf("[webhook] New release %s for service %s processed", rel.Version, rel.Service))

	writeJSON(w, http.StatusOK, map[string]any{
		"status":  "ok",
		"message": fmt.Sprintf("release %s for service %s accepted", rel.Version, rel.Service),
		"service": rel.Service,
		"version": rel.Version,
	})
}

func (s *Server) processPRWebhook(w http.ResponseWriter, pr *webhook.InboundPRMergedPayload) {
	s.clearPendingPRFromWebhook(pr)
	s.dispatcher.Dispatch(webhook.EventPRMerged, webhook.PRMergedEvent{
		Event:       webhook.EventPRMerged,
		Service:     pr.Service,
		Environment: pr.Environment,
		PRNumber:    pr.PRNumber,
		CommitSHA:   pr.CommitSHA,
		Branch:      pr.Branch,
		MergedBy:    pr.MergedBy,
		Timestamp:   time.Now(),
	}, pr.Service)

	s.triggerAsyncReindex(fmt.Sprintf("[webhook] PR #%d closed or merged (service: %s, env: %s), triggering reindex", pr.PRNumber, pr.Service, pr.Environment))

	resp := map[string]any{
		"status":    "ok",
		"message":   fmt.Sprintf("pr #%d event accepted", pr.PRNumber),
		"pr_number": pr.PRNumber,
	}
	if pr.Service != "" {
		resp["service"] = pr.Service
	}
	writeJSON(w, http.StatusOK, resp)
}

func readWebhookBody(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	body, err := io.ReadAll(io.LimitReader(r.Body, maxWebhookBodySize+1))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "failed to read body: " + err.Error()})
		return nil, false
	}
	if len(body) > maxWebhookBodySize {
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "webhook payload too large"})
		return nil, false
	}
	return body, true
}

func (s *Server) handleWebhook(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	body, ok := readWebhookBody(w, r)
	if !ok {
		return
	}

	ghEvent := r.Header.Get("X-GitHub-Event")
	if ghEvent == "release" {
		if rel, err := webhook.ParseReleaseRequest(r, body); err == nil && rel.Service != "" {
			s.processReleaseWebhook(w, rel)
			return
		}
	}
	if ghEvent == "pull_request" {
		if pr, err := webhook.ParsePRMergedRequest(r, body); err == nil {
			s.processPRWebhook(w, pr)
			return
		}
	}

	var raw map[string]any
	if err := json.Unmarshal(body, &raw); err == nil {
		if raw["event"] == "release" || (raw["service"] != nil && raw["version"] != nil && raw["target_version"] == nil) {
			if rel, err := webhook.ParseReleaseRequest(r, body); err == nil && rel.Service != "" {
				s.processReleaseWebhook(w, rel)
				return
			}
		}
		if raw["event"] == "pr_merged" || raw["pull_request"] != nil {
			if pr, err := webhook.ParsePRMergedRequest(r, body); err == nil {
				s.processPRWebhook(w, pr)
				return
			}
		}
	}

	s.triggerAsyncReindex("[webhook] Received Git push event, reindexing all services...")
	writeJSON(w, http.StatusOK, map[string]string{
		"status":  "ok",
		"message": "re-index triggered",
	})
}

func (s *Server) handleWebhookRelease(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	body, ok := readWebhookBody(w, r)
	if !ok {
		return
	}

	rel, err := webhook.ParseReleaseRequest(r, body)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	s.processReleaseWebhook(w, rel)
}

func (s *Server) handleWebhookPR(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	body, ok := readWebhookBody(w, r)
	if !ok {
		return
	}

	pr, err := webhook.ParsePRMergedRequest(r, body)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	s.processPRWebhook(w, pr)
}

func (s *Server) clearPendingPRFromWebhook(pr *webhook.InboundPRMergedPayload) {
	if pr == nil {
		return
	}
	clearedSvc, clearedEnv := "", ""
	if pr.PRNumber > 0 {
		clearedSvc, clearedEnv = s.store.ClearPendingPRByNumber(pr.PRNumber)
	}
	if clearedSvc == "" && pr.Branch != "" {
		clearedSvc, clearedEnv = s.store.ClearPendingPRByBranch(pr.Branch)
	}
	if clearedSvc == "" && pr.Service != "" && pr.Environment != "" {
		s.store.ClearPendingPR(pr.Service, pr.Environment)
		clearedSvc = pr.Service
		clearedEnv = pr.Environment
	}
	if clearedSvc != "" {
		pr.Service = clearedSvc
	}
	if clearedEnv != "" {
		pr.Environment = clearedEnv
	}
}

func (s *Server) handleWebhooksList(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"configured": s.cfg.Webhooks,
		"history":    s.dispatcher.GetHistory(),
	})
}
