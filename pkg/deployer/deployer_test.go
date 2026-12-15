package deployer

import (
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
