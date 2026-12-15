package indexer

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"deploystackr/pkg/config"
	"deploystackr/pkg/store"
)

func TestDiscoverInRepoConfig(t *testing.T) {
	// 1. Create a dummy gitops git repo
	gitopsDir := t.TempDir()

	runCmd := func(dir string, name string, args ...string) {
		cmd := exec.Command(name, args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s %v failed: %s (%v)", name, args, string(out), err)
		}
	}

	runCmd(gitopsDir, "git", "init", "-b", "main")
	runCmd(gitopsDir, "git", "config", "user.name", "Tester")
	runCmd(gitopsDir, "git", "config", "user.email", "test@example.com")

	// Create values.yaml
	appDir := filepath.Join(gitopsDir, "apps", "staging")
	if err := os.MkdirAll(appDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(appDir, "values.yaml"), []byte("image:\n  tag: v1.0.0\n"), 0644); err != nil {
		t.Fatal(err)
	}

	// Create .deploystackr.yaml in root of the GitOps repo
	inRepoYaml := `
version: "1"
services:
  discovered-service:
    display_name: "Discovered Service"
    source:
      type: "git_tags"
      repository: "https://github.com/org/discovered.git"
    environments:
      staging:
        target:
          file: "apps/staging/values.yaml"
          path: "$.image.tag"
`
	if err := os.WriteFile(filepath.Join(gitopsDir, ".deploystackr.yaml"), []byte(inRepoYaml), 0644); err != nil {
		t.Fatal(err)
	}

	runCmd(gitopsDir, "git", "add", "-A")
	runCmd(gitopsDir, "git", "commit", "-m", "chore: initial gitops setup with .deploystackr.yaml")

	// 2. Set up DeployStackr with bootstrap config pointing only to the GitOps repo
	bootstrapCfg := &config.Config{
		Version: "1",
		GitOps: config.GitOpsConfig{
			Repo:   gitopsDir,
			Branch: "master",
		},
		Services: make(map[string]*config.ServiceConfig),
	}

	// Also check branch name (git init can be master or main)
	out, _ := exec.Command("git", "-C", gitopsDir, "branch", "--show-current").Output()
	branch := string(out)
	if branch != "" {
		bootstrapCfg.GitOps.Branch = string([]rune(branch)[:len(branch)-1]) // trim newline
	}

	memStore := store.NewMemoryStore()
	scratchDir := t.TempDir()

	idx, err := NewIndexer(bootstrapCfg, memStore, scratchDir)
	if err != nil {
		t.Fatalf("failed to create indexer: %v", err)
	}

	// 3. Run ReindexAll
	if err := idx.ReindexAll(context.Background()); err != nil {
		t.Fatalf("reindex failed: %v", err)
	}

	// 4. Verify discovered-service was loaded into idx.cfg.Services
	if len(idx.cfg.Services) != 1 {
		t.Fatalf("expected 1 service discovered, got %d", len(idx.cfg.Services))
	}
	svc, ok := idx.cfg.Services["discovered-service"]
	if !ok {
		t.Fatalf("expected discovered-service in idx.cfg.Services")
	}
	if svc.DisplayName != "Discovered Service" {
		t.Errorf("expected DisplayName 'Discovered Service', got '%s'", svc.DisplayName)
	}

	// 5. Verify the indexer indexed the environment version from values.yaml
	evt := memStore.GetActiveEvent("discovered-service", "staging")
	if evt == nil {
		t.Fatalf("expected active deployment event for discovered-service/staging")
	}
	if evt.Version != "v1.0.0" {
		t.Errorf("expected active version v1.0.0, got %s", evt.Version)
	}
}

func TestIndexerMultiTargetAlignmentAndMismatch(t *testing.T) {
	gitopsDir := t.TempDir()
	runCmd := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = gitopsDir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %s (%v)", args, string(out), err)
		}
	}

	runCmd("init", "-b", "main")
	runCmd("config", "user.name", "Tester")
	runCmd("config", "user.email", "test@example.com")

	//commit 1: misaligned multi-path + multi-match filter
	manifest1 := `images:
  - name: nousresearch/hermes-agent
    newTag: v1.2.0
  - name: nousresearch/hermes-agent
    newTag: v1.0.0
worker:
  image: ghcr.io/org/worker:v1.2.0
`
	if err := os.WriteFile(filepath.Join(gitopsDir, "kustomization.yaml"), []byte(manifest1), 0644); err != nil {
		t.Fatal(err)
	}
	runCmd("add", "-A")
	runCmd("commit", "-m", "chore: initial misaligned targets")

	cfg := &config.Config{
		Version: "1",
		GitOps: config.GitOpsConfig{
			Repo:   gitopsDir,
			Branch: "main",
		},
		Services: map[string]*config.ServiceConfig{
			"hermes": {
				Environments: map[string]*config.EnvironmentConfig{
					"staging": {
						Repo:   gitopsDir,
						Branch: "main",
						Target: config.TargetConfig{
							File: "kustomization.yaml",
							Paths: []string{
								"$.images[?@.name == 'nousresearch/hermes-agent'].newTag",
								"$.worker.image",
							},
						},
					},
				},
			},
		},
	}

	memStore := store.NewMemoryStore()
	idx, err := NewIndexer(cfg, memStore, t.TempDir())
	if err != nil {
		t.Fatalf("NewIndexer failed: %v", err)
	}
	if err := idx.ReindexService(context.Background(), "hermes"); err != nil {
		t.Fatalf("ReindexService failed: %v", err)
	}

	//active version reflects the first target
	evt := memStore.GetActiveEvent("hermes", "staging")
	if evt == nil || evt.Version != "v1.2.0" {
		t.Fatalf("expected active version v1.2.0, got %+v", evt)
	}

	mismatch := memStore.GetTargetMismatch("hermes", "staging")
	if mismatch == nil {
		t.Fatalf("expected target mismatch when second filter match is v1.0.0")
	}
	if mismatch.Expected != "v1.2.0" || len(mismatch.Values) != 3 {
		t.Fatalf("unexpected mismatch payload: %+v", mismatch)
	}

	//commit 2: re-align all targets (including repo/app:v1.2.0 vs bare v1.2.0)
	manifest2 := `images:
  - name: nousresearch/hermes-agent
    newTag: v1.2.0
  - name: nousresearch/hermes-agent
    newTag: v1.2.0
worker:
  image: ghcr.io/org/worker:1.2.0
`
	if err := os.WriteFile(filepath.Join(gitopsDir, "kustomization.yaml"), []byte(manifest2), 0644); err != nil {
		t.Fatal(err)
	}
	runCmd("add", "-A")
	runCmd("commit", "-m", "chore: align all targets to v1.2.0")

	if err := idx.ReindexService(context.Background(), "hermes"); err != nil {
		t.Fatalf("ReindexService after align failed: %v", err)
	}
	if got := memStore.GetTargetMismatch("hermes", "staging"); got != nil {
		t.Fatalf("expected mismatch cleared after alignment, got %+v", got)
	}
}

func TestIndexerHCLMultiTargetAlignment(t *testing.T) {
	gitopsDir := t.TempDir()
	runCmd := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = gitopsDir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %s (%v)", args, string(out), err)
		}
	}

	runCmd("init", "-b", "main")
	runCmd("config", "user.name", "Tester")
	runCmd("config", "user.email", "test@example.com")

	tf1 := `variable "api_version" {
  default = "v1.2.0"
}

resource "aws_lambda_function" "api" {
  image_uri = "123456789012.dkr.ecr.us-east-1.amazonaws.com/api:v1.0.0"
}
`
	if err := os.WriteFile(filepath.Join(gitopsDir, "main.tf"), []byte(tf1), 0644); err != nil {
		t.Fatal(err)
	}
	runCmd("add", "-A")
	runCmd("commit", "-m", "chore: initial misaligned tf targets")

	cfg := &config.Config{
		Version: "1",
		GitOps: config.GitOpsConfig{
			Repo:   gitopsDir,
			Branch: "main",
		},
		Services: map[string]*config.ServiceConfig{
			"lambda-api": {
				Environments: map[string]*config.EnvironmentConfig{
					"prod": {
						Repo:   gitopsDir,
						Branch: "main",
						Target: config.TargetConfig{
							File: "main.tf",
							Paths: []string{
								"$.variable.api_version.default",
								"$.resource.aws_lambda_function.api.image_uri",
							},
						},
					},
				},
			},
		},
	}

	memStore := store.NewMemoryStore()
	idx, err := NewIndexer(cfg, memStore, t.TempDir())
	if err != nil {
		t.Fatalf("NewIndexer failed: %v", err)
	}
	if err := idx.ReindexService(context.Background(), "lambda-api"); err != nil {
		t.Fatalf("ReindexService failed: %v", err)
	}

	evt := memStore.GetActiveEvent("lambda-api", "prod")
	if evt == nil || evt.Version != "v1.2.0" {
		t.Fatalf("expected active version v1.2.0, got %+v", evt)
	}
	mismatch := memStore.GetTargetMismatch("lambda-api", "prod")
	if mismatch == nil || len(mismatch.Values) != 2 {
		t.Fatalf("expected mismatch with 2 values, got %+v", mismatch)
	}

	tf2 := `variable "api_version" {
  default = "v1.2.0"
}

resource "aws_lambda_function" "api" {
  image_uri = "123456789012.dkr.ecr.us-east-1.amazonaws.com/api:1.2.0"
}
`
	if err := os.WriteFile(filepath.Join(gitopsDir, "main.tf"), []byte(tf2), 0644); err != nil {
		t.Fatal(err)
	}
	runCmd("add", "-A")
	runCmd("commit", "-m", "chore: align tf targets to 1.2.0")

	if err := idx.ReindexService(context.Background(), "lambda-api"); err != nil {
		t.Fatalf("ReindexService after align failed: %v", err)
	}
	if got := memStore.GetTargetMismatch("lambda-api", "prod"); got != nil {
		t.Fatalf("expected mismatch cleared after HCL alignment, got %+v", got)
	}
}
