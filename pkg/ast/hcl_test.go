package ast

import (
	"strings"
	"testing"
)

func TestHCLTfvarsPreservesCommentsAndFormatting(t *testing.T) {
	orig := `# Top-level environment variables
// Second comment style
api_version = "v1.0.0" # inline comment

worker_count = 3
enabled      = true
`
	val, err := ExtractValue([]byte(orig), "prod.tfvars", "$.api_version")
	if err != nil {
		t.Fatalf("ExtractValue failed: %v", err)
	}
	if val != "v1.0.0" {
		t.Fatalf("expected v1.0.0, got %q", val)
	}

	mutated, err := MutateContent([]byte(orig), "prod.tfvars", "$.api_version", "v1.2.3")
	if err != nil {
		t.Fatalf("MutateContent failed: %v", err)
	}
	out := string(mutated)
	if !strings.Contains(out, `api_version = "v1.2.3" # inline comment`) {
		t.Errorf("expected inline comment preserved, got:\n%s", out)
	}
	if !strings.Contains(out, "# Top-level environment variables") || !strings.Contains(out, "// Second comment style") {
		t.Errorf("expected header comments preserved, got:\n%s", out)
	}
	if !strings.Contains(out, "worker_count = 3") || !strings.Contains(out, "enabled      = true") {
		t.Errorf("expected unrelated attributes preserved, got:\n%s", out)
	}

	//numeric attribute stays unquoted number literal
	mutNum, err := MutateContent(mutated, "prod.tfvars", "$.worker_count", "5")
	if err != nil {
		t.Fatalf("MutateContent number failed: %v", err)
	}
	if !strings.Contains(string(mutNum), "worker_count = 5") {
		t.Errorf("expected numeric literal 5, got:\n%s", string(mutNum))
	}
}

func TestHCLNestedObjectAndTupleMultiMatchFilter(t *testing.T) {
	tfvars := `services = {
  api = {
    tag     = "v1.0.0"
    enabled = true
  }
}

images = [
  {
    name    = "nousresearch/hermes-agent"
    new_tag = "v1.0.0"
  },
  {
    name    = "busybox"
    new_tag = "1.36"
  },
  {
    name    = "nousresearch/hermes-agent"
    new_tag = "v0.9.0"
  }
]
`
	val, err := ExtractValue([]byte(tfvars), "env.tfvars", "$.services.api.tag")
	if err != nil {
		t.Fatalf("ExtractValue nested object failed: %v", err)
	}
	if val != "v1.0.0" {
		t.Fatalf("expected v1.0.0, got %q", val)
	}
	mutObj, err := MutateContent([]byte(tfvars), "env.tfvars", "$.services.api.tag", "v2.0.0")
	if err != nil {
		t.Fatalf("MutateContent nested object failed: %v", err)
	}
	if !strings.Contains(string(mutObj), `tag     = "v2.0.0"`) {
		t.Errorf("expected nested object tag updated, got:\n%s", string(mutObj))
	}

	filterPath := "$.images[?@.name == 'nousresearch/hermes-agent'].new_tag"
	vals, err := ExtractValues([]byte(tfvars), "env.tfvars", filterPath)
	if err != nil {
		t.Fatalf("ExtractValues filter failed: %v", err)
	}
	if len(vals) != 2 || vals[0] != "v1.0.0" || vals[1] != "v0.9.0" {
		t.Fatalf("unexpected filter values: %+v", vals)
	}

	mutated, err := MutateContent([]byte(tfvars), "env.tfvars", filterPath, "v1.5.0")
	if err != nil {
		t.Fatalf("MutateContent filter failed: %v", err)
	}
	after, err := ExtractValues(mutated, "env.tfvars", filterPath)
	if err != nil {
		t.Fatalf("ExtractValues after mutate failed: %v", err)
	}
	if len(after) != 2 || after[0] != "v1.5.0" || after[1] != "v1.5.0" {
		t.Fatalf("expected both matches updated to v1.5.0, got %+v", after)
	}
	if !strings.Contains(string(mutated), `new_tag = "1.36"`) {
		t.Errorf("accidentally modified unrelated busybox new_tag:\n%s", string(mutated))
	}
}

func TestHCLTerraformBlocksAndWildcards(t *testing.T) {
	tf := `variable "api_tag" {
  type    = string
  default = "v1.0.0"
}

module "api" {
  source  = "git::https://github.com/org/mod.git"
  version = "1.2.0"
}

module "worker" {
  source  = "git::https://github.com/org/mod.git"
  version = "1.1.0"
}

resource "aws_lambda_function" "api" {
  function_name = "api"
  package_type  = "Image"
  image_uri     = "123456789012.dkr.ecr.us-east-1.amazonaws.com/api:v1.0.0"
}

locals {
  api_version = "v1.0.0"
}
`
	cases := []struct {
		path string
		want string
	}{
		{"$.variable.api_tag.default", "v1.0.0"},
		{"$.module.api.version", "1.2.0"},
		{"$.resource.aws_lambda_function.api.image_uri", "123456789012.dkr.ecr.us-east-1.amazonaws.com/api:v1.0.0"},
		{"$.locals.api_version", "v1.0.0"},
	}
	for _, tc := range cases {
		got, err := ExtractValue([]byte(tf), "main.tf", tc.path)
		if err != nil {
			t.Fatalf("ExtractValue(%q) failed: %v", tc.path, err)
		}
		if got != tc.want {
			t.Errorf("ExtractValue(%q) = %q, want %q", tc.path, got, tc.want)
		}
	}

	modVers, err := ExtractValues([]byte(tf), "main.tf", "$.module[*].version")
	if err != nil {
		t.Fatalf("ExtractValues module wildcard failed: %v", err)
	}
	if len(modVers) != 2 || modVers[0] != "1.2.0" || modVers[1] != "1.1.0" {
		t.Fatalf("unexpected module versions: %+v", modVers)
	}

	mutated, err := MutateContentFunc([]byte(tf), "main.tf", "$.module[*].version", func(old string) string {
		return "2.0.0"
	})
	if err != nil {
		t.Fatalf("MutateContentFunc module wildcard failed: %v", err)
	}
	after, err := ExtractValues(mutated, "main.tf", "$.module[*].version")
	if err != nil {
		t.Fatalf("ExtractValues after mutate failed: %v", err)
	}
	if len(after) != 2 || after[0] != "2.0.0" || after[1] != "2.0.0" {
		t.Fatalf("expected all modules updated to 2.0.0, got %+v", after)
	}
}

func TestHCLRepeatedUnlabeledBlocksAndInterpolationGuard(t *testing.T) {
	hclDoc := `job "app" {
  group "web" {
    container {
      name  = "api"
      image = "ghcr.io/org/api:v1.0.0"
    }
    container {
      name  = "sidecar"
      image = "docker.io/envoyproxy/envoy:v1.29.0"
    }
  }
}
`
	if got, err := ExtractValue([]byte(hclDoc), "nomad.hcl", "$.job.app.group.web.container[0].image"); err != nil || got != "ghcr.io/org/api:v1.0.0" {
		t.Fatalf("index block extract failed: got=%q err=%v", got, err)
	}

	allImgs, err := ExtractValues([]byte(hclDoc), "nomad.hcl", "$.job.app.group.web.container[*].image")
	if err != nil || len(allImgs) != 2 {
		t.Fatalf("wildcard block extract failed: got=%v err=%v", allImgs, err)
	}

	filterPath := "$.job.app.group.web.container[?@.name == 'api'].image"
	mutated, err := MutateContent([]byte(hclDoc), "nomad.hcl", filterPath, "ghcr.io/org/api:v1.4.0")
	if err != nil {
		t.Fatalf("filter block mutate failed: %v", err)
	}
	if !strings.Contains(string(mutated), `image = "ghcr.io/org/api:v1.4.0"`) {
		t.Errorf("expected api image updated, got:\n%s", string(mutated))
	}
	if !strings.Contains(string(mutated), `image = "docker.io/envoyproxy/envoy:v1.29.0"`) {
		t.Errorf("accidentally modified sidecar image:\n%s", string(mutated))
	}

	//interpolated expression must return a clear error
	interpTF := `resource "aws_lambda_function" "api" {
  image_uri = "${var.repo}:${var.tag}"
}
`
	if _, err := ExtractValue([]byte(interpTF), "main.tf", "$.resource.aws_lambda_function.api.image_uri"); err == nil {
		t.Fatalf("expected error for interpolated HCL expression")
	}
	if _, err := MutateContent([]byte(interpTF), "main.tf", "$.resource.aws_lambda_function.api.image_uri", "v2.0.0"); err == nil {
		t.Fatalf("expected error when mutating interpolated HCL expression")
	}
}
