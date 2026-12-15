package ast

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strconv"
	"unicode"
)

// ExtractJSONValue reads the first scalar value at the specified path from JSON content.
func ExtractJSONValue(content []byte, path string) (string, error) {
	vals, err := ExtractJSONValues(content, path)
	if err != nil {
		return "", err
	}
	return vals[0], nil
}

// ExtractJSONValues reads all matching scalar values at the specified path from JSON content.
func ExtractJSONValues(content []byte, path string) ([]string, error) {
	segments, err := ParsePath(path)
	if err != nil {
		return nil, err
	}

	paths, err := resolveAllJSONSegments(content, segments)
	if err != nil {
		return nil, err
	}

	vals := make([]string, 0, len(paths))
	for _, p := range paths {
		_, _, val, err := locateJSONScalar(content, p)
		if err != nil {
			return nil, err
		}
		vals = append(vals, val)
	}
	return vals, nil
}

// MutateJSON updates all matching scalar values at the specified path while preserving original formatting.
func MutateJSON(content []byte, path string, newValue string) ([]byte, error) {
	return MutateJSONFunc(content, path, func(string) string {
		return newValue
	})
}

// MutateJSONFunc updates all matching scalar values at path using transform while preserving original formatting.
func MutateJSONFunc(content []byte, path string, transform func(oldVal string) string) ([]byte, error) {
	segments, err := ParsePath(path)
	if err != nil {
		return nil, err
	}

	paths, err := resolveAllJSONSegments(content, segments)
	if err != nil {
		return nil, err
	}

	type jsonReplacement struct {
		start  int
		end    int
		oldVal string
	}

	replacements := make([]jsonReplacement, 0, len(paths))
	seenSpans := make(map[string]bool, len(paths))
	for _, p := range paths {
		start, end, oldVal, err := locateJSONScalar(content, p)
		if err != nil {
			return nil, err
		}
		key := fmt.Sprintf("%d:%d", start, end)
		if seenSpans[key] {
			continue
		}
		seenSpans[key] = true
		replacements = append(replacements, jsonReplacement{start: start, end: end, oldVal: oldVal})
	}

	//apply replacements from back to front so earlier byte offsets remain valid
	sort.Slice(replacements, func(i, j int) bool {
		return replacements[i].start > replacements[j].start
	})

	working := make([]byte, len(content))
	copy(working, content)

	for _, r := range replacements {
		encodedVal, err := json.Marshal(transform(r.oldVal))
		if err != nil {
			return nil, fmt.Errorf("marshal new value: %w", err)
		}
		var next bytes.Buffer
		next.Grow(len(working) - (r.end - r.start) + len(encodedVal))
		next.Write(working[:r.start])
		next.Write(encodedVal)
		next.Write(working[r.end:])
		working = next.Bytes()
	}

	return working, nil
}

// locateJSONScalar finds the start and end byte offsets of the scalar value at path.
func locateJSONScalar(content []byte, targetSegments []PathSegment) (int, int, string, error) {
	dec := json.NewDecoder(bytes.NewReader(content))

	// Stack to track current traversal depth: each level is either an object (with current key) or array (with current index)
	type scope struct {
		isMap bool
		key   string
		index int
	}

	var stack []scope

	getCurrentSegments := func() []PathSegment {
		var segs []PathSegment
		for _, s := range stack {
			if s.isMap {
				if s.key != "" {
					segs = append(segs, PathSegment{Type: SegmentField, Field: s.key})
				}
			} else {
				segs = append(segs, PathSegment{Type: SegmentIndex, Index: s.index})
			}
		}
		return segs
	}

	matchesTarget := func(current []PathSegment) bool {
		if len(current) != len(targetSegments) {
			return false
		}
		for i := range current {
			if current[i].Type != targetSegments[i].Type {
				return false
			}
			if current[i].Type == SegmentField && current[i].Field != targetSegments[i].Field {
				return false
			}
			if current[i].Type == SegmentIndex && current[i].Index != targetSegments[i].Index {
				return false
			}
		}
		return true
	}

	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return 0, 0, "", fmt.Errorf("json parse error: %w", err)
		}

		offset := int(dec.InputOffset())

		switch t := tok.(type) {
		case json.Delim:
			switch t {
			case '{':
				stack = append(stack, scope{isMap: true})
			case '}':
				if len(stack) > 0 {
					stack = stack[:len(stack)-1]
					if len(stack) > 0 {
						if stack[len(stack)-1].isMap {
							stack[len(stack)-1].key = ""
						} else {
							stack[len(stack)-1].index++
						}
					}
				}
			case '[':
				stack = append(stack, scope{isMap: false, index: 0})
			case ']':
				if len(stack) > 0 {
					stack = stack[:len(stack)-1]
					if len(stack) > 0 {
						if stack[len(stack)-1].isMap {
							stack[len(stack)-1].key = ""
						} else {
							stack[len(stack)-1].index++
						}
					}
				}
			}

		case string:
			if len(stack) > 0 && stack[len(stack)-1].isMap && stack[len(stack)-1].key == "" {
				// This string is a map key
				stack[len(stack)-1].key = t
				continue
			}

			// This is a string value
			currentSegs := getCurrentSegments()
			if matchesTarget(currentSegs) {
				start, end := findStringBounds(content, offset)
				return start, end, t, nil
			}

			// Clean up after consuming value
			if len(stack) > 0 {
				if stack[len(stack)-1].isMap {
					stack[len(stack)-1].key = ""
				} else {
					stack[len(stack)-1].index++
				}
			}

		default:
			// Number, bool, or null
			currentSegs := getCurrentSegments()
			valStr := fmt.Sprintf("%v", t)
			if t == nil {
				valStr = "null"
			}
			if matchesTarget(currentSegs) {
				start, end := findLiteralBounds(content, offset)
				return start, end, valStr, nil
			}

			if len(stack) > 0 {
				if stack[len(stack)-1].isMap {
					stack[len(stack)-1].key = ""
				} else {
					stack[len(stack)-1].index++
				}
			}
		}
	}

	return 0, 0, "", fmt.Errorf("path not found")
}

func findStringBounds(content []byte, endOffset int) (int, int) {
	// endOffset is right after the closing quote or following whitespace
	idx := endOffset - 1
	for idx >= 0 && unicode.IsSpace(rune(content[idx])) {
		idx--
	}
	end := idx + 1 // includes closing quote

	// Scan backwards to find matching opening quote
	idx--
	for idx >= 0 {
		if content[idx] == '"' {
			// check if escaped
			escapes := 0
			for e := idx - 1; e >= 0 && content[e] == '\\'; e-- {
				escapes++
			}
			if escapes%2 == 0 {
				return idx, end
			}
		}
		idx--
	}
	return 0, endOffset
}

func findLiteralBounds(content []byte, endOffset int) (int, int) {
	idx := endOffset - 1
	for idx >= 0 && unicode.IsSpace(rune(content[idx])) {
		idx--
	}
	end := idx + 1

	start := idx
	for start >= 0 {
		c := content[start]
		if unicode.IsSpace(rune(c)) || c == ':' || c == ',' || c == '[' || c == '{' {
			start++
			break
		}
		start--
	}
	if start < 0 {
		start = 0
	}
	return start, end
}

func resolveAllJSONSegments(content []byte, segments []PathSegment) ([][]PathSegment, error) {
	hasSpecial := false
	for _, s := range segments {
		if s.Type == SegmentFilter || (s.Type == SegmentIndex && s.Index < 0) || s.Type == SegmentWildcard {
			hasSpecial = true
			break
		}
	}
	if !hasSpecial {
		return [][]PathSegment{segments}, nil
	}

	var root any
	if err := json.Unmarshal(content, &root); err != nil {
		return nil, fmt.Errorf("json parse for path resolution: %w", err)
	}

	return expandJSONSegments(root, segments, nil)
}

func expandJSONSegments(curr any, segments []PathSegment, prefix []PathSegment) ([][]PathSegment, error) {
	if len(segments) < 1 {
		out := make([]PathSegment, len(prefix))
		copy(out, prefix)
		return [][]PathSegment{out}, nil
	}

	seg := segments[0]
	rest := segments[1:]

	appendSeg := func(s PathSegment) []PathSegment {
		next := make([]PathSegment, len(prefix)+1)
		copy(next, prefix)
		next[len(prefix)] = s
		return next
	}

	switch seg.Type {
	case SegmentField:
		m, ok := curr.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("expected object at %s", seg.Field)
		}
		val, exists := m[seg.Field]
		if !exists {
			return nil, fmt.Errorf("key not found: %s", seg.Field)
		}
		return expandJSONSegments(val, rest, appendSeg(seg))

	case SegmentIndex:
		arr, ok := curr.([]any)
		if !ok {
			return nil, fmt.Errorf("expected array at index %d", seg.Index)
		}
		idx := seg.Index
		if idx < 0 {
			idx = len(arr) + idx
		}
		if idx < 0 || idx >= len(arr) {
			return nil, fmt.Errorf("index out of bounds: %d (len=%d)", seg.Index, len(arr))
		}
		return expandJSONSegments(arr[idx], rest, appendSeg(PathSegment{Type: SegmentIndex, Index: idx}))

	case SegmentFilter:
		arr, ok := curr.([]any)
		if !ok {
			return nil, fmt.Errorf("expected array for filter expression")
		}
		var all [][]PathSegment
		var lastErr error
		for aIdx, item := range arr {
			if matchJSONFilter(item, seg.Filter) {
				paths, err := expandJSONSegments(item, rest, appendSeg(PathSegment{Type: SegmentIndex, Index: aIdx}))
				if err == nil && len(paths) > 0 {
					all = append(all, paths...)
				} else if err != nil {
					lastErr = err
				}
			}
		}
		if len(all) > 0 {
			return all, nil
		}
		if lastErr != nil {
			return nil, lastErr
		}
		return nil, fmt.Errorf("no item matching filter expression")

	case SegmentWildcard:
		var all [][]PathSegment
		if arr, ok := curr.([]any); ok && len(arr) > 0 {
			for aIdx, item := range arr {
				if paths, err := expandJSONSegments(item, rest, appendSeg(PathSegment{Type: SegmentIndex, Index: aIdx})); err == nil && len(paths) > 0 {
					all = append(all, paths...)
				}
			}
		} else if m, ok := curr.(map[string]any); ok && len(m) > 0 {
			keys := make([]string, 0, len(m))
			for k := range m {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				if paths, err := expandJSONSegments(m[k], rest, appendSeg(PathSegment{Type: SegmentField, Field: k})); err == nil && len(paths) > 0 {
					all = append(all, paths...)
				}
			}
		} else {
			return nil, fmt.Errorf("wildcard target empty")
		}
		if len(all) > 0 {
			return all, nil
		}
		return nil, fmt.Errorf("wildcard matched no elements")
	}

	return nil, fmt.Errorf("unsupported segment type")
}

func matchJSONFilter(item any, expr *FilterExpr) bool {
	if(item == nil || expr == nil || len(expr.Predicates) < 1) {
		return false
	}
	for _, pred := range expr.Predicates {
		matched := evalJSONPredicate(item, pred)
		if(expr.IsOr && matched) {
			return true
		}
		if(!expr.IsOr && !matched) {
			return false
		}
	}
	return !expr.IsOr
}

func evalJSONPredicate(item any, pred FilterPredicate) bool {
	val, exists := extractJSONSubpathValue(item, pred.SubPath)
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

func extractJSONSubpathValue(item any, subpath []string) (string, bool) {
	curr := item
	for _, p := range subpath {
		m, ok := curr.(map[string]any)
		if(!ok) {
			return "", false
		}
		val, exists := m[p]
		if(!exists) {
			return "", false
		}
		curr = val
	}
	if curr == nil {
		return "null", true
	}
	return fmt.Sprintf("%v", curr), true
}
