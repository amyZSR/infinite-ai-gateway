package service

import (
	"context"
	"encoding/hex"
	"math"
	"slices"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/setting"
	"github.com/expr-lang/expr/parser"
)

// The caller separately checks the normalized contract. Always compare with
// the explicitly approved baseline, never the previous cycle's price.
func TaskPriceInRange(base, next string, percent int) bool {
	if percent < 0 || percent > 50 || base == "" || next == "" {
		return false
	}
	if base == next {
		return true
	}
	if percent == 0 {
		return false
	}
	parse := func(expr string) (string, []float64) {
		v, body := billingexpr.ParseExprVersion(expr)
		tree, err := parser.Parse(body)
		if err != nil {
			return "", nil
		}
		values, _ := taskUnitPrices(tree.Node, nil)
		return TaskDigest([]any{v, tree.Node.String()}), values
	}
	left, a := parse(base)
	right, b := parse(next)
	if left != right || len(a) == 0 || len(a) != len(b) {
		return false
	}
	for i, x := range a {
		if x <= 0 || b[i] <= 0 || math.IsInf(x, 0) || math.IsInf(b[i], 0) || math.Abs(b[i]/x-1) > float64(percent)/100+1e-12 {
			return false
		}
	}
	return true
}

type TaskPackageCandidate struct {
	Plugin   string `json:"plugin"`
	Version  string `json:"plugin_version"`
	Digest   string `json:"sha256"`
	Protocol string `json:"protocol"`
	Source   string `json:"source"`
}

// An installed override is looked up by exact key. Never replace a working
// private route with a different package that also declares this model.
func TaskCatalogCandidate(ctx context.Context, name string, target TaskPackageCandidate) (TaskPackageCandidate, string) {
	var indexes []string
	for _, source := range setting.GetTaskPluginMarketplaceSources() {
		index := strings.TrimSpace(source.IndexURL)
		if setting.TaskPluginMarketplaceSourceKind(index) == setting.TaskPluginMarketplaceKindOfficial && !slices.Contains(indexes, index) {
			indexes = append(indexes, index)
		}
	}
	return taskCatalogCandidate(ctx, name, indexes, readTaskRelease, target)
}

// A preview reads metadata only. Do not import scripts, resolve aliases,
// or guess a version from the order of entries in a mirror.
func taskCatalogCandidate(ctx context.Context, name string, indexes []string, fetch func(context.Context, string, int64) ([]byte, error), target TaskPackageCandidate) (TaskPackageCandidate, string) {
	var selected, empty TaskPackageCandidate
	revoked := map[string]bool{}
	knownKey := false
	if len(indexes) == 0 {
		return empty, "catalog_unavailable"
	}
	for _, index := range indexes {
		raw, err := fetch(ctx, index, 8<<20)
		var catalog struct {
			IndexVersion int `json:"indexVersion"`
			Revoked      []struct {
				SHA256 string `json:"sha256"`
			} `json:"revoked"`
			Plugins []struct {
				Key       string   `json:"key"`
				Latest    string   `json:"latest"`
				Models    []string `json:"models"`
				Protocols []struct {
					Name   string   `json:"name"`
					Models []string `json:"models"`
				} `json:"protocols"`
				Versions []taskRelease `json:"versions"`
			} `json:"plugins"`
		}
		if err != nil || common.Unmarshal(raw, &catalog) != nil || catalog.IndexVersion != 1 || catalog.Plugins == nil {
			return empty, "catalog_unavailable"
		}
		for _, r := range catalog.Revoked {
			if _, err := hex.DecodeString(r.SHA256); err != nil || len(r.SHA256) != 64 {
				return empty, "catalog_unavailable"
			}
			revoked[strings.ToLower(r.SHA256)] = true
		}
		for _, p := range catalog.Plugins {
			if target.Plugin != "" {
				if p.Key != target.Plugin {
					continue
				}
				knownKey = true
			}
			if !slices.Contains(p.Models, name) {
				continue
			}
			var protocols []string
			for _, v := range p.Protocols {
				if len(v.Models) == 0 || slices.Contains(v.Models, name) {
					protocols = append(protocols, v.Name)
				}
			}
			protocols = taskTargetProtocols(protocols, target.Protocol)
			if len(protocols) != 1 || (protocols[0] != "openai_video" && protocols[0] != "openai_image") {
				return empty, "protocol_mismatch"
			}
			found := false
			for _, v := range p.Versions {
				if v.Version != p.Latest {
					continue
				}
				candidate := TaskPackageCandidate{p.Key, v.Version, strings.ToLower(v.SHA256), protocols[0], "official"}
				if found || selected.Plugin != "" && selected != candidate {
					return empty, "package_conflict"
				}
				if _, err := hex.DecodeString(v.SHA256); err != nil || len(v.SHA256) != 64 || p.Key == "" || len(p.Key) > 30 || v.Version == "" || len(v.Version) > 64 {
					return empty, "package_conflict"
				}
				if _, err := priceSyncReleaseURL(index, v, model.PriceSyncTaskPolicy{Version: v.Version, Digest: candidate.Digest}); err != nil {
					return empty, "package_conflict"
				}
				found, selected = true, candidate
			}
			if !found {
				return empty, "package_conflict"
			}
		}
	}
	if target.Plugin != "" {
		if revoked[target.Digest] || setting.IsTaskPluginFactoryDisabled(target.Plugin) {
			return empty, "package_revoked"
		}
		if !knownKey {
			return empty, "installed_unverified"
		}
		if selected.Plugin == "" {
			return empty, "package_conflict"
		}
	}
	if selected.Plugin == "" {
		return empty, "plugin_missing"
	}
	if revoked[selected.Digest] || setting.IsTaskPluginFactoryDisabled(selected.Plugin) {
		return empty, "package_revoked"
	}
	return selected, "candidate"
}

// Replay synthetic fixtures in a private engine. Never send the generated
// request. No registry, credentials or live channel are passed to the plugin.
func ReplayTaskPackage(ctx context.Context, p model.PriceSyncTaskPolicy, rule TaskRule, src []byte) bool {
	if _, err := ValidateTaskRelease(p, rule, src); err != nil {
		return false
	}
	plugin, err := jsplugin.CompilePlugin(string(src), jsplugin.Options{Key: p.Plugin, Version: p.Version})
	if err != nil {
		return false
	}
	field, resolution := "seconds", "720p"
	if values := rule.Fields["resolution"].Enum; len(values) > 0 {
		resolution = values[0]
	}
	input := map[string]any{"prompt": "example", "seconds": 8, "resolution": resolution}
	result := map[string]any{"seconds": 5, "resolution": resolution}
	initial, final := "8", "5"
	if p.Protocol == "openai_image" {
		field, initial, final = "image_count", "3", "1"
		input = map[string]any{"prompt": "example", "n": 3}
		result = map[string]any{"data": []any{map[string]any{"url": "https://images.example/image"}}}
	} else if p.Protocol != "openai_video" {
		return false
	}
	fixture := map[string]any{"publicTaskId": "example", "model": p.ModelName, "upstream": map[string]any{"kind": "new_api"}, "baseUrl": "https://upstream.example", "apiKey": "example", "requestBody": input}
	call := func(name string, args ...any) map[string]any {
		out, err := plugin.Engine.Call(ctx, name, args...)
		if err != nil {
			return nil
		}
		values, _ := out.(map[string]any)
		return values
	}
	url, _ := call("buildSubmitRequest", fixture)["url"].(string)
	estimate := call("extractUsage", fixture)
	measured := call("extractUsageOnComplete", fixture, map[string]any{"status": "SUCCESS"}, result)
	a, _ := common.Marshal(estimate[field])
	b, _ := common.Marshal(measured[field])
	return strings.HasPrefix(url, "https://upstream.example/v1/") && string(a) == initial && string(b) == final && (!billingexpr.UsedUsageKeys(rule.Expr)["resolution"] || measured["resolution"] == resolution && estimate["resolution"] == resolution)
}
