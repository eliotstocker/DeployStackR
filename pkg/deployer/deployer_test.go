package deployer

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"deploystackr/pkg/ast"
	"deploystackr/pkg/config"
)

func TestComputeNewTargetValue(t *testing.T) {
	tests := []struct {
		oldVal        string
		path          string
		targetVersion string
		expected      string
	}{
		{
			oldVal:        "lscr.io/linuxserver/qbittorrent:latest",
			path:          "$.spec.template.spec.containers[0].image",
			targetVersion: "5.3.0_v2.1.2-ls485",
			expected:      "lscr.io/linuxserver/qbittorrent:5.3.0_v2.1.2-ls485",
		},
		{
			oldVal:        "filebrowser/filebrowser:latest",
			path:          "$.spec.template.spec.containers[0].image",
			targetVersion: "v2.63.9",
			expected:      "filebrowser/filebrowser:v2.63.9",
		},
		{
			oldVal:        "octoeverywhere/octoeverywhere:latest",
			path:          "$.spec.template.spec.containers[0].image",
			targetVersion: "5.4.1",
			expected:      "octoeverywhere/octoeverywhere:5.4.1",
		},
		{
			oldVal:        "alexxit/go2rtc",
			path:          "$.spec.template.spec.containers[0].image",
			targetVersion: "v1.9.4",
			expected:      "alexxit/go2rtc:v1.9.4",
		},
		{
			oldVal:        "0.15.3",
			path:          "$.spec.chart.spec.version",
			targetVersion: "v0.16.0",
			expected:      "v0.16.0",
		},
		{
			oldVal:        "v1.14.5",
			path:          "$.spec.chart.spec.version",
			targetVersion: "v1.21.3",
			expected:      "v1.21.3",
		},
		{
			oldVal:        "custom.registry.local:5000/my-app:1.0.0",
			path:          "$.spec.template.spec.containers[0].image",
			targetVersion: "1.1.0",
			expected:      "custom.registry.local:5000/my-app:1.1.0",
		},
	}

	for _, tc := range tests {
		got := computeNewTargetValue(tc.oldVal, tc.path, tc.targetVersion)
		if got != tc.expected {
			t.Errorf("computeNewTargetValue(%q, %q, %q) = %q; expected %q", tc.oldVal, tc.path, tc.targetVersion, got, tc.expected)
		}
	}
}

func TestMutateTargetFile_MultiplePathsAndMultiMatch(t *testing.T) {
	origYAML := `app:
  tag: v1.0.0
worker:
  image: ghcr.io/org/worker:v0.9.0
`
	target := config.TargetConfig{
		File: "values.yaml",
		Paths: []string{
			"$.app.tag",
			"$.worker.image",
		},
	}

	mutated, oldPrimary, err := mutateTargetFile([]byte(origYAML), target, "v1.2.0")
	if err != nil {
		t.Fatalf("mutateTargetFile multi-path failed: %v", err)
	}
	if oldPrimary != "v1.0.0" {
		t.Errorf("expected oldPrimary v1.0.0, got %q", oldPrimary)
	}
	out := string(mutated)
	if !strings.Contains(out, "tag: v1.2.0") {
		t.Errorf("expected app.tag updated to v1.2.0, got:\n%s", out)
	}
	if !strings.Contains(out, "image: ghcr.io/org/worker:v1.2.0") {
		t.Errorf("expected worker.image updated to ghcr.io/org/worker:v1.2.0, got:\n%s", out)
	}

	kustomizeYAML := `images:
  - name: nousresearch/hermes-agent
    newTag: v1.0.0
  - name: nousresearch/hermes-agent
    newTag: v0.8.0
`
	filterTarget := config.TargetConfig{
		File: "kustomization.yaml",
		Path: "$.images[?@.name == 'nousresearch/hermes-agent'].newTag",
	}
	mutatedFilter, oldFilter, err := mutateTargetFile([]byte(kustomizeYAML), filterTarget, "v1.3.0")
	if err != nil {
		t.Fatalf("mutateTargetFile multi-match failed: %v", err)
	}
	if oldFilter != "v1.0.0" {
		t.Errorf("expected oldFilter v1.0.0, got %q", oldFilter)
	}
	vals, err := ast.ExtractValues(mutatedFilter, "kustomization.yaml", filterTarget.Path)
	if err != nil {
		t.Fatalf("ExtractValues failed: %v", err)
	}
	if len(vals) != 2 || vals[0] != "v1.3.0" || vals[1] != "v1.3.0" {
		t.Fatalf("expected all filter matches updated to v1.3.0, got %+v", vals)
	}
}

func TestMutateTargetFile_HCLMultiPath(t *testing.T) {
	origTF := `variable "api_version" {
  default = "v1.0.0"
}

resource "aws_lambda_function" "api" {
  function_name = "api"
  package_type  = "Image"
  image_uri     = "123456789012.dkr.ecr.us-east-1.amazonaws.com/api:v1.0.0"
}
`
	target := config.TargetConfig{
		File: "main.tf",
		Paths: []string{
			"$.resource.aws_lambda_function.api.image_uri",
			"$.variable.api_version.default",
		},
	}

	mutated, oldPrimary, err := mutateTargetFile([]byte(origTF), target, "v1.4.0")
	if err != nil {
		t.Fatalf("mutateTargetFile HCL failed: %v", err)
	}
	if oldPrimary != "123456789012.dkr.ecr.us-east-1.amazonaws.com/api:v1.0.0" {
		t.Errorf("unexpected oldPrimary: %q", oldPrimary)
	}
	out := string(mutated)
	if !strings.Contains(out, `image_uri     = "123456789012.dkr.ecr.us-east-1.amazonaws.com/api:v1.4.0"`) {
		t.Errorf("expected ECR image_uri tag updated, got:\n%s", out)
	}
	if !strings.Contains(out, `default = "v1.4.0"`) {
		t.Errorf("expected variable default updated to v1.4.0, got:\n%s", out)
	}
}

func runGitCmd(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Test User",
		"GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=Test Committer",
		"GIT_COMMITTER_EMAIL=committer@example.com",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %s: %v", args, string(out), err)
	}
	return string(out)
}

func TestShallowCloneDirectAndBranchPush(t *testing.T) {
	tmpDir := t.TempDir()
	bareDir := filepath.Join(tmpDir, "remote.git")
	seedDir := filepath.Join(tmpDir, "seed")

	runGitCmd(t, tmpDir, "init", "--bare", "--initial-branch=main", bareDir)
	runGitCmd(t, tmpDir, "clone", "file://"+bareDir, seedDir)
	runGitCmd(t, seedDir, "checkout", "-B", "main")

	if err := os.WriteFile(filepath.Join(seedDir, "values.yaml"), []byte("tag: v1.0.0\n"), 0644); err != nil {
		t.Fatalf("write initial file: %v", err)
	}
	runGitCmd(t, seedDir, "add", "values.yaml")
	runGitCmd(t, seedDir, "commit", "-m", "init v1.0.0")

	if err := os.WriteFile(filepath.Join(seedDir, "values.yaml"), []byte("tag: v1.0.1\n"), 0644); err != nil {
		t.Fatalf("write second commit: %v", err)
	}
	runGitCmd(t, seedDir, "add", "values.yaml")
	runGitCmd(t, seedDir, "commit", "-m", "bump v1.0.1")
	runGitCmd(t, seedDir, "push", "-u", "origin", "main")

	repoURL := "file://" + bareDir
	ctx := context.Background()

	//direct push from depth-1 clone
	directDir := filepath.Join(tmpDir, "direct-work")
	if err := cloneWorkDir(ctx, repoURL, "main", directDir); err != nil {
		t.Fatalf("cloneWorkDir direct failed: %v", err)
	}
	if err := os.WriteFile(filepath.Join(directDir, "values.yaml"), []byte("tag: v1.0.2\n"), 0644); err != nil {
		t.Fatalf("write direct update: %v", err)
	}
	directSHA, err := commitAndPush(ctx, directDir, "main", "chore: bump to v1.0.2", "DeployStackr", "bot@deploystac.kr", false)
	if err != nil {
		t.Fatalf("commitAndPush direct failed: %v", err)
	}
	headSHA := strings.TrimSpace(runGitCmd(t, bareDir, "rev-parse", "refs/heads/main"))
	if headSHA != directSHA {
		t.Fatalf("expected bare main HEAD %s, got %s", directSHA, headSHA)
	}

	//new branch push from depth-1 clone (pull_request strategy)
	prDir := filepath.Join(tmpDir, "pr-work")
	if err := cloneWorkDir(ctx, repoURL, "main", prDir); err != nil {
		t.Fatalf("cloneWorkDir pr failed: %v", err)
	}
	branch := "promote/app-v1.0.3-1"
	runGitCmd(t, prDir, "checkout", "-b", branch)
	if err := os.WriteFile(filepath.Join(prDir, "values.yaml"), []byte("tag: v1.0.3\n"), 0644); err != nil {
		t.Fatalf("write pr update: %v", err)
	}
	prSHA, err := commitAndPush(ctx, prDir, branch, "chore: bump to v1.0.3", "DeployStackr", "bot@deploystac.kr", true)
	if err != nil {
		t.Fatalf("commitAndPush pr failed: %v", err)
	}
	branchSHA := strings.TrimSpace(runGitCmd(t, bareDir, "rev-parse", "refs/heads/"+branch))
	if branchSHA != prSHA {
		t.Fatalf("expected bare %s HEAD %s, got %s", branch, prSHA, branchSHA)
	}
}
