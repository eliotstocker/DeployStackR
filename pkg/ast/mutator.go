package ast

import (
	"path/filepath"
	"strings"
)

// ExtractValue inspects YAML or JSON content and extracts the scalar at path.
func ExtractValue(content []byte, filename, path string) (string, error) {
	ext := strings.ToLower(filepath.Ext(filename))
	if ext == ".json" {
		return ExtractJSONValue(content, path)
	}
	if ext == ".yaml" || ext == ".yml" {
		return ExtractYAMLValue(content, path)
	}

	trimmed := strings.TrimSpace(string(content))
	if strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[") {
		return ExtractJSONValue(content, path)
	}
	return ExtractYAMLValue(content, path)
}

// ExtractValues inspects YAML or JSON content and extracts all matching scalars at path.
func ExtractValues(content []byte, filename, path string) ([]string, error) {
	ext := strings.ToLower(filepath.Ext(filename))
	if ext == ".json" {
		return ExtractJSONValues(content, path)
	}
	if ext == ".yaml" || ext == ".yml" {
		return ExtractYAMLValues(content, path)
	}

	trimmed := strings.TrimSpace(string(content))
	if strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[") {
		return ExtractJSONValues(content, path)
	}
	return ExtractYAMLValues(content, path)
}

// MutateContent modifies the scalar(s) at path in YAML or JSON, preserving formatting and comments.
func MutateContent(content []byte, filename, path, newValue string) ([]byte, error) {
	return MutateContentFunc(content, filename, path, func(string) string {
		return newValue
	})
}

// MutateContentFunc modifies all matching scalars at path in YAML or JSON using transform.
func MutateContentFunc(content []byte, filename, path string, transform func(oldVal string) string) ([]byte, error) {
	ext := strings.ToLower(filepath.Ext(filename))
	if ext == ".json" {
		return MutateJSONFunc(content, path, transform)
	}
	if ext == ".yaml" || ext == ".yml" {
		return MutateYAMLFunc(content, path, transform)
	}

	trimmed := strings.TrimSpace(string(content))
	if strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[") {
		return MutateJSONFunc(content, path, transform)
	}
	return MutateYAMLFunc(content, path, transform)
}
