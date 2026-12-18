package service

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/billing_setting"
)

var invalidRelease = errors.New("unapproved task plugin release")
var releasePath = regexp.MustCompile(`^[A-Za-z0-9_./-]+\.js$`)

type taskRelease struct {
	Version string `json:"version"`
	Path    string `json:"path"`
	SHA256  string `json:"sha256"`
	Kind    string `json:"kind"`
	Minimum int    `json:"minApiVersion"`
}

func priceSyncReleaseURL(index string, item taskRelease, p model.PriceSyncTaskPolicy) (string, error) {
	if setting.TaskPluginMarketplaceSourceKind(index) != setting.TaskPluginMarketplaceKindOfficial ||
		item.Version != p.Version || item.Minimum > 1 || item.Kind != "" && item.Kind != "task" || !strings.EqualFold(item.SHA256, p.Digest) ||
		!releasePath.MatchString(item.Path) || strings.HasPrefix(item.Path, "/") || strings.Contains(item.Path, "..") {
		return "", invalidRelease
	}
	return strings.TrimSuffix(index, "index.json") + item.Path, nil
}

func readTaskRelease(ctx context.Context, address string, maxBytes int64) ([]byte, error) {
	return readPriceSyncURL(ctx, address, maxBytes, nil)
}

func readPriceSyncURL(ctx context.Context, address string, maxBytes int64, headers http.Header) ([]byte, error) {
	target, err := url.Parse(address)
	if err != nil || target.Scheme != "https" || target.Port() != "" || target.User != nil {
		return nil, invalidRelease
	}
	if err := ValidateSSRFProtectedFetchURL(address); err != nil {
		return nil, err
	}
	// Enforce public destination IPs at dial time even when the general media
	// downloader is configured to allow local addresses. No redirects or proxy.
	dialer := net.Dialer{Timeout: 5 * time.Second, ControlContext: func(_ context.Context, network, address string, _ syscall.RawConn) error {
		host, port, err := net.SplitHostPort(address)
		ip := net.ParseIP(host)
		if err != nil || port != "443" || !ip.IsGlobalUnicast() || ip.IsPrivate() {
			return invalidRelease
		}
		guard := common.SSRFProtection{ApplyIPFilterForDomain: true}
		return guard.ValidateResolvedIP(target.Hostname(), ip)
	}}
	client := http.Client{Timeout: 15 * time.Second, Transport: &http.Transport{DialContext: dialer.DialContext, DisableKeepAlives: true}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	if headers != nil {
		req.Header = headers.Clone()
	}
	response, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, invalidRelease
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, maxBytes+1))
	if err != nil || int64(len(data)) > maxBytes {
		return nil, invalidRelease
	}
	return data, nil
}

func DownloadTaskRelease(ctx context.Context, p model.PriceSyncTaskPolicy, rule TaskRule) (*model.TaskPlugin, error) {
	if !p.Install || !p.Enabled || p.Evidence == "" || setting.IsTaskPluginFactoryDisabled(p.Plugin) {
		return nil, invalidRelease
	}
	if adapter := TaskAdapterFor(p.ModelName, rule); adapter != nil && adapter.Key == p.Plugin {
		return ValidateTaskRelease(p, rule, adapter.Source)
	}
	var indexes []string
	for _, source := range setting.GetTaskPluginMarketplaceSources() {
		indexes = append(indexes, strings.TrimSpace(source.IndexURL))
	}
	return downloadApprovedTaskPackage(ctx, p, rule, indexes, readTaskRelease)
}

func downloadApprovedTaskPackage(ctx context.Context, p model.PriceSyncTaskPolicy, rule TaskRule, indexes []string, fetch func(context.Context, string, int64) ([]byte, error)) (*model.TaskPlugin, error) {
	// Read revocations from all available official catalogs before fetching
	// code. A stale mirror must not win just because it was listed first.
	var candidates []string
	for _, index := range indexes {
		if setting.TaskPluginMarketplaceSourceKind(index) != setting.TaskPluginMarketplaceKindOfficial {
			continue
		}
		data, err := fetch(ctx, index, 8<<20)
		if err != nil {
			continue
		}
		var catalog struct {
			IndexVersion int `json:"indexVersion"`
			Revoked      []struct {
				SHA256 string `json:"sha256"`
			} `json:"revoked"`
			Plugins []struct {
				Key      string        `json:"key"`
				Versions []taskRelease `json:"versions"`
			} `json:"plugins"`
		}
		if common.Unmarshal(data, &catalog) != nil || catalog.IndexVersion != 1 {
			continue
		}
		for _, revoked := range catalog.Revoked {
			if strings.EqualFold(revoked.SHA256, p.Digest) {
				return nil, invalidRelease
			}
		}
		for _, item := range catalog.Plugins {
			if item.Key != p.Plugin {
				continue
			}
			for _, release := range item.Versions {
				path, err := priceSyncReleaseURL(index, release, p)
				if err != nil {
					continue
				}
				if !slices.Contains(candidates, path) {
					candidates = append(candidates, path)
				}
				break
			}
		}
	}
	for _, path := range candidates {
		src, err := fetch(ctx, path, 8<<20)
		if err == nil {
			return ValidateTaskRelease(p, rule, src)
		}
	}
	return nil, invalidRelease
}

func ValidateTaskRelease(p model.PriceSyncTaskPolicy, rule TaskRule, source []byte) (*model.TaskPlugin, error) {
	if len(source) == 0 || len(source) > 8<<20 || fmt.Sprintf("%x", sha256.Sum256(source)) != p.Digest {
		return nil, invalidRelease
	}
	loaded, err := jsplugin.NewRegistry().Register(string(source), jsplugin.Options{Key: p.Plugin, Version: p.Version})
	if err != nil {
		return nil, err
	}
	m := loaded.Meta
	if m.Key != p.Plugin || m.Version != p.Version || m.APIVersion != 1 || jsplugin.ValidateV1Meta(m) != nil ||
		!m.HasTaskPart() || m.HasProviderPart() || m.HasTransformPart() || len(m.AllowedHosts) > 0 ||
		loaded.HasProviderHook("login") || loaded.HasProviderHook("refresh") || len(m.ChannelTypes) > 0 ||
		!m.SupportsUpstream(jsplugin.UpstreamKindNewAPI) || !slices.Contains(m.Models, p.ModelName) ||
		!slices.Contains(TaskProtocols(m, p.ModelName), p.Protocol) {
		return nil, invalidRelease
	}
	generation := jsplugin.DefaultRegistry.Generation()
	if _, ok := generation.Get(m.Key); ok {
		return nil, invalidRelease
	}
	for _, name := range m.Models {
		if len(generation.PluginsByModel(name)) > 0 {
			return nil, invalidRelease
		}
	}
	if err := jsplugin.PreflightRoutingConflict(generation, loaded); err != nil {
		return nil, err
	}
	schema, _ := m.UsageForModel(p.ModelName)
	if len(TaskFieldIssues(rule, schema)) > 0 || !billing_setting.TaskExprCompatible(rule.Expr, schema) ||
		!billing_setting.TaskPriceExpr(rule.Expr, true, m.RelaysModel(p.ModelName)) || billing_setting.SmokeTestTaskExpr(rule.Expr, schema) != nil {
		return nil, invalidRelease
	}
	return &model.TaskPlugin{Key: m.Key, Version: m.Version, APIVersion: m.APIVersion, Source: model.LongText(source), SourceHash: p.Digest}, nil
}
