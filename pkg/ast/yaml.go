package ast

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// ExtractYAMLValue reads the first scalar value at the specified path from YAML content.
func ExtractYAMLValue(content []byte, path string) (string, error) {
	vals, err := ExtractYAMLValues(content, path)
	if err != nil {
		return "", err
	}
	return vals[0], nil
}

// ExtractYAMLValues reads all matching scalar values at the specified path from YAML content.
func ExtractYAMLValues(content []byte, path string) ([]string, error) {
	nodes, err := findYAMLNodes(content, path)
	if err != nil {
		return nil, err
	}
	vals := make([]string, 0, len(nodes))
	for _, n := range nodes {
		if n.Kind != yaml.ScalarNode {
			return nil, fmt.Errorf("target at %s is not a scalar node (kind=%d)", path, n.Kind)
		}
		vals = append(vals, n.Value)
	}
	return vals, nil
}

// MutateYAML updates all matching scalar values at the specified path, preserving comments and formatting.
func MutateYAML(content []byte, path string, newValue string) ([]byte, error) {
	return MutateYAMLFunc(content, path, func(string) string {
		return newValue
	})
}

// MutateYAMLFunc updates all matching scalar values at path using transform, preserving comments and formatting.
func MutateYAMLFunc(content []byte, path string, transform func(oldVal string) string) ([]byte, error) {
	docs, err := decodeYAMLDocs(content)
	if err != nil {
		return nil, err
	}

	segments, err := ParsePath(path)
	if err != nil {
		return nil, err
	}

	var targetNodes []*yaml.Node
	var lastErr error
	for _, doc := range docs {
		nodes, err := resolveNodes(doc, segments)
		if err == nil && len(nodes) > 0 {
			targetNodes = append(targetNodes, nodes...)
		} else if err != nil {
			lastErr = err
		}
	}

	if len(targetNodes) < 1 {
		return nil, fmt.Errorf("resolve path %s: %w", path, lastErr)
	}

	for _, targetNode := range targetNodes {
		if targetNode.Kind != yaml.ScalarNode {
			return nil, fmt.Errorf("target at %s is not a scalar node (kind=%d)", path, targetNode.Kind)
		}
	}

	//in-place mutate scalar values while preserving styles and comments
	for _, targetNode := range targetNodes {
		targetNode.Value = transform(targetNode.Value)
	}

	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	indent := detectYAMLIndent(content)
	enc.SetIndent(indent)

	for _, doc := range docs {
		if err := enc.Encode(doc); err != nil {
			return nil, fmt.Errorf("encode modified yaml: %w", err)
		}
	}
	_ = enc.Close()

	return buf.Bytes(), nil
}

func decodeYAMLDocs(content []byte) ([]*yaml.Node, error) {
	dec := yaml.NewDecoder(bytes.NewReader(content))
	var docs []*yaml.Node
	for {
		var doc yaml.Node
		if err := dec.Decode(&doc); err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return nil, fmt.Errorf("parse yaml: %w", err)
		}
		docs = append(docs, &doc)
	}
	if len(docs) == 0 {
		return nil, fmt.Errorf("empty yaml document")
	}
	return docs, nil
}

func findYAMLNodes(content []byte, path string) ([]*yaml.Node, error) {
	docs, err := decodeYAMLDocs(content)
	if err != nil {
		return nil, err
	}

	segments, err := ParsePath(path)
	if err != nil {
		return nil, err
	}

	var all []*yaml.Node
	var lastErr error
	for _, doc := range docs {
		nodes, err := resolveNodes(doc, segments)
		if err == nil && len(nodes) > 0 {
			all = append(all, nodes...)
		} else if err != nil {
			lastErr = err
		}
	}

	if len(all) < 1 {
		return nil, fmt.Errorf("resolve path %s: %w", path, lastErr)
	}
	return all, nil
}

func resolveNodes(current *yaml.Node, segments []PathSegment) ([]*yaml.Node, error) {
	if current.Kind == yaml.DocumentNode {
		if len(current.Content) == 0 {
			return nil, fmt.Errorf("empty yaml document")
		}
		return resolveNodes(current.Content[0], segments)
	}

	if len(segments) == 0 {
		return []*yaml.Node{current}, nil
	}

	seg := segments[0]
	rest := segments[1:]

	switch seg.Type {
	case SegmentField:
		if current.Kind != yaml.MappingNode {
			return nil, fmt.Errorf("expected mapping node, got kind %d for key %s", current.Kind, seg.Field)
		}
		for i := 0; i < len(current.Content); i += 2 {
			keyNode := current.Content[i]
			valNode := current.Content[i+1]
			if keyNode.Value == seg.Field {
				return resolveNodes(valNode, rest)
			}
		}
		return nil, fmt.Errorf("key not found: %s", seg.Field)

	case SegmentIndex:
		if current.Kind != yaml.SequenceNode {
			return nil, fmt.Errorf("expected sequence node, got kind %d for index %d", current.Kind, seg.Index)
		}
		idx := seg.Index
		if idx < 0 {
			idx = len(current.Content) + idx
		}
		if idx < 0 || idx >= len(current.Content) {
			return nil, fmt.Errorf("index out of bounds: %d (len=%d)", seg.Index, len(current.Content))
		}
		return resolveNodes(current.Content[idx], rest)

	case SegmentFilter:
		if current.Kind != yaml.SequenceNode {
			return nil, fmt.Errorf("expected sequence node for filter, got kind %d", current.Kind)
		}
		var out []*yaml.Node
		var lastErr error
		for _, item := range current.Content {
			if matchYAMLFilter(item, seg.Filter) {
				nodes, err := resolveNodes(item, rest)
				if err == nil && len(nodes) > 0 {
					out = append(out, nodes...)
				} else if err != nil {
					lastErr = err
				}
			}
		}
		if len(out) > 0 {
			return out, nil
		}
		if lastErr != nil {
			return nil, lastErr
		}
		return nil, fmt.Errorf("no item matching filter expression")

	case SegmentWildcard:
		var out []*yaml.Node
		if current.Kind == yaml.SequenceNode {
			for _, item := range current.Content {
				if nodes, err := resolveNodes(item, rest); err == nil && len(nodes) > 0 {
					out = append(out, nodes...)
				}
			}
		} else if current.Kind == yaml.MappingNode {
			for i := 1; i < len(current.Content); i += 2 {
				if nodes, err := resolveNodes(current.Content[i], rest); err == nil && len(nodes) > 0 {
					out = append(out, nodes...)
				}
			}
		}
		if len(out) > 0 {
			return out, nil
		}
		return nil, fmt.Errorf("wildcard matched no elements")
	}

	return nil, fmt.Errorf("unsupported segment type")
}

func matchYAMLFilter(node *yaml.Node, expr *FilterExpr) bool {
	if(node == nil || expr == nil || len(expr.Predicates) < 1) {
		return false
	}

	for _, pred := range expr.Predicates {
		matched := evalYAMLPredicate(node, pred)
		if(expr.IsOr && matched) {
			return true
		}
		if(!expr.IsOr && !matched) {
			return false
		}
	}
	return !expr.IsOr
}

func evalYAMLPredicate(node *yaml.Node, pred FilterPredicate) bool {
	val, exists := extractYAMLSubpathValue(node, pred.SubPath)
	if(pred.Op == OpExists) {
		if(pred.Negated) {
			return !exists || val == "" || val == "null" || val == "false"
		}
		return exists && val != "" && val != "null" && val != "false"
	}
	if(!exists) {
		return false
	}

	switch pred.Op {
	case OpEqual:
		return val == pred.Value
	case OpNotEqual:
		return val != pred.Value
	case OpLess:
		num1, err1 := strconv.ParseFloat(val, 64)
		num2, err2 := strconv.ParseFloat(pred.Value, 64)
		if(err1 == nil && err2 == nil) {
			return num1 < num2
		}
		return val < pred.Value
	case OpLessEqual:
		num1, err1 := strconv.ParseFloat(val, 64)
		num2, err2 := strconv.ParseFloat(pred.Value, 64)
		if(err1 == nil && err2 == nil) {
			return num1 <= num2
		}
		return val <= pred.Value
	case OpGreater:
		num1, err1 := strconv.ParseFloat(val, 64)
		num2, err2 := strconv.ParseFloat(pred.Value, 64)
		if(err1 == nil && err2 == nil) {
			return num1 > num2
		}
		return val > pred.Value
	case OpGreaterEqual:
		num1, err1 := strconv.ParseFloat(val, 64)
		num2, err2 := strconv.ParseFloat(pred.Value, 64)
		if(err1 == nil && err2 == nil) {
			return num1 >= num2
		}
		return val >= pred.Value
	default:
		return val == pred.Value
	}
}

func extractYAMLSubpathValue(node *yaml.Node, subpath []string) (string, bool) {
	if(node == nil) {
		return "", false
	}
	curr := node
	for _, p := range subpath {
		if(curr.Kind != yaml.MappingNode) {
			return "", false
		}
		found := false
		for i := 0; i < len(curr.Content); i += 2 {
			if(curr.Content[i].Value == p) {
				curr = curr.Content[i+1]
				found = true
				break
			}
		}
		if(!found) {
			return "", false
		}
	}
	if(curr.Kind == yaml.ScalarNode) {
		return curr.Value, true
	}
	return "", true
}

// detectYAMLIndent determines whether 2, 4 or custom spaces are primarily used.
func detectYAMLIndent(content []byte) int {
	lines := strings.Split(string(content), "\n")
	for _, line := range lines {
		if strings.HasPrefix(line, "    ") && !strings.HasPrefix(line, "     ") {
			return 4
		}
		if strings.HasPrefix(line, "  ") && !strings.HasPrefix(line, "   ") {
			return 2
		}
	}
	return 2
}
