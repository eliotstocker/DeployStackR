package ast

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/hashicorp/hcl/v2/hclwrite"
	"github.com/zclconf/go-cty/cty"
)

type hclScalarMatch struct {
	body     *hclwrite.Body
	attrName string
	tokStart int
	tokEnd   int
	value    string
	isNumber bool
}

type hclObjectEntry struct {
	key      string
	valStart int
	valEnd   int
}

type hclTupleElem struct {
	start int
	end   int
}

// ExtractHCLValue reads the first scalar value at path from HCL content.
func ExtractHCLValue(content []byte, path string) (string, error) {
	vals, err := ExtractHCLValues(content, path)
	if err != nil {
		return "", err
	}
	return vals[0], nil
}

// ExtractHCLValues reads all matching scalar values at path from HCL content.
func ExtractHCLValues(content []byte, path string) ([]string, error) {
	_, matches, err := findHCLMatches(content, path)
	if err != nil {
		return nil, err
	}
	vals := make([]string, 0, len(matches))
	for _, m := range matches {
		vals = append(vals, m.value)
	}
	return vals, nil
}

// MutateHCL updates all matching scalar values at path in HCL, preserving comments and formatting.
func MutateHCL(content []byte, path string, newValue string) ([]byte, error) {
	return MutateHCLFunc(content, path, func(string) string {
		return newValue
	})
}

// MutateHCLFunc updates all matching scalar values at path in HCL using transform.
func MutateHCLFunc(content []byte, path string, transform func(oldVal string) string) ([]byte, error) {
	file, matches, err := findHCLMatches(content, path)
	if err != nil {
		return nil, err
	}

	type attrKey struct {
		body     *hclwrite.Body
		attrName string
	}
	var order []attrKey
	grouped := make(map[attrKey][]hclScalarMatch)
	for _, m := range matches {
		k := attrKey{body: m.body, attrName: m.attrName}
		if _, ok := grouped[k]; !ok {
			order = append(order, k)
		}
		grouped[k] = append(grouped[k], m)
	}

	for _, k := range order {
		attr := k.body.GetAttribute(k.attrName)
		if attr == nil {
			continue
		}
		orig := attr.Expr().BuildTokens(nil)
		updated := make(hclwrite.Tokens, len(orig))
		copy(updated, orig)

		group := grouped[k]
		sort.Slice(group, func(i, j int) bool {
			return group[i].tokStart > group[j].tokStart
		})

		seenSpans := make(map[string]bool, len(group))
		for _, m := range group {
			spanKey := fmt.Sprintf("%d:%d", m.tokStart, m.tokEnd)
			if seenSpans[spanKey] {
				continue
			}
			seenSpans[spanKey] = true

			newVal := transform(m.value)
			var rep hclwrite.Tokens
			if m.isNumber {
				if _, err := strconv.ParseFloat(newVal, 64); err == nil {
					rep = hclwrite.Tokens{{Type: hclsyntax.TokenNumberLit, Bytes: []byte(newVal)}}
				}
			}
			if rep == nil {
				rep = hclwrite.TokensForValue(cty.StringVal(newVal))
			}
			if m.tokStart < len(updated) && len(rep) > 0 {
				rep[0].SpacesBefore = updated[m.tokStart].SpacesBefore
			}

			next := make(hclwrite.Tokens, 0, len(updated)-(m.tokEnd-m.tokStart)+len(rep))
			next = append(next, updated[:m.tokStart]...)
			next = append(next, rep...)
			next = append(next, updated[m.tokEnd:]...)
			updated = next
		}

		k.body.SetAttributeRaw(k.attrName, updated)
	}

	return file.Bytes(), nil
}

func findHCLMatches(content []byte, path string) (*hclwrite.File, []hclScalarMatch, error) {
	file, diags := hclwrite.ParseConfig(content, "target.hcl", hcl.InitialPos)
	if diags.HasErrors() {
		return nil, nil, fmt.Errorf("parse hcl: %s", diags.Error())
	}

	segments, err := ParsePath(path)
	if err != nil {
		return nil, nil, err
	}

	matches, err := resolveHCLBody(file.Body(), segments)
	if err != nil {
		return nil, nil, fmt.Errorf("resolve path %s: %w", path, err)
	}
	if len(matches) < 1 {
		return nil, nil, fmt.Errorf("resolve path %s: no matching scalar found", path)
	}
	return file, matches, nil
}

func resolveHCLBody(body *hclwrite.Body, segments []PathSegment) ([]hclScalarMatch, error) {
	if body == nil {
		return nil, fmt.Errorf("nil hcl body")
	}
	if len(segments) < 1 {
		return nil, fmt.Errorf("target is a block, not a scalar literal")
	}

	seg := segments[0]
	rest := segments[1:]

	switch seg.Type {
	case SegmentField:
		var out []hclScalarMatch
		var lastErr error

		if attr := body.GetAttribute(seg.Field); attr != nil {
			toks := attr.Expr().BuildTokens(nil)
			matches, err := resolveHCLTokens(body, seg.Field, toks, 0, len(toks), rest)
			if err == nil && len(matches) > 0 {
				out = append(out, matches...)
			} else if err != nil {
				lastErr = err
			}
		}

		var matchingBlocks []*hclwrite.Block
		for _, blk := range body.Blocks() {
			if blk.Type() == seg.Field {
				matchingBlocks = append(matchingBlocks, blk)
			}
		}

		if len(matchingBlocks) > 0 {
			blkMatches, blkErr := resolveHCLBlocks(matchingBlocks, rest)
			if blkErr == nil && len(blkMatches) > 0 {
				out = append(out, blkMatches...)
			} else if blkErr != nil {
				lastErr = blkErr
			}
		}

		if len(out) > 0 {
			return out, nil
		}
		if lastErr != nil {
			return nil, lastErr
		}
		return nil, fmt.Errorf("key or block not found: %s", seg.Field)

	case SegmentWildcard:
		var out []hclScalarMatch
		attrs := body.Attributes()
		attrNames := make([]string, 0, len(attrs))
		for name := range attrs {
			attrNames = append(attrNames, name)
		}
		sort.Strings(attrNames)
		for _, name := range attrNames {
			toks := attrs[name].Expr().BuildTokens(nil)
			if matches, err := resolveHCLTokens(body, name, toks, 0, len(toks), rest); err == nil && len(matches) > 0 {
				out = append(out, matches...)
			}
		}

		for _, blk := range body.Blocks() {
			if len(blk.Labels()) == 0 {
				if matches, err := resolveHCLBody(blk.Body(), rest); err == nil && len(matches) > 0 {
					out = append(out, matches...)
				}
			} else if matches, err := resolveHCLLabeledBlock(blk, rest); err == nil && len(matches) > 0 {
				out = append(out, matches...)
			}
		}
		if len(out) > 0 {
			return out, nil
		}
		return nil, fmt.Errorf("wildcard matched no elements")

	default:
		return nil, fmt.Errorf("unsupported segment type at HCL body level")
	}
}

func resolveHCLBlocks(blocks []*hclwrite.Block, rest []PathSegment) ([]hclScalarMatch, error) {
	if len(rest) > 0 && rest[0].Type == SegmentIndex {
		idx := rest[0].Index
		if idx < 0 {
			idx = len(blocks) + idx
		}
		if idx < 0 || idx >= len(blocks) {
			return nil, fmt.Errorf("index out of bounds: %d (len=%d)", rest[0].Index, len(blocks))
		}
		return resolveHCLBody(blocks[idx].Body(), rest[1:])
	}

	if len(rest) > 0 && rest[0].Type == SegmentFilter {
		var out []hclScalarMatch
		var lastErr error
		for _, blk := range blocks {
			if matchHCLBlockFilter(blk, rest[0].Filter) {
				matches, err := resolveHCLBody(blk.Body(), rest[1:])
				if err == nil && len(matches) > 0 {
					out = append(out, matches...)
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
	}

	var out []hclScalarMatch
	var lastErr error
	for _, blk := range blocks {
		if len(blk.Labels()) == 0 {
			nextSegs := rest
			if len(rest) > 0 && rest[0].Type == SegmentWildcard {
				nextSegs = rest[1:]
			}
			matches, err := resolveHCLBody(blk.Body(), nextSegs)
			if err == nil && len(matches) > 0 {
				out = append(out, matches...)
			} else if err != nil {
				lastErr = err
			}
			continue
		}

		matches, err := resolveHCLLabeledBlock(blk, rest)
		if err == nil && len(matches) > 0 {
			out = append(out, matches...)
		} else if err != nil {
			lastErr = err
		}
	}
	if len(out) > 0 {
		return out, nil
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return nil, fmt.Errorf("no matching block found")
}

func resolveHCLLabeledBlock(blk *hclwrite.Block, rest []PathSegment) ([]hclScalarMatch, error) {
	labels := blk.Labels()
	if len(rest) < len(labels) {
		return nil, fmt.Errorf("missing block label for %s", blk.Type())
	}
	for i, lbl := range labels {
		seg := rest[i]
		if seg.Type == SegmentWildcard {
			continue
		}
		if seg.Type == SegmentField && seg.Field == lbl {
			continue
		}
		return nil, fmt.Errorf("block label %q did not match", lbl)
	}
	return resolveHCLBody(blk.Body(), rest[len(labels):])
}

func resolveHCLTokens(body *hclwrite.Body, attrName string, toks hclwrite.Tokens, start, end int, segments []PathSegment) ([]hclScalarMatch, error) {
	s, e := trimHCLTrivia(toks, start, end)
	if s >= e {
		return nil, fmt.Errorf("empty HCL expression")
	}

	if len(segments) < 1 {
		val, isNum, err := extractHCLScalarFromTokens(toks, s, e)
		if err != nil {
			return nil, err
		}
		return []hclScalarMatch{{
			body:     body,
			attrName: attrName,
			tokStart: s,
			tokEnd:   e,
			value:    val,
			isNumber: isNum,
		}}, nil
	}

	seg := segments[0]
	rest := segments[1:]

	if toks[s].Type == hclsyntax.TokenOBrace && toks[e-1].Type == hclsyntax.TokenCBrace {
		entries, err := parseHCLObjectEntries(toks, s+1, e-1)
		if err != nil {
			return nil, err
		}
		switch seg.Type {
		case SegmentField:
			for _, entry := range entries {
				if entry.key == seg.Field {
					return resolveHCLTokens(body, attrName, toks, entry.valStart, entry.valEnd, rest)
				}
			}
			return nil, fmt.Errorf("key not found: %s", seg.Field)
		case SegmentWildcard:
			var out []hclScalarMatch
			for _, entry := range entries {
				if matches, err := resolveHCLTokens(body, attrName, toks, entry.valStart, entry.valEnd, rest); err == nil && len(matches) > 0 {
					out = append(out, matches...)
				}
			}
			if len(out) > 0 {
				return out, nil
			}
			return nil, fmt.Errorf("wildcard matched no elements")
		default:
			return nil, fmt.Errorf("expected object key or wildcard")
		}
	}

	if toks[s].Type == hclsyntax.TokenOBrack && toks[e-1].Type == hclsyntax.TokenCBrack {
		elems := parseHCLTupleElements(toks, s+1, e-1)
		switch seg.Type {
		case SegmentIndex:
			idx := seg.Index
			if idx < 0 {
				idx = len(elems) + idx
			}
			if idx < 0 || idx >= len(elems) {
				return nil, fmt.Errorf("index out of bounds: %d (len=%d)", seg.Index, len(elems))
			}
			return resolveHCLTokens(body, attrName, toks, elems[idx].start, elems[idx].end, rest)

		case SegmentWildcard:
			var out []hclScalarMatch
			for _, el := range elems {
				if matches, err := resolveHCLTokens(body, attrName, toks, el.start, el.end, rest); err == nil && len(matches) > 0 {
					out = append(out, matches...)
				}
			}
			if len(out) > 0 {
				return out, nil
			}
			return nil, fmt.Errorf("wildcard matched no elements")

		case SegmentFilter:
			var out []hclScalarMatch
			var lastErr error
			for _, el := range elems {
				if matchHCLTokenFilter(toks, el.start, el.end, seg.Filter) {
					matches, err := resolveHCLTokens(body, attrName, toks, el.start, el.end, rest)
					if err == nil && len(matches) > 0 {
						out = append(out, matches...)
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

		default:
			return nil, fmt.Errorf("expected tuple index, wildcard, or filter")
		}
	}

	return nil, fmt.Errorf("expected object or list at %s", attrName)
}

func extractHCLScalarFromTokens(toks hclwrite.Tokens, start, end int) (string, bool, error) {
	s, e := trimHCLTrivia(toks, start, end)
	if s >= e {
		return "", false, fmt.Errorf("empty scalar expression")
	}

	for i := s; i < e; i++ {
		if toks[i].Type == hclsyntax.TokenTemplateInterp || toks[i].Type == hclsyntax.TokenTemplateControl {
			return "", false, fmt.Errorf("interpolated HCL expressions are not supported")
		}
	}

	if toks[s].Type == hclsyntax.TokenOQuote && toks[e-1].Type == hclsyntax.TokenCQuote {
		if e-s == 2 {
			return "", false, nil
		}
		if e-s == 3 && toks[s+1].Type == hclsyntax.TokenQuotedLit {
			raw := string(toks[s+1].Bytes)
			if unquoted, err := strconv.Unquote(`"` + raw + `"`); err == nil {
				return unquoted, false, nil
			}
			return raw, false, nil
		}
		return "", false, fmt.Errorf("target string contains unsupported template parts")
	}

	if e-s == 1 {
		tok := toks[s]
		if tok.Type == hclsyntax.TokenNumberLit {
			return string(tok.Bytes), true, nil
		}
		if tok.Type == hclsyntax.TokenIdent {
			val := string(tok.Bytes)
			if val == "true" || val == "false" {
				return val, false, nil
			}
		}
	}

	return "", false, fmt.Errorf("target is not a scalar literal")
}

func trimHCLTrivia(toks hclwrite.Tokens, start, end int) (int, int) {
	s := start
	e := end
	for s < e && isHCLTrivia(toks[s].Type) {
		s++
	}
	for e > s && isHCLTrivia(toks[e-1].Type) {
		e--
	}
	return s, e
}

func isHCLTrivia(t hclsyntax.TokenType) bool {
	return t == hclsyntax.TokenNewline || t == hclsyntax.TokenComment
}

func stepHCLDepth(t hclsyntax.TokenType, depth int) int {
	switch t {
	case hclsyntax.TokenOBrace, hclsyntax.TokenOBrack, hclsyntax.TokenOParen, hclsyntax.TokenTemplateInterp, hclsyntax.TokenTemplateControl:
		return depth + 1
	case hclsyntax.TokenCBrace, hclsyntax.TokenCBrack, hclsyntax.TokenCParen, hclsyntax.TokenTemplateSeqEnd:
		if depth > 0 {
			return depth - 1
		}
	}
	return depth
}

func parseHCLObjectEntries(toks hclwrite.Tokens, start, end int) ([]hclObjectEntry, error) {
	var entries []hclObjectEntry
	i := start

	for i < end {
		for i < end && (isHCLTrivia(toks[i].Type) || toks[i].Type == hclsyntax.TokenComma) {
			i++
		}
		if i >= end {
			break
		}

		var key string
		switch {
		case toks[i].Type == hclsyntax.TokenIdent:
			key = string(toks[i].Bytes)
			i++
		case toks[i].Type == hclsyntax.TokenOQuote:
			keyEnd := i + 1
			for keyEnd < end && toks[keyEnd].Type != hclsyntax.TokenCQuote {
				keyEnd++
			}
			if keyEnd >= end {
				return nil, fmt.Errorf("unterminated quoted object key")
			}
			var kb strings.Builder
			for k := i + 1; k < keyEnd; k++ {
				kb.Write(toks[k].Bytes)
			}
			key = kb.String()
			i = keyEnd + 1
		default:
			return nil, fmt.Errorf("unexpected token in HCL object key")
		}

		for i < end && isHCLTrivia(toks[i].Type) {
			i++
		}
		if i >= end || (toks[i].Type != hclsyntax.TokenEqual && toks[i].Type != hclsyntax.TokenColon) {
			return nil, fmt.Errorf("expected '=' or ':' after HCL object key %q", key)
		}
		i++

		for i < end && isHCLTrivia(toks[i].Type) {
			i++
		}
		valStart := i
		depth := 0
		for i < end {
			t := toks[i].Type
			if depth == 0 && (t == hclsyntax.TokenComma || t == hclsyntax.TokenNewline) {
				break
			}
			depth = stepHCLDepth(t, depth)
			i++
		}
		valEnd := i
		_, trimmedEnd := trimHCLTrivia(toks, valStart, valEnd)
		entries = append(entries, hclObjectEntry{
			key:      key,
			valStart: valStart,
			valEnd:   trimmedEnd,
		})
	}

	return entries, nil
}

func parseHCLTupleElements(toks hclwrite.Tokens, start, end int) []hclTupleElem {
	var elems []hclTupleElem
	i := start
	for i < end {
		for i < end && (isHCLTrivia(toks[i].Type) || toks[i].Type == hclsyntax.TokenComma) {
			i++
		}
		if i >= end {
			break
		}
		elemStart := i
		depth := 0
		for i < end {
			t := toks[i].Type
			if depth == 0 && t == hclsyntax.TokenComma {
				break
			}
			depth = stepHCLDepth(t, depth)
			i++
		}
		s, e := trimHCLTrivia(toks, elemStart, i)
		if s < e {
			elems = append(elems, hclTupleElem{start: s, end: e})
		}
	}
	return elems
}

func matchHCLBlockFilter(blk *hclwrite.Block, expr *FilterExpr) bool {
	if blk == nil || expr == nil || len(expr.Predicates) < 1 {
		return false
	}
	for _, pred := range expr.Predicates {
		val, exists := extractHCLBodySubpath(blk.Body(), pred.SubPath)
		matched := evalHCLPredicate(val, exists, pred)
		if expr.IsOr && matched {
			return true
		}
		if !expr.IsOr && !matched {
			return false
		}
	}
	return !expr.IsOr
}

func matchHCLTokenFilter(toks hclwrite.Tokens, start, end int, expr *FilterExpr) bool {
	if expr == nil || len(expr.Predicates) < 1 {
		return false
	}
	for _, pred := range expr.Predicates {
		val, exists := extractHCLTokensSubpath(toks, start, end, pred.SubPath)
		matched := evalHCLPredicate(val, exists, pred)
		if expr.IsOr && matched {
			return true
		}
		if !expr.IsOr && !matched {
			return false
		}
	}
	return !expr.IsOr
}

func extractHCLBodySubpath(body *hclwrite.Body, subpath []string) (string, bool) {
	if body == nil || len(subpath) < 1 {
		return "", false
	}
	if attr := body.GetAttribute(subpath[0]); attr != nil {
		toks := attr.Expr().BuildTokens(nil)
		return extractHCLTokensSubpath(toks, 0, len(toks), subpath[1:])
	}
	for _, blk := range body.Blocks() {
		if blk.Type() == subpath[0] && len(blk.Labels()) == 0 {
			if len(subpath) == 1 {
				return "", true
			}
			return extractHCLBodySubpath(blk.Body(), subpath[1:])
		}
	}
	return "", false
}

func extractHCLTokensSubpath(toks hclwrite.Tokens, start, end int, subpath []string) (string, bool) {
	s, e := trimHCLTrivia(toks, start, end)
	if s >= e {
		return "", false
	}
	if len(subpath) < 1 {
		val, _, err := extractHCLScalarFromTokens(toks, s, e)
		if err != nil {
			return "", true
		}
		return val, true
	}
	if toks[s].Type != hclsyntax.TokenOBrace || toks[e-1].Type != hclsyntax.TokenCBrace {
		return "", false
	}
	entries, err := parseHCLObjectEntries(toks, s+1, e-1)
	if err != nil {
		return "", false
	}
	for _, entry := range entries {
		if entry.key == subpath[0] {
			return extractHCLTokensSubpath(toks, entry.valStart, entry.valEnd, subpath[1:])
		}
	}
	return "", false
}

func evalHCLPredicate(val string, exists bool, pred FilterPredicate) bool {
	if pred.Op == OpExists {
		if pred.Negated {
			return !exists || val == "" || val == "null" || val == "false"
		}
		return exists && val != "" && val != "null" && val != "false"
	}
	if !exists {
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
		if err1 == nil && err2 == nil {
			return num1 < num2
		}
		return val < pred.Value
	case OpLessEqual:
		num1, err1 := strconv.ParseFloat(val, 64)
		num2, err2 := strconv.ParseFloat(pred.Value, 64)
		if err1 == nil && err2 == nil {
			return num1 <= num2
		}
		return val <= pred.Value
	case OpGreater:
		num1, err1 := strconv.ParseFloat(val, 64)
		num2, err2 := strconv.ParseFloat(pred.Value, 64)
		if err1 == nil && err2 == nil {
			return num1 > num2
		}
		return val > pred.Value
	case OpGreaterEqual:
		num1, err1 := strconv.ParseFloat(val, 64)
		num2, err2 := strconv.ParseFloat(pred.Value, 64)
		if err1 == nil && err2 == nil {
			return num1 >= num2
		}
		return val >= pred.Value
	default:
		return val == pred.Value
	}
}
