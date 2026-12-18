package plugin

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

const ManifestAPIVersion = "deploystackr.plugin/v1"

var pluginIDRegex = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

// AllowedUISlots enumerates every supported declarative UI extension slot.
var AllowedUISlots = map[string]bool{
	"overview.stats.card":    true,
	"overview.table.column":  true,
	"service.header.action":  true,
	"service.meta.pill":      true,
	"service.section":        true,
	"environment.card.badge": true,
	"environment.card.menu":  true,
	"releases.table.column":  true,
	"releases.row.menu":      true,
	"releases.row.drawer":    true,
	"diff.panel":             true,
}

var allowedHookEvents = map[string]bool{
	HookServiceIndexed: true,
	HookVersionsLoaded: true,
	HookDiffComputed:   true,
}

const (
	HookServiceIndexed = "service.indexed"
	HookVersionsLoaded = "versions.loaded"
	HookDiffComputed   = "diff.computed"
)

type Manifest struct {
	APIVersion     string         `json:"api_version" yaml:"api_version"`
	ID             string         `json:"id" yaml:"id"`
	Name           string         `json:"name" yaml:"name"`
	Version        string         `json:"version" yaml:"version"`
	Description    string         `json:"description,omitempty" yaml:"description,omitempty"`
	MinHostVersion string         `json:"min_host_version,omitempty" yaml:"min_host_version,omitempty"`
	DependsOn      []string       `json:"depends_on,omitempty" yaml:"depends_on,omitempty"`
	Capabilities   CapabilitySpec `json:"capabilities,omitempty" yaml:"capabilities,omitempty"`
	Limits         ResourceLimits `json:"limits,omitempty" yaml:"limits,omitempty"`
	Hooks          []HookSpec     `json:"hooks,omitempty" yaml:"hooks,omitempty"`
	Actions        []ActionSpec   `json:"actions,omitempty" yaml:"actions,omitempty"`
	UI             *UISpec        `json:"ui,omitempty" yaml:"ui,omitempty"`
}

type CapabilitySpec struct {
	GitRead      *GitReadCap      `json:"git_read,omitempty" yaml:"git_read,omitempty"`
	UpstreamRead *UpstreamReadCap `json:"upstream_read,omitempty" yaml:"upstream_read,omitempty"`
	HTTPEgress   *HTTPEgressCap   `json:"http_egress,omitempty" yaml:"http_egress,omitempty"`
	MCPTools     bool             `json:"mcp_tools,omitempty" yaml:"mcp_tools,omitempty"`
}

type GitReadCap struct {
	Repos        []string `json:"repos,omitempty" yaml:"repos,omitempty"` // "context", "gitops"
	MaxFileBytes int      `json:"max_file_bytes,omitempty" yaml:"max_file_bytes,omitempty"`
}

type UpstreamReadCap struct {
	OCIMetadata bool `json:"oci_metadata,omitempty" yaml:"oci_metadata,omitempty"`
	Releases    bool `json:"releases,omitempty" yaml:"releases,omitempty"`
}

type HTTPEgressCap struct {
	AllowedHosts      []string `json:"allowed_hosts,omitempty" yaml:"allowed_hosts,omitempty"`
	MaxRequestsPerRun int      `json:"max_requests_per_run,omitempty" yaml:"max_requests_per_run,omitempty"`
}

type ResourceLimits struct {
	MaxMemoryMB    int `json:"max_memory_mb,omitempty" yaml:"max_memory_mb,omitempty"`
	TimeoutSeconds int `json:"timeout_seconds,omitempty" yaml:"timeout_seconds,omitempty"`
	MaxConcurrency int `json:"max_concurrency,omitempty" yaml:"max_concurrency,omitempty"`
}

type HookSpec struct {
	Event string `json:"event" yaml:"event"`
}

type ActionSpec struct {
	ID                 string         `json:"id" yaml:"id"`
	Title              string         `json:"title" yaml:"title"`
	Description        string         `json:"description,omitempty" yaml:"description,omitempty"`
	Scope              string         `json:"scope,omitempty" yaml:"scope,omitempty"`                             // "global" | "service" | "environment" | "version"
	RequiredPermission string         `json:"required_permission,omitempty" yaml:"required_permission,omitempty"` // "read" | "deploy"
	ExposeMCP          bool           `json:"expose_mcp,omitempty" yaml:"expose_mcp,omitempty"`
	InputSchema        map[string]any `json:"input_schema,omitempty" yaml:"input_schema,omitempty"`
}

type UISpec struct {
	Views map[string]UIView `json:"views,omitempty" yaml:"views,omitempty"`
	Slots []UISlot          `json:"slots,omitempty" yaml:"slots,omitempty"`
}

type UIView struct {
	Presentation string    `json:"presentation" yaml:"presentation"` // "modal" | "drawer"
	Title        string    `json:"title" yaml:"title"`
	LoadAction   string    `json:"load_action,omitempty" yaml:"load_action,omitempty"`
	Blocks       []UIBlock `json:"blocks,omitempty" yaml:"blocks,omitempty"`
}

type UISlot struct {
	ID       string            `json:"id" yaml:"id"`
	Slot     string            `json:"slot" yaml:"slot"`
	Header   string            `json:"header,omitempty" yaml:"header,omitempty"`
	Label    string            `json:"label,omitempty" yaml:"label,omitempty"`
	Title    string            `json:"title,omitempty" yaml:"title,omitempty"`
	Icon     string            `json:"icon,omitempty" yaml:"icon,omitempty"`
	Position string            `json:"position,omitempty" yaml:"position,omitempty"` // "after_environments" | "after_releases"
	Align    string            `json:"align,omitempty" yaml:"align,omitempty"`       // "left" | "center" | "right"
	Width    string            `json:"width,omitempty" yaml:"width,omitempty"`
	Bind     string            `json:"bind,omitempty" yaml:"bind,omitempty"`
	Template string            `json:"template,omitempty" yaml:"template,omitempty"`
	Empty    string            `json:"empty,omitempty" yaml:"empty,omitempty"`
	Render   string            `json:"render,omitempty" yaml:"render,omitempty"` // "text" | "badge" | "metric" | "link" | "progress"
	HrefBind string            `json:"href_bind,omitempty" yaml:"href_bind,omitempty"`
	Tone     string            `json:"tone,omitempty" yaml:"tone,omitempty"`
	Style    map[string]string `json:"style,omitempty" yaml:"style,omitempty"`
	Rules    []UIRule          `json:"rules,omitempty" yaml:"rules,omitempty"`
	Blocks   []UIBlock         `json:"blocks,omitempty" yaml:"blocks,omitempty"`
	OnClick  *UIActionTrigger  `json:"on_click,omitempty" yaml:"on_click,omitempty"`
}

type UIRule struct {
	When  UICondition       `json:"when" yaml:"when"`
	Tone  string            `json:"tone,omitempty" yaml:"tone,omitempty"`
	Text  string            `json:"text,omitempty" yaml:"text,omitempty"`
	Style map[string]string `json:"style,omitempty" yaml:"style,omitempty"`
}

type UICondition struct {
	Ptr    string       `json:"ptr" yaml:"ptr"`
	Eq     any          `json:"eq,omitempty" yaml:"eq,omitempty"`
	Neq    any          `json:"neq,omitempty" yaml:"neq,omitempty"`
	Gt     *float64     `json:"gt,omitempty" yaml:"gt,omitempty"`
	Gte    *float64     `json:"gte,omitempty" yaml:"gte,omitempty"`
	Lt     *float64     `json:"lt,omitempty" yaml:"lt,omitempty"`
	Lte    *float64     `json:"lte,omitempty" yaml:"lte,omitempty"`
	Exists *bool        `json:"exists,omitempty" yaml:"exists,omitempty"`
	In     []any        `json:"in,omitempty" yaml:"in,omitempty"`
	And    *UICondition `json:"and,omitempty" yaml:"and,omitempty"`
	Or     *UICondition `json:"or,omitempty" yaml:"or,omitempty"`
}

type UIBlock struct {
	Kind     string            `json:"kind" yaml:"kind"` // "heading" | "text" | "markdown" | "kv_list" | "stat_grid" | "table" | "alert" | "code" | "progress" | "action_bar" | "empty"
	Title    string            `json:"title,omitempty" yaml:"title,omitempty"`
	Text     string            `json:"text,omitempty" yaml:"text,omitempty"`
	Bind     string            `json:"bind,omitempty" yaml:"bind,omitempty"`
	Template string            `json:"template,omitempty" yaml:"template,omitempty"`
	Tone     string            `json:"tone,omitempty" yaml:"tone,omitempty"`
	Style    map[string]string `json:"style,omitempty" yaml:"style,omitempty"`
	Items    []UIBlockItem     `json:"items,omitempty" yaml:"items,omitempty"`
	Columns  []UITableColumn   `json:"columns,omitempty" yaml:"columns,omitempty"`
	Actions  []UIBlockAction   `json:"actions,omitempty" yaml:"actions,omitempty"`
	Rules    []UIRule          `json:"rules,omitempty" yaml:"rules,omitempty"`
}

type UIBlockItem struct {
	Label    string            `json:"label" yaml:"label"`
	Bind     string            `json:"bind,omitempty" yaml:"bind,omitempty"`
	Template string            `json:"template,omitempty" yaml:"template,omitempty"`
	Render   string            `json:"render,omitempty" yaml:"render,omitempty"`
	HrefBind string            `json:"href_bind,omitempty" yaml:"href_bind,omitempty"`
	Tone     string            `json:"tone,omitempty" yaml:"tone,omitempty"`
	Style    map[string]string `json:"style,omitempty" yaml:"style,omitempty"`
	Rules    []UIRule          `json:"rules,omitempty" yaml:"rules,omitempty"`
}

type UITableColumn struct {
	Header   string            `json:"header" yaml:"header"`
	Bind     string            `json:"bind,omitempty" yaml:"bind,omitempty"`
	Template string            `json:"template,omitempty" yaml:"template,omitempty"`
	Render   string            `json:"render,omitempty" yaml:"render,omitempty"`
	HrefBind string            `json:"href_bind,omitempty" yaml:"href_bind,omitempty"`
	Align    string            `json:"align,omitempty" yaml:"align,omitempty"`
	Width    string            `json:"width,omitempty" yaml:"width,omitempty"`
	Style    map[string]string `json:"style,omitempty" yaml:"style,omitempty"`
	Rules    []UIRule          `json:"rules,omitempty" yaml:"rules,omitempty"`
}

type UIBlockAction struct {
	Label   string           `json:"label" yaml:"label"`
	Icon    string           `json:"icon,omitempty" yaml:"icon,omitempty"`
	Tone    string           `json:"tone,omitempty" yaml:"tone,omitempty"`
	OnClick *UIActionTrigger `json:"on_click,omitempty" yaml:"on_click,omitempty"`
}

type UIActionTrigger struct {
	OpenView     string         `json:"open_view,omitempty" yaml:"open_view,omitempty"`
	InvokeAction string         `json:"invoke_action,omitempty" yaml:"invoke_action,omitempty"`
	Params       map[string]any `json:"params,omitempty" yaml:"params,omitempty"`
	Confirm      string         `json:"confirm,omitempty" yaml:"confirm,omitempty"`
}

// ValidateManifest checks required fields, slot names, action references, and host version compatibility.
func ValidateManifest(m *Manifest, hostVersion string) error {
	if m == nil {
		return fmt.Errorf("manifest is nil")
	}
	if m.APIVersion != ManifestAPIVersion {
		return fmt.Errorf("unsupported api_version %q (expected %q)", m.APIVersion, ManifestAPIVersion)
	}
	if !pluginIDRegex.MatchString(m.ID) {
		return fmt.Errorf("invalid plugin id %q (must match ^[a-z0-9][a-z0-9-]{0,62}$)", m.ID)
	}
	if strings.TrimSpace(m.Name) == "" {
		return fmt.Errorf("plugin %q: name is required", m.ID)
	}
	if strings.TrimSpace(m.Version) == "" {
		return fmt.Errorf("plugin %q: version is required", m.ID)
	}
	if m.MinHostVersion != "" && isComparableSemver(hostVersion) && isComparableSemver(m.MinHostVersion) {
		if compareSemver(hostVersion, m.MinHostVersion) < 0 {
			return fmt.Errorf("plugin %q requires host >= %s (running %s)", m.ID, m.MinHostVersion, hostVersion)
		}
	}

	for _, dep := range m.DependsOn {
		if dep == m.ID {
			return fmt.Errorf("plugin %q cannot depend on itself", m.ID)
		}
		if !pluginIDRegex.MatchString(dep) {
			return fmt.Errorf("plugin %q has invalid dependency id %q", m.ID, dep)
		}
	}

	for _, h := range m.Hooks {
		if !allowedHookEvents[h.Event] {
			return fmt.Errorf("plugin %q declares unknown hook event %q", m.ID, h.Event)
		}
	}

	actionMap := make(map[string]ActionSpec, len(m.Actions))
	for _, act := range m.Actions {
		id := strings.TrimSpace(act.ID)
		if id == "" {
			return fmt.Errorf("plugin %q has action with empty id", m.ID)
		}
		if _, dup := actionMap[id]; dup {
			return fmt.Errorf("plugin %q has duplicate action id %q", m.ID, id)
		}
		switch act.Scope {
		case "", "global", "service", "environment", "version":
		default:
			return fmt.Errorf("plugin %q action %q has invalid scope %q", m.ID, id, act.Scope)
		}
		switch act.RequiredPermission {
		case "", "read", "deploy":
		default:
			return fmt.Errorf("plugin %q action %q has invalid required_permission %q", m.ID, id, act.RequiredPermission)
		}
		actionMap[id] = act
	}

	if m.UI != nil {
		for viewName, view := range m.UI.Views {
			if strings.TrimSpace(viewName) == "" {
				return fmt.Errorf("plugin %q has UI view with empty key", m.ID)
			}
			if view.Presentation != "modal" && view.Presentation != "drawer" {
				return fmt.Errorf("plugin %q view %q has invalid presentation %q", m.ID, viewName, view.Presentation)
			}
			if view.LoadAction != "" {
				if _, ok := actionMap[view.LoadAction]; !ok {
					return fmt.Errorf("plugin %q view %q references unknown load_action %q", m.ID, viewName, view.LoadAction)
				}
			}
		}

		seenSlots := make(map[string]bool, len(m.UI.Slots))
		for _, sl := range m.UI.Slots {
			if strings.TrimSpace(sl.ID) == "" {
				return fmt.Errorf("plugin %q has UI slot with empty id", m.ID)
			}
			if seenSlots[sl.ID] {
				return fmt.Errorf("plugin %q has duplicate UI slot id %q", m.ID, sl.ID)
			}
			seenSlots[sl.ID] = true

			if !AllowedUISlots[sl.Slot] {
				return fmt.Errorf("plugin %q slot %q targets unsupported slot %q", m.ID, sl.ID, sl.Slot)
			}
			if sl.OnClick != nil {
				if sl.OnClick.OpenView != "" {
					if _, ok := m.UI.Views[sl.OnClick.OpenView]; !ok {
						return fmt.Errorf("plugin %q slot %q references unknown view %q", m.ID, sl.ID, sl.OnClick.OpenView)
					}
				}
				if sl.OnClick.InvokeAction != "" {
					if _, ok := actionMap[sl.OnClick.InvokeAction]; !ok {
						return fmt.Errorf("plugin %q slot %q references unknown action %q", m.ID, sl.ID, sl.OnClick.InvokeAction)
					}
				}
			}
		}
	}

	return nil
}

// TopologicalSort orders manifests into dependency waves using Kahn's algorithm.
func TopologicalSort(manifests []*Manifest) ([][]*Manifest, error) {
	byID := make(map[string]*Manifest, len(manifests))
	inDegree := make(map[string]int, len(manifests))
	dependents := make(map[string][]string, len(manifests))

	for _, m := range manifests {
		if m == nil {
			continue
		}
		if _, exists := byID[m.ID]; exists {
			return nil, fmt.Errorf("duplicate plugin id %q", m.ID)
		}
		byID[m.ID] = m
		inDegree[m.ID] = 0
	}

	for _, m := range manifests {
		if m == nil {
			continue
		}
		seenDep := make(map[string]bool)
		for _, dep := range m.DependsOn {
			if dep == m.ID {
				return nil, fmt.Errorf("plugin %q cannot depend on itself", m.ID)
			}
			if seenDep[dep] {
				continue
			}
			seenDep[dep] = true
			if _, ok := byID[dep]; !ok {
				//missing optional dependency does not block loading
				continue
			}
			inDegree[m.ID]++
			dependents[dep] = append(dependents[dep], m.ID)
		}
	}

	var current []string
	for id, deg := range inDegree {
		if deg == 0 {
			current = append(current, id)
		}
	}
	sort.Strings(current)

	var waves [][]*Manifest
	visited := 0

	for len(current) > 0 {
		wave := make([]*Manifest, 0, len(current))
		var next []string
		for _, id := range current {
			visited++
			wave = append(wave, byID[id])
			for _, child := range dependents[id] {
				inDegree[child]--
				if inDegree[child] == 0 {
					next = append(next, child)
				}
			}
		}
		sort.Strings(next)
		waves = append(waves, wave)
		current = next
	}

	if visited != len(byID) {
		var stuck []string
		for id, deg := range inDegree {
			if deg > 0 {
				stuck = append(stuck, id)
			}
		}
		sort.Strings(stuck)
		return nil, fmt.Errorf("dependency cycle detected among plugins: %s", strings.Join(stuck, ", "))
	}

	return waves, nil
}

func isComparableSemver(v string) bool {
	v = strings.TrimSpace(strings.TrimPrefix(v, "v"))
	if v == "" || v == "dev" {
		return false
	}
	parts := strings.SplitN(v, "-", 2)[0]
	segs := strings.Split(parts, ".")
	if len(segs) < 1 {
		return false
	}
	_, err := strconv.Atoi(segs[0])
	return err == nil
}

func compareSemver(a, b string) int {
	parse := func(s string) [3]int {
		s = strings.TrimSpace(strings.TrimPrefix(s, "v"))
		s = strings.SplitN(s, "-", 2)[0]
		parts := strings.Split(s, ".")
		var out [3]int
		for i := 0; i < 3 && i < len(parts); i++ {
			out[i], _ = strconv.Atoi(parts[i])
		}
		return out
	}
	va, vb := parse(a), parse(b)
	for i := 0; i < 3; i++ {
		if va[i] < vb[i] {
			return -1
		}
		if va[i] > vb[i] {
			return 1
		}
	}
	return 0
}
