package controller

import (
	"context"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
	"math"
	"net/http"
	"slices"
	"strings"
	"time"
)

type grantRequest struct {
	UntilRevoked   bool   `json:"until_revoked"`
	FollowRatio    bool   `json:"follow_ratio"`
	TrustInstalled string `json:"trust_installed"`
	service.TaskComparisonKey
	Action    string `json:"action"`
	Batch     string `json:"batch"`
	CheckedAt int64  `json:"checked_at"`
	Revision  int64  `json:"revision"`
	Scope     string `json:"scope"`
	Stamp     string `json:"stamp"`
	MaxChange int    `json:"max_change"`
	Expires   int64  `json:"expires"`
	Install   bool   `json:"install"`
	Bind      bool   `json:"bind"`
	FirstSale bool   `json:"first_sale"`
	Restore   bool   `json:"restore"`
	Paid      bool   `json:"paid"`
}

type grantPreview struct {
	Grant        model.PriceSyncTaskGrant `json:"grant"`
	Stamp        string                   `json:"stamp,omitempty"`
	Reason       string                   `json:"reason"`
	Replay       bool                     `json:"replay"`
	Listed       bool                     `json:"listed"`
	Bound        bool                     `json:"bound"`
	History      bool                     `json:"history"`
	PriceChanged bool                     `json:"price_changed"`
	policy       model.PriceSyncTaskPolicy
	input        service.TaskPriceInput
	local        string
	ratio        float64
	wakeWorker   bool
}

func ListTaskGrants(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	if _, ok := requireBrowserSession(c); !ok {
		return
	}
	var grants []model.PriceSyncTaskGrant
	var events []model.PriceSyncTaskDecision
	if model.DB.Order("scope").Find(&grants).Error != nil || model.DB.Order("id DESC").Limit(100).Find(&events).Error != nil {
		taskFailure(c, 503, "TASK_SNAPSHOT_UNAVAILABLE")
		return
	}
	common.ApiSuccess(c, gin.H{"grants": grants, "events": events})
}

func readGrantRequest(c *gin.Context, req *grantRequest, write bool) bool {
	if common.DecodeJson(http.MaxBytesReader(c.Writer, c.Request.Body, 16384), req) != nil || req.Revision < 0 || req.Paid || req.TrustInstalled != "" && !validTaskHash(req.TrustInstalled) {
		return false
	}
	if req.Action == "pause" || req.Action == "revoke" {
		return write && req.Revision > 0 && validTaskHash(req.Scope)
	}
	if req.Action == "impact" {
		return !write && validTaskHash(req.Scope)
	}
	now := time.Now().Unix()
	if (req.UntilRevoked || req.FollowRatio) && (req.Install || req.Bind || req.Restore || req.FirstSale) {
		return false
	}
	validTerm := req.UntilRevoked && req.Expires == 0 || !req.UntilRevoked && req.Expires > now && req.Expires <= now+7*86400
	return req.Valid() && req.ChannelID > 0 && req.MaxChange >= 0 && req.MaxChange <= 50 && validTerm &&
		!(req.FirstSale && req.Restore) && (!write && req.Action == "simulate" || write && req.Action == "activate" && validTaskHash(req.Stamp))
}

func PreviewTaskGrant(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	identity, ok := requireBrowserSession(c)
	if !ok {
		return
	}
	var req grantRequest
	if !readGrantRequest(c, &req, false) {
		taskFailure(c, 400, "INVALID_TASK_POLICY")
		return
	}
	if req.Action == "impact" {
		g, err := model.TaskGrant(req.Scope)
		p, e := model.GetPriceSyncTaskPolicy(req.Scope)
		if err != nil || e != nil || g.Revision != req.Revision || g.Scope == "" {
			taskFailure(c, 409, "TASK_REVISION_CHANGED")
			return
		}
		ch, err := model.GetChannelById(g.ChannelID, false)
		if err != nil {
			taskFailure(c, 409, "TASK_CHANNEL_CHANGED")
			return
		}
		common.ApiSuccess(c, grantPreview{Grant: g, Reason: "impact", Listed: slices.Contains(ch.GetModels(), g.ModelName), Bound: ch.GetSetting().BindsTaskPlugin(g.Plugin), PriceChanged: p.GrantRevision > 0 && p.OriginalExpr != p.LastExpr})
		return
	}
	v := liveGrantChecks().assess(c.Request.Context(), req, identity.UserID, nil)
	common.ApiSuccess(c, v)
}

// A failed confirmation must tell the operator what to recheck. Never
// return a ledger entry, an upstream error body, or a raw verification token.
func grantRecheckCode(reason string, reportIssue string) string {
	if reportIssue != "" {
		return reportIssue
	}
	switch reason {
	case "grant_changed", "manual_policy":
		return "TASK_REVISION_CHANGED"
	case "unavailable":
		return "TASK_UPSTREAM_UNAVAILABLE"
	case "price_conflict", "branch_ambiguous", "invalid_rule":
		return "TASK_RULE_CHANGED"
	case "binding_required", "sale_removed", "route_conflict", "channel_type":
		return "TASK_CHANNEL_CHANGED"
	case "package_conflict", "installed_review", "package_revoked", "protocol_mismatch", "install_required":
		return "TASK_PLUGIN_CHANGED"
	case "settlement_mismatch", "ledger_unavailable", "ratio_or_channel", "worker_upgrade":
		return "TASK_GRANT_" + strings.ToUpper(reason)
	default:
		return "TASK_REPORT_CHANGED"
	}
}

func UpdateTaskGrant(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	identity, ok := requireBrowserSession(c)
	if !ok {
		return
	}
	var req grantRequest
	if !readGrantRequest(c, &req, true) {
		taskFailure(c, 400, "INVALID_TASK_POLICY")
		return
	}
	target := req.Scope
	if req.Action == "activate" {
		target = req.Stamp
	}
	contextBytes, _ := common.Marshal(map[string]any{"action": req.Action, "target": target, "revision": req.Revision})
	if middleware.RequireSecurityProof(c, service.VerificationOperation{Scope: service.VerificationScopePriceSyncGrant, Context: contextBytes}) == nil {
		return
	}
	g := model.PriceSyncTaskGrant{Scope: req.Scope, Actor: identity.UserID, Status: "paused"}
	var preview grantPreview
	if req.Action == "revoke" {
		g.Status = "revoked"
	}
	if req.Action == "activate" {
		preview = liveGrantChecks().assess(c.Request.Context(), req, identity.UserID, nil)
		if preview.Stamp == "" || preview.Stamp != req.Stamp {
			taskFailure(c, 409, grantRecheckCode(preview.Reason, currentTaskReport().approvalIssue(req.Batch, req.CheckedAt)))
			return
		}
		g = preview.Grant
		g.Status = "active"
	}
	operation_setting.UpstreamPriceSyncConfigWrites.Lock()
	defer operation_setting.UpstreamPriceSyncConfigWrites.Unlock()
	if req.Action == "activate" && !preview.fresh(req) {
		taskFailure(c, 409, grantRecheckCode("", currentTaskReport().approvalIssue(req.Batch, req.CheckedAt)))
		return
	}
	if err := model.SaveTaskGrant(g, req.Revision); err != nil {
		taskPolicyWriteFailure(c, err)
		return
	}
	recordManageAudit(c, "price_sync.task_grant", map[string]any{"scope": g.Scope, "action": req.Action, "revision": req.Revision + 1, "source": g.Source, "plugin": g.Plugin, "version": g.Version, "sha256": g.Digest})
	common.ApiSuccess(c, gin.H{"revision": req.Revision + 1})
}

func grantRoute(ch *model.Channel) string {
	return service.TaskDigest([]any{ch.Id, ch.Type, ch.Status, ch.Group, ratio_setting.GetGroupRatioCopy()[ch.Group], ch.GetBaseURL(), ch.GetModelMapping(), ch.Setting, ch.Models, service.TaskCredentialHash(ch.Id), service.TaskBindingHash(ch.Id)})
}

func grantLocal(input service.TaskPriceInput, ratio float64, candidate bool) (service.TaskPriceResult, model.ModelPricingEntry, string) {
	var empty model.ModelPricingEntry
	var zero service.TaskPriceResult
	s, err := model.GetModelPricingSnapshot([]string{input.Model})
	if err != nil || len(s.Entries) != 1 || !taskWriteAllowed(input) {
		return zero, empty, ""
	}
	entry := s.Entries[0]
	var r service.TaskPriceResult
	if candidate {
		r = service.InspectTaskCandidate(input, entry)
	} else {
		r = service.CheckTaskPrice(input, entry)
	}
	ch := r.Channel
	if ch == nil || ch.Status != common.ChannelStatusEnabled {
		return r, entry, ""
	}
	local := ratio_setting.GetGroupRatioCopy()[ch.Group]
	target, valid := taskTargetRatio(input.UpstreamID, input.ChannelID, ratio)
	if !valid || !(local >= target) || math.IsInf(local, 0) {
		return r, entry, ""
	}
	return r, entry, service.TaskDigest([]any{grantRoute(ch), local, entry.Version, r.State, r.SHA256, r.PluginVersion, r.Policy.Revision, r.PriceCurrent, r.Contracts, taskSettingsRevision()})
}

func (v grantPreview) fresh(req grantRequest) bool {
	report := currentTaskReport()
	if (v.Grant.UntilRevoked || v.Grant.FollowRatio) && report.FollowVersion != 1 {
		return false
	}
	if report.approvalIssue(req.Batch, req.CheckedAt) != "" || v.local == "" || !v.Grant.ValidTerm(time.Now().Unix()) {
		return false
	}
	r, _, stamp := grantLocal(v.input, v.ratio, v.policy.GrantRevision == 0)
	return v.local == stamp && (r.State == "plugin_missing" || r.State == "prepare" || taskRuntimeMatches(v.policy))
}

type grantChecks struct {
	catalog    func(context.Context, string, service.TaskPackageCandidate) (service.TaskPackageCandidate, string)
	live       func(context.Context, service.TaskComparisonKey) (service.TaskPriceInput, float64, bool)
	settlement func(context.Context, model.PriceSyncTaskPolicy, *model.Channel, service.TaskRule, float64, float64, string, int) (string, string)
}

func liveGrantChecks() grantChecks {
	return grantChecks{catalog: service.TaskCatalogCandidate, live: service.LiveGrantInput, settlement: service.VerifyTaskSettlement}
}
func (checks grantChecks) assess(parent context.Context, req grantRequest, actor int, active *model.PriceSyncTaskGrant) grantPreview {
	ctx, cancel := context.WithTimeout(parent, 25*time.Second)
	defer cancel()
	v := grantPreview{}
	v.Reason = checks.evaluate(ctx, req, actor, active, &v)
	if v.Reason == "approved" || v.Reason == "no_evidence" {
		g := v.Grant
		v.Stamp = service.TaskDigest([]any{actor, g.Scope, g.Pin, g.BaseExpr, g.Expires, g.MaxChange, g.Install, g.Bind, g.FirstSale, g.Restore, g.UntilRevoked, g.FollowRatio, req.Revision, req.Batch, v.ratio, v.local, v.Reason, g.EvidenceID})
	}
	return v
}

func (checks grantChecks) evaluate(ctx context.Context, req grantRequest, actor int, active *model.PriceSyncTaskGrant, v *grantPreview) string {
	report := currentTaskReport()
	if active != nil && !report.matches(req.Batch, req.CheckedAt) || report.approvalIssue(req.Batch, req.CheckedAt) != "" {
		return "snapshot_changed"
	}
	key := req.TaskComparisonKey
	scope := service.TaskScope(key.UpstreamID, key.Group, key.Model)
	g, err := model.TaskGrant(scope)
	if err != nil || g.Revision != req.Revision || active != nil && (!g.Active(time.Now().Unix()) || g.Pin != active.Pin) {
		return "grant_changed"
	}
	saved, err := model.GetPriceSyncTaskPolicy(scope)
	if err != nil || saved.Scope != "" && (saved.GrantRevision == 0 || saved.RequiresReview() || active != nil && saved.GrantRevision == g.Revision && !saved.Enabled) {
		return "manual_policy"
	}
	input, ratio, ok := checks.live(ctx, key)
	if !ok {
		return "unavailable"
	}
	v.input, v.ratio = input, ratio
	derived := active != nil && saved.Scope != "" && saved.GrantRevision == g.Revision
	r, entry, stamp := grantLocal(input, ratio, !derived)
	if r.State == "protocol_mismatch" {
		if r.Channel != nil && r.Channel.Type != constant.ChannelTypeNewAPI {
			return "channel_type"
		}
		return r.State
	}
	if stamp == "" || r.Channel == nil {
		return "ratio_or_channel"
	}
	v.local = stamp
	ch := r.Channel
	v.Listed = slices.Contains(ch.GetModels(), key.Model)
	if len(input.Rules) != 1 {
		return "branch_ambiguous"
	}
	rule := input.Rules[0]
	contract := r.Contracts[rule.Branch]
	if contract == "" {
		return "invalid_rule"
	}
	up, ok := service.TaskSource(key.UpstreamID)
	if !ok || input.Ordinary || service.TaskBindingHash(ch.Id) == "" {
		return "route_conflict"
	}
	p := model.PriceSyncTaskPolicy{Scope: scope, UpstreamID: key.UpstreamID, GroupName: key.Group, ModelName: key.Model, AddressHash: service.TaskDigest(up.BaseURL), Branch: rule.Branch, Contract: contract, Enabled: true, Revision: saved.Revision, Install: req.Install, Bind: req.Bind}
	if !reviewMatchesReport(report, []service.TaskPriceInput{input}, []model.PriceSyncTaskPolicy{p}, false) {
		return "snapshot_changed"
	}
	// A gateway unaware of grants must not treat these policies as manual ones.
	p.Contract = service.AutomaticTaskContract(contract)
	if active == nil {
		g = model.PriceSyncTaskGrant{UntilRevoked: req.UntilRevoked, FollowRatio: req.FollowRatio, Scope: scope, UpstreamID: key.UpstreamID, GroupName: key.Group, ModelName: key.Model, ChannelID: key.ChannelID, Actor: actor, Revision: req.Revision, BaseExpr: rule.Expr, BaseVersion: entry.Version, Branch: rule.Branch, Contract: p.Contract, InitiallyListed: v.Listed, MaxChange: req.MaxChange, Expires: req.Expires, Install: req.Install, Bind: req.Bind, FirstSale: req.FirstSale, Restore: req.Restore}
	}
	v.Grant = g
	missing := r.State == "plugin_missing" || r.State == "prepare"
	candidate := service.TaskPackageCandidate{Plugin: r.Plugin, Version: r.PluginVersion, Digest: r.SHA256, Source: "factory"}
	if missing {
		if v.Listed {
			return "route_conflict"
		}
		var reason string
		candidate, reason = checks.catalog(ctx, key.Model, service.TaskPackageCandidate{Protocol: service.TaskTargetProtocol(input)})
		if reason == "plugin_missing" && r.Adapter != nil {
			a := r.Adapter
			candidate = service.TaskPackageCandidate{Plugin: a.Key, Version: a.Version, Digest: a.Digest, Protocol: a.Protocol, Source: "builtin"}
		} else if reason != "candidate" {
			return reason
		}
	} else {
		if r.State != "approval_required" && r.State != "binding_required" && r.State != "price" && r.State != "publish" && r.State != "synced" {
			return r.State
		}
		generation := jsplugin.DefaultRegistry.Generation()
		if len(generation.PluginsByModel(key.Model)) != 1 && service.TaskBoundCandidate(generation, ch, key.Model) != r.Plugin || len(r.Protocols) != 1 {
			return "branch_ambiguous"
		}
		if !currentTaskRuntime(r) {
			return "route_conflict"
		}
		candidate.Protocol = r.Protocols[0]
		if jsplugin.DefaultRegistry.ActiveOverridePlugins()[r.Plugin] != nil {
			if a := r.Adapter; a != nil && a.Key == r.Plugin && a.Digest == r.SHA256 {
				candidate.Source = "builtin"
			} else {
				pkg, reason := checks.catalog(ctx, key.Model, candidate)
				switch reason {
				case "candidate":
					candidate.Source = "official"
					if candidate != pkg {
						return "package_conflict"
					}
				case "installed_unverified":
					if strings.HasPrefix(r.Plugin, "sync_") || taskPluginHasFactory(r.Plugin) {
						return "package_conflict"
					}
					candidate.Source = "installed"
				default:
					return reason
				}
			}
		}
	}
	p.Plugin, p.Version, p.Digest, p.Protocol = candidate.Plugin, candidate.Version, candidate.Digest, candidate.Protocol
	v.Bound = ch.GetSetting().BindsTaskPlugin(p.Plugin)
	if g.UntilRevoked || g.FollowRatio {
		if report.FollowVersion != 1 {
			return "worker_upgrade"
		}
		if !v.Listed || !v.Bound || missing {
			return "sale_removed"
		}
	}
	if active == nil {
		g.Plugin, g.Version, g.Digest, g.Protocol, g.Source, g.InitiallyBound = p.Plugin, p.Version, p.Digest, p.Protocol, candidate.Source, v.Bound
	}
	v.Grant = g
	if reason := validateInstalledGrant(req, active, candidate, v.Listed, v.Bound); reason != "" {
		return reason
	}
	if missing && candidate.Source == "builtin" {
		v.Replay = service.ReplayTaskPackage(ctx, p, rule, r.Adapter.Source)
		if !v.Replay {
			return "replay_failed"
		}
	}
	if missing && !g.Install {
		return "install_required"
	}
	if !derived && !v.Listed && (g.Install && !missing || g.Bind && v.Bound) {
		return "excess_permissions"
	}
	if !v.Bound && (!g.Bind || v.Listed || g.InitiallyBound || saved.BoundChannel != 0 && derived) {
		return "binding_required"
	}
	if !v.Listed {
		v.History = saved.VerifiedChannel != 0 || g.InitiallyListed
		if !v.History {
			history, complete := service.TaskGrantSaleHistory(ctx, ch.Id, key.Model)
			if !complete {
				return "history_unknown"
			}
			v.History = history
		}
		if g.InitiallyListed || derived && saved.VerifiedChannel != 0 {
			return "sale_removed"
		}
		if v.History && !g.Restore {
			return "restore_required"
		}
		if !v.History && !g.FirstSale {
			return "first_required"
		}
	} else if !derived && (g.Restore || g.FirstSale || g.Bind || g.Install) {
		return "excess_permissions"
	}
	// A pending grant has no policy yet. Only allow an upstream move while
	// both the persisted version and the effective local baseline are intact.
	waitingForFirst := active != nil && !derived && g.InitiallyListed && v.Listed
	if waitingForFirst && g.BaseVersion != "" && entry.Version != g.BaseVersion {
		return "price_conflict"
	}
	if !derived && v.Listed && !r.PriceCurrent {
		if !waitingForFirst || g.BaseVersion == "" || g.BaseExpr == "" {
			return "price_conflict"
		}
		base := input
		base.Rules = slices.Clone(input.Rules)
		base.Rules[0].Expr = g.BaseExpr
		if !service.InspectTaskCandidate(base, entry).PriceCurrent {
			return "price_conflict"
		}
	}
	if !derived && saved.Scope != "" && (saved.Plugin != p.Plugin || saved.Digest != p.Digest || saved.Contract != p.Contract || saved.Protocol != p.Protocol || saved.Version != p.Version || saved.AddressHash != p.AddressHash) {
		return "manual_policy"
	}
	local := ratio_setting.GetGroupRatioCopy()[ch.Group]
	credential := service.TaskCredentialHash(ch.Id)
	if credential == "" {
		return "unavailable"
	}
	pin := service.TaskDigest([]any{key, credential, p.AddressHash, candidate, contract, rule.Branch, ratio, local, ch.Group, ch.Type, ch.GetModelMapping(), service.TaskBindingHash(ch.Id), report.Config})
	if g.FollowRatio {
		// Re-read the current configuration and enforce the active multiplier
		// and caps on every decision. Pin the identity, not yesterday's price.
		pin = service.TaskDigest([]any{"follow-ratio-v1", key, credential, up.UserID, p.AddressHash, candidate, contract, rule.Branch, ch.Group, ch.Type, ch.GetModelMapping(), ch.Setting, service.TaskBindingHash(ch.Id)})
	}
	if active == nil {
		g.Pin = pin
	}
	if g.Pin != pin || !service.TaskPriceInRange(g.BaseExpr, rule.Expr, g.MaxChange) {
		return "outside_grant"
	}
	if derived {
		p = saved
	} else {
		overrides, _ := entry.Configured[billing_setting.PluginBillingExprOption].(map[string]any)
		p.LastExpr, _ = overrides[p.Plugin].(string)
		p.OriginalExpr = p.LastExpr
		if saved.Scope != "" {
			p.OriginalExpr = saved.OriginalExpr
		}
		if v.Listed {
			p.VerifiedChannel = ch.Id
		}
	}
	g.ApprovedPrice, g.ApprovedRoute, g.ApprovedConfig, g.ApprovedVersion = model.TaskPriceHash(rule.Expr), grantRoute(ch), report.Config, entry.Version
	v.Grant, v.policy = g, p
	if p.LastExpr != "" && p.LastExpr != rule.Expr && !derived && !(waitingForFirst && g.BaseVersion != "" && p.LastExpr == g.BaseExpr) {
		return "price_conflict"
	}
	// A previous receipt may support a bounded rate change, never a different
	// contract. Re-read both ledgers on every decision, including renewals.
	id, reason := checks.settlement(ctx, p, ch, rule, ratio, local, g.BaseExpr, g.MaxChange)
	if reason != "verified" {
		return reason
	}
	v.Grant.EvidenceID, v.policy.Evidence = id, id
	v.wakeWorker = r.State == "price" || r.State == "publish" || r.State == "prepare" || !derived && !r.PriceCurrent
	return "approved"
}

// Private overrides are price-only. An explicit preview of the exact digest
// is followed by the same actor-bound verification as any other grant.
func validateInstalledGrant(req grantRequest, active *model.PriceSyncTaskGrant, candidate service.TaskPackageCandidate, listed, bound bool) string {
	if candidate.Source != "installed" {
		if req.TrustInstalled != "" || active != nil && active.Source == "installed" {
			return "outside_grant"
		}
		return ""
	}
	if !listed || !bound || req.Install || req.Bind || req.FirstSale || req.Restore || !validTaskHash(candidate.Digest) ||
		(candidate.Protocol != "openai_video" && candidate.Protocol != "openai_image") {
		return "route_conflict"
	}
	if active != nil {
		if active.Source != "installed" || !active.InitiallyListed || !active.InitiallyBound || active.Digest != candidate.Digest || active.Plugin != candidate.Plugin || active.Version != candidate.Version || active.Protocol != candidate.Protocol {
			return "outside_grant"
		}
		return ""
	}
	if req.TrustInstalled == "" {
		return "installed_review"
	}
	if req.TrustInstalled != candidate.Digest {
		return "outside_grant"
	}
	return ""
}

func taskGrantAllows(r service.TaskPriceResult) bool {
	p, ch := r.Policy, r.Channel
	if p.GrantRevision == 0 {
		return true
	}
	if ch == nil || ch.Status != common.ChannelStatusEnabled || !p.Enabled || p.RequiresReview() || !taskWriteAllowed(r.Input) {
		return false
	}
	g, err := model.TaskGrant(p.Scope)
	now := time.Now().Unix()
	report := currentTaskReport()
	if err != nil || !g.Active(now) || report.CheckedAt < g.CheckedAt || !report.matches(report.Batch, report.CheckedAt) || (g.FollowRatio || g.UntilRevoked) && report.FollowVersion != 1 || g.Revision != p.GrantRevision || g.Decision != "approved" || g.EvidenceID == "" || g.EvidenceID != p.Evidence || g.ChannelID != ch.Id ||
		g.CheckedAt > now+60 || now-g.CheckedAt > 3600 || g.ApprovedPrice != r.PriceHash || g.ApprovedVersion != r.Version || g.ApprovedConfig != taskSettingsRevision() || g.ApprovedRoute != grantRoute(ch) ||
		g.Plugin != p.Plugin || g.Digest != p.Digest || g.Version != p.Version || g.Contract != p.Contract || g.Protocol != p.Protocol || g.Branch != p.Branch ||
		g.Install != p.Install || g.Bind != p.Bind || r.State == "prepare" && !g.Install {
		return false
	}
	if !ch.GetSetting().BindsTaskPlugin(p.Plugin) && (!g.Bind || g.InitiallyBound || p.BoundChannel != 0) {
		return false
	}
	if !slices.Contains(ch.GetModels(), p.ModelName) && (g.InitiallyListed || g.FirstSale == g.Restore || p.VerifiedChannel != 0) {
		return false
	}
	return true
}

var grantCycle = make(chan struct{}, 1)

func scheduleTaskGrants(header taskReportHeader) {
	if !currentTaskReport().matches(header.Batch, header.CheckedAt) {
		return
	}
	select {
	case grantCycle <- struct{}{}:
	default:
		return
	}
	go func() {
		defer func() {
			<-grantCycle
			if recover() != nil {
				common.SysError("task grant cycle interrupted")
			}
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		var grants []model.PriceSyncTaskGrant
		if model.DB.Where("status = ? AND checked_at < ? AND (until_revoked = ? OR expires > ? OR decision <> ?)", "active", header.CheckedAt, true, time.Now().Unix(), "expired").Order("checked_at ASC, scope ASC").Limit(64).Find(&grants).Error != nil {
			common.SysError("cannot read task grants")
			return
		}
		for _, g := range grants {
			if ctx.Err() != nil || !currentTaskReport().matches(header.Batch, header.CheckedAt) {
				return
			}
			liveGrantChecks().process(ctx, header, g)
		}
	}()
}

func scheduledGrantRequest(header taskReportHeader, g model.PriceSyncTaskGrant) grantRequest {
	return grantRequest{TaskComparisonKey: service.TaskComparisonKey{UpstreamID: g.UpstreamID, ChannelID: g.ChannelID, Group: g.GroupName, Model: g.ModelName}, Revision: g.Revision, Batch: header.Batch, CheckedAt: header.CheckedAt, Install: g.Install, Bind: g.Bind, Restore: g.Restore, FirstSale: g.FirstSale}
}

// Run before every automatic mutation. The previous decision only selects
// candidates. It cannot attest to a ledger or catalog that changed since.
func (checks grantChecks) confirmWrite(ctx context.Context, r service.TaskPriceResult, upstreamRatio float64) bool {
	g, err := model.TaskGrant(r.Policy.Scope)
	if err != nil || g.Revision != r.Policy.GrantRevision || g.Decision != "approved" {
		return false
	}
	req := scheduledGrantRequest(currentTaskReport(), g)
	// The middleware owns the config lock. Remote I/O must never prevent an
	// administrator from stopping the service or revoking the grant.
	var v grantPreview
	func() {
		operation_setting.UpstreamPriceSyncConfigWrites.Unlock()
		defer operation_setting.UpstreamPriceSyncConfigWrites.Lock()
		deadline, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		v = checks.assess(deadline, req, g.Actor, &g)
		if deadline.Err() != nil {
			v.Reason = "unavailable"
		}
	}()
	if ctx.Err() != nil || !currentTaskReport().matches(req.Batch, req.CheckedAt) {
		return false
	}
	if v.Reason != "approved" {
		if err := model.InvalidateTaskGrantDecision(g, v.Reason); err != nil {
			common.SysError("task grant recheck not recorded")
		}
		return false
	}
	// Snapshot, route, policy, price, and receipt must still be the ones
	// authorized before we released the lock. Recheck the worker's cost, too.
	if !v.fresh(req) || v.Grant.ApprovedPrice != r.PriceHash || v.Grant.ApprovedVersion != r.Version ||
		v.Grant.ApprovedRoute != g.ApprovedRoute || v.policy.Revision != r.Policy.Revision ||
		v.Grant.EvidenceID != r.Policy.Evidence || r.State != "prepare" && v.ratio != upstreamRatio {
		return false
	}
	next, _, stamp := grantLocal(v.input, v.ratio, false)
	return stamp == v.local && next.State == r.State && next.Plan == r.Plan && taskGrantAllows(next)
}

func (checks grantChecks) process(ctx context.Context, header taskReportHeader, g model.PriceSyncTaskGrant) {
	req := scheduledGrantRequest(header, g)
	v := grantPreview{Reason: "expired"}
	if g.Active(time.Now().Unix()) {
		v = checks.assess(ctx, req, g.Actor, &g)
	}
	operation_setting.UpstreamPriceSyncConfigWrites.Lock()
	defer operation_setting.UpstreamPriceSyncConfigWrites.Unlock()
	if !currentTaskReport().matches(req.Batch, req.CheckedAt) {
		return
	}
	var policy *model.PriceSyncTaskPolicy
	if v.Reason == "approved" {
		if v.fresh(req) {
			g = v.Grant
			policy = &v.policy
		} else {
			v.Reason = "snapshot_changed"
		}
	}
	g.CheckedAt, g.Decision = header.CheckedAt, v.Reason
	if err := model.DecideTaskGrant(g, policy); err != nil {
		common.SysError("task grant decision not committed")
	} else if policy != nil && v.wakeWorker {
		// Wake the regular worker poll only after the decision commits. The poll
		// can never authorize a write; the live checks are repeated at execution.
		taskGrantReady.Add(1)
	}
}
