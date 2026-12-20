package controller

import (
	"context"
	"encoding/hex"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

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
)

func taskFailure(c *gin.Context, status int, code string) {
	c.JSON(status, gin.H{"success": false, "message": code, "code": code})
}

func ListTaskPricePolicies(c *gin.Context) {
	if _, ok := requireBrowserSession(c); !ok {
		return
	}
	var policies []model.PriceSyncTaskPolicy
	if err := model.DB.Order("scope").Find(&policies).Error; err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, policies)
}

// CompareTaskPrices is a root console read. It neither accepts a URL or a
// plugin override nor writes formulas to the persistent worker report.
func CompareTaskPrices(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	if _, ok := requireBrowserSession(c); !ok {
		return
	}
	var key service.TaskComparisonKey
	if common.DecodeJson(http.MaxBytesReader(c.Writer, c.Request.Body, 4096), &key) != nil || !key.Valid() {
		taskFailure(c, http.StatusBadRequest, "INVALID_TASK_COMPARISON")
		return
	}
	result, ok := service.CompareTaskPrices(c.Request.Context(), key)
	if !ok {
		taskFailure(c, http.StatusConflict, "TASK_COMPARISON_UNAVAILABLE")
		return
	}
	common.ApiSuccess(c, result)
}

func validTaskHash(s string) bool {
	_, err := hex.DecodeString(s)
	return len(s) == 64 && err == nil
}

type taskBatchApproval struct {
	Input     service.TaskPriceInput    `json:"input"`
	Version   string                    `json:"version"`
	PriceHash string                    `json:"price_hash"`
	Policy    model.PriceSyncTaskPolicy `json:"policy"`
}

func validTaskIdentity(p model.PriceSyncTaskPolicy) bool {
	return p.ModelName != "" && len(p.ModelName) <= 191 && p.GroupName != "" && len(p.GroupName) <= 191 &&
		!strings.ContainsAny(p.ModelName, ",\r\n") && !strings.Contains(p.ModelName, "::") &&
		p.ModelName == strings.TrimSpace(p.ModelName) && p.Revision >= 0
}

// A batch can only take over existing, independently checked routes. It cannot
// install a plugin, change bindings, select a variant, or replace a policy.
func checkTaskBatch(items []taskBatchApproval) ([]model.PriceSyncTaskPolicy, bool) {
	if len(items) < 2 || len(items) > 20 {
		return nil, false
	}
	first := items[0]
	up, ok := service.TaskSource(first.Input.UpstreamID)
	if !ok || slices.Contains(up.ExcludedGroups, first.Input.Group) || first.Input.Group == "auto" {
		return nil, false
	}
	seen := map[string]bool{}
	names := make([]string, 0, len(items))
	for _, item := range items {
		input, p := item.Input, item.Policy
		if !validTaskIdentity(p) || input.InspectOnly || input.ChannelID <= 0 || len(input.Rules) != 1 ||
			input.ChannelID != first.Input.ChannelID || input.UpstreamID != up.ID || input.Group != first.Input.Group ||
			input.UpstreamID != p.UpstreamID || input.Group != p.GroupName || input.Model != p.ModelName || seen[input.Model] ||
			!p.Enabled || p.Install || p.Bind || p.Revision != 0 || p.BoundChannel != 0 || strings.TrimSpace(p.Evidence) == "" || len(p.Evidence) > 128 ||
			p.Plugin != first.Policy.Plugin || p.Digest != first.Policy.Digest || p.Protocol != first.Policy.Protocol || p.Version != first.Policy.Version {
			return nil, false
		}
		seen[input.Model] = true
		names = append(names, input.Model)
	}
	snapshot, err := model.GetModelPricingSnapshot(names)
	if err != nil {
		return nil, false
	}
	entries := map[string]model.ModelPricingEntry{}
	for _, entry := range snapshot.Entries {
		entries[entry.ModelName] = entry
	}
	policies := make([]model.PriceSyncTaskPolicy, 0, len(items))
	for _, item := range items {
		p := item.Policy
		entry, found := entries[p.ModelName]
		if !found || item.Version != entry.Version {
			return nil, false
		}
		expr, _, valid := billing_setting.ResolveTaskBillingExpr(p.Plugin, p.ModelName, "")
		if !valid || expr == "" || service.TaskDigest(expr) != item.PriceHash || item.Input.Rules[0].Expr != "" {
			return nil, false
		}
		rule := item.Input.Rules[0]
		rule.Expr = expr
		item.Input.Rules = []service.TaskRule{rule}
		r := service.CheckTaskPrice(item.Input, entry)
		if r.Managed || r.State != "approval_required" || !r.PriceCurrent || r.Plugin != p.Plugin || r.SHA256 != p.Digest ||
			r.PluginVersion != p.Version || r.Branch != p.Branch || r.Contracts[p.Branch] != p.Contract ||
			!currentTaskRuntime(r) || r.Protocols[0] != p.Protocol {
			return nil, false
		}
		p.Scope = service.TaskScope(p.UpstreamID, p.GroupName, p.ModelName)
		p.AddressHash = service.TaskDigest(up.BaseURL)
		p.JobState = ""
		overrides, _ := entry.Configured[billing_setting.PluginBillingExprOption].(map[string]any)
		p.LastExpr, _ = overrides[p.Plugin].(string)
		p.OriginalExpr = p.LastExpr
		policies = append(policies, p)
	}
	return policies, true
}

func ApproveTaskPricePolicy(c *gin.Context) {
	if _, ok := requireBrowserSession(c); !ok {
		return
	}
	var body struct {
		model.PriceSyncTaskPolicy
		Batch     string              `json:"batch"`
		CheckedAt int64               `json:"checked_at"`
		ChannelID int                 `json:"channel_id"`
		Items     []taskBatchApproval `json:"items"`
	}
	if common.DecodeJson(http.MaxBytesReader(c.Writer, c.Request.Body, 128*1024), &body) != nil ||
		(body.Items == nil && !validTaskIdentity(body.PriceSyncTaskPolicy)) ||
		(body.Items != nil && (body.ModelName != "" || len(body.Items) < 2 || len(body.Items) > 20)) {
		taskFailure(c, 400, "INVALID_TASK_POLICY")
		return
	}
	req := body.PriceSyncTaskPolicy
	req.Scope = service.TaskScope(req.UpstreamID, req.GroupName, req.ModelName)
	if middleware.RequireSecurityProof(c, service.VerificationOperation{Scope: service.VerificationScopePriceSyncTask}) == nil {
		return
	}
	var inputs []service.TaskPriceInput
	var requested []model.PriceSyncTaskPolicy
	if req.Enabled || body.Items != nil {
		var keys []service.TaskComparisonKey
		if body.Items != nil {
			for _, item := range body.Items {
				requested = append(requested, item.Policy)
				keys = append(keys, service.TaskComparisonKey{UpstreamID: item.Policy.UpstreamID, Group: item.Policy.GroupName, Model: item.Policy.ModelName, ChannelID: item.Input.ChannelID})
			}
		} else {
			requested = []model.PriceSyncTaskPolicy{req}
			keys = []service.TaskComparisonKey{{UpstreamID: req.UpstreamID, Group: req.GroupName, Model: req.ModelName, ChannelID: body.ChannelID}}
		}
		if !currentTaskReport().matches(body.Batch, body.CheckedAt) {
			taskFailure(c, 409, "TASK_POLICY_CHANGED")
			return
		}
		var ok bool
		inputs, ok = service.LiveTaskInputs(c.Request.Context(), keys)
		if !ok {
			taskFailure(c, 409, "TASK_POLICY_CHANGED")
			return
		}
	}
	operation_setting.UpstreamPriceSyncConfigWrites.Lock()
	defer operation_setting.UpstreamPriceSyncConfigWrites.Unlock()
	if len(inputs) > 0 {
		report := currentTaskReport()
		if !report.matches(body.Batch, body.CheckedAt) || !reviewMatchesReport(report, inputs, requested, body.Items != nil) {
			taskFailure(c, 409, "TASK_POLICY_CHANGED")
			return
		}
	}
	if body.Items != nil {
		policies, ok := checkTaskBatch(body.Items)
		if !ok || model.CreatePriceSyncTaskPolicies(policies) != nil {
			taskFailure(c, 409, "TASK_POLICY_CHANGED")
			return
		}
		for _, policy := range policies {
			recordManageAudit(c, "price_sync.task_policy", map[string]any{"scope": policy.Scope, "enabled": true, "plugin": policy.Plugin, "version": policy.Version, "batch_size": len(policies)})
		}
		common.ApiSuccess(c, gin.H{"approved": len(policies)})
		return
	}
	saved, err := model.GetPriceSyncTaskPolicy(req.Scope)
	if err != nil || req.Revision != saved.Revision {
		taskFailure(c, 409, "TASK_POLICY_CHANGED")
		return
	}
	if !req.Enabled {
		if saved.Scope == "" {
			taskFailure(c, 400, "INVALID_TASK_POLICY")
			return
		}
		req = saved
		req.Enabled = false
	} else {
		up, found := service.TaskSource(req.UpstreamID)
		if !found || slices.Contains(up.ExcludedGroups, req.GroupName) || !validTaskHash(req.Contract) || !validTaskHash(req.Digest) || req.Plugin == "" || len(req.Plugin) > 30 ||
			strings.ContainsAny(req.Plugin, ":/\\ \r\n") || len(req.Branch) > 128 || req.Version == "" || len(req.Version) > 64 ||
			req.Protocol == "" || len(req.Protocol) > 48 || strings.TrimSpace(req.Evidence) == "" || len(req.Evidence) > 128 {
			taskFailure(c, 400, "INVALID_TASK_POLICY")
			return
		}
		req.AddressHash = service.TaskDigest(up.BaseURL)
		req.Digest = strings.ToLower(req.Digest)
		req.LeaseUntil = 0
		req.JobState = ""
		req.BoundChannel = 0
		req.VerifiedChannel = 0
		snapshot, err := model.GetModelPricingSnapshot([]string{req.ModelName})
		if err != nil || len(snapshot.Entries) != 1 {
			taskFailure(c, 503, "TASK_SNAPSHOT_UNAVAILABLE")
			return
		}
		if !validSingleReview(service.CheckTaskPrice(inputs[0], snapshot.Entries[0]), req) {
			taskFailure(c, 409, "TASK_POLICY_CHANGED")
			return
		}
		overrides, _ := snapshot.Entries[0].Configured[billing_setting.PluginBillingExprOption].(map[string]any)
		req.LastExpr, _ = overrides[req.Plugin].(string)
		req.OriginalExpr = req.LastExpr
		if saved.Plugin == req.Plugin {
			req.OriginalExpr = saved.OriginalExpr
		}
	}
	if err := model.SavePriceSyncTaskPolicy(req); err != nil {
		taskFailure(c, 409, "TASK_POLICY_CHANGED")
		return
	}
	recordManageAudit(c, "price_sync.task_policy", map[string]any{"scope": req.Scope, "enabled": req.Enabled, "plugin": req.Plugin, "version": req.Version})
	common.ApiSuccess(c, gin.H{"revision": req.Revision + 1})
}

func currentTaskRuntime(r service.TaskPriceResult) bool {
	return len(r.Protocols) == 1 && taskRuntimeMatches(model.PriceSyncTaskPolicy{
		Plugin: r.Plugin, Version: r.PluginVersion, Digest: r.SHA256,
		ModelName: r.Input.Model, Protocol: r.Protocols[0],
	})
}

func CheckTaskPrices(c *gin.Context) {
	var req struct {
		Items []service.TaskPriceInput `json:"items"`
	}
	if common.DecodeJson(http.MaxBytesReader(c.Writer, c.Request.Body, 1024*1024), &req) != nil || len(req.Items) == 0 || len(req.Items) > 12 {
		taskFailure(c, 400, "INVALID_TASK_BATCH")
		return
	}
	var names []string
	for _, item := range req.Items {
		names = append(names, item.Model)
	}
	snapshot, err := model.GetModelPricingSnapshot(names)
	if err != nil {
		taskFailure(c, 503, "TASK_SNAPSHOT_UNAVAILABLE")
		return
	}
	entries := map[string]model.ModelPricingEntry{}
	for _, entry := range snapshot.Entries {
		entries[entry.ModelName] = entry
	}
	results := make([]service.TaskPriceResult, 0, len(req.Items))
	for _, item := range req.Items {
		r := service.CheckTaskPrice(item, entries[item.Model])
		if r.Managed && r.SHA256 != "" && !taskRuntimeMatches(r.Policy) && r.State != "verification_required" {
			r.State = "unknown"
			r.Unsafe = false
		}
		if r.PriceCurrent && !currentTaskRuntime(r) {
			r.PriceCurrent = false
			r.State = "unknown"
		}
		results = append(results, r)
	}
	common.ApiSuccess(c, gin.H{"items": results})
}

type taskWriteRequest struct {
	Item            service.TaskPriceInput `json:"item"`
	Plan            string                 `json:"plan"`
	Stage           string                 `json:"stage"`
	ExpectedVersion string                 `json:"expected_version"`
	TargetRatio     float64                `json:"target_ratio"`
	UpstreamRatio   float64                `json:"upstream_ratio"`
}

func taskWriteAllowed(item service.TaskPriceInput) bool {
	if item.InspectOnly {
		return false
	}
	common.OptionMapRWMutex.RLock()
	enabled := common.OptionMap[operation_setting.UpstreamPriceSyncEnabledOptionKey] == "true" && common.OptionMap[operation_setting.UpstreamPriceSyncLockedOptionKey] == "false"
	common.OptionMapRWMutex.RUnlock()
	if !enabled {
		return false
	}
	up, ok := service.TaskSource(item.UpstreamID)
	if !ok {
		return false
	}
	if item.ChannelID == 0 {
		return up.AutoCreate && !slices.Contains(up.ExcludedGroups, item.Group) && item.Group != "auto"
	}
	return slices.ContainsFunc(operation_setting.UpstreamPriceSyncChannels(), func(b operation_setting.UpstreamPriceSyncChannel) bool {
		return b.ChannelID == item.ChannelID && b.UpstreamGroup == item.Group && b.AutoApply && (b.UpstreamID == item.UpstreamID || b.UpstreamID == "")
	})
}

func taskRatioAllowed(req taskWriteRequest, current float64) bool {
	up, ok := service.TaskSource(req.Item.UpstreamID)
	if !ok || req.UpstreamRatio <= 0 || req.TargetRatio <= 0 || current < req.TargetRatio {
		return false
	}
	common.OptionMapRWMutex.RLock()
	markup, _ := strconv.ParseFloat(common.OptionMap[operation_setting.UpstreamPriceSyncDefaultMarkupOptionKey], 64)
	limit, _ := strconv.ParseFloat(common.OptionMap[operation_setting.UpstreamPriceSyncMaxRatioOptionKey], 64)
	common.OptionMapRWMutex.RUnlock()
	if markup == 0 {
		markup = 1.3
	}
	for _, b := range operation_setting.UpstreamPriceSyncChannels() {
		if b.ChannelID != req.Item.ChannelID {
			continue
		}
		if b.Markup > 0 {
			markup = b.Markup
		}
		if b.MaxRatio > 0 {
			limit = b.MaxRatio
		}
		break
	}
	if up.Markup != nil {
		markup = *up.Markup
	}
	if up.MaxRatio != nil {
		limit = *up.MaxRatio
	}
	// The service rounds upwards to 4 decimals. Allow only floating-point noise.
	delta := req.TargetRatio - req.UpstreamRatio*markup
	return markup >= 1 && markup <= operation_setting.UpstreamPriceSyncMaxMarkup && delta >= -1e-10 && delta < 0.0001+1e-10 &&
		math.Abs(req.TargetRatio*10000-math.Round(req.TargetRatio*10000)) < 1e-7 && (limit == 0 || req.TargetRatio <= limit)
}

func checkedTaskWrite(c *gin.Context, prepare bool) (service.TaskPriceResult, bool) {
	var req taskWriteRequest
	var zero service.TaskPriceResult
	if !middleware.PriceSyncWriteLocked(c) || common.DecodeJson(http.MaxBytesReader(c.Writer, c.Request.Body, 100*1024), &req) != nil ||
		!taskWriteAllowed(req.Item) || (prepare && req.Stage != "prepare") || (!prepare && req.Stage != "price" && req.Stage != "publish") {
		taskFailure(c, 403, "TASK_WRITE_NOT_ALLOWED")
		return zero, false
	}
	snapshot, err := model.GetModelPricingSnapshot([]string{req.Item.Model})
	if err != nil {
		taskFailure(c, 503, "TASK_SNAPSHOT_UNAVAILABLE")
		return zero, false
	}
	r := service.CheckTaskPrice(req.Item, snapshot.Entries[0])
	if !r.Managed || r.State != req.Stage || r.Plan == "" || r.Plan != req.Plan || req.ExpectedVersion != r.Version {
		taskFailure(c, 409, "TASK_PLAN_CHANGED")
		return zero, false
	}
	if !prepare {
		if r.Channel == nil {
			taskFailure(c, 409, "TASK_CHANNEL_CHANGED")
			return zero, false
		}
		current, ok := ratio_setting.GetGroupRatioCopy()[r.Channel.Group]
		if !ok || !taskRatioAllowed(req, current) {
			taskFailure(c, 409, "TASK_RATIO_PENDING")
			return zero, false
		}
	}
	return r, true
}

func taskRuntimeMatches(p model.PriceSyncTaskPolicy) bool {
	taskPluginSyncState.Lock()
	defer taskPluginSyncState.Unlock()
	return taskRuntimeMatchesLocked(p)
}

func taskRuntimeMatchesLocked(p model.PriceSyncTaskPolicy) bool {
	generation := jsplugin.DefaultRegistry.Generation()
	if !service.TaskSubmitRouteReady(generation, p.Plugin, p.ModelName, p.Protocol) {
		return false
	}
	plugin, ready := generation.Get(p.Plugin)
	if !ready || plugin.Meta.Version != p.Version || len(taskPluginSkippedRoutes(p.Plugin, p.Version)) > 0 {
		return false
	}
	if jsplugin.DefaultRegistry.ActiveOverridePlugins()[p.Plugin] != nil {
		return taskPluginSyncState.hashes[p.Plugin] == p.Digest
	}
	digest, err := service.TaskPluginDigest(plugin)
	return err == nil && digest == p.Digest && taskPluginHasFactory(p.Plugin)
}

// Enabling a previously disabled channel must not bypass the publish step
// through the legacy status endpoint.
func canEnableTaskChannel(id int) bool {
	ch, err := model.GetChannelById(id, false)
	if err != nil {
		return false
	}
	var policies []model.PriceSyncTaskPolicy
	if err := model.DB.Where("model_name IN ?", ch.GetModels()).Find(&policies).Error; err != nil {
		return false
	}
	if len(policies) == 0 {
		return true
	}
	bound := ch.GetSetting()
	for _, p := range policies {
		if p.VerifiedChannel != id {
			for _, b := range operation_setting.UpstreamPriceSyncChannels() {
				if b.ChannelID == id && b.UpstreamGroup == p.GroupName && (b.UpstreamID == p.UpstreamID || b.UpstreamID == "") {
					return false
				}
			}
			continue
		}
		up, ok := service.TaskSource(p.UpstreamID)
		input := service.TaskPriceInput{ChannelID: id, UpstreamID: p.UpstreamID, Group: p.GroupName, Model: p.ModelName}
		if !ok || !p.Enabled || p.RequiresReview() || (p.BoundChannel != 0 && p.BoundChannel != id) ||
			ch.Type != constant.ChannelTypeNewAPI || !taskWriteAllowed(input) || !service.TaskChannelMatches(input, up, ch) ||
			p.AddressHash != service.TaskDigest(up.BaseURL) || !bound.BindsTaskPlugin(p.Plugin) || !taskRuntimeMatches(p) {
			return false
		}
		expression, override, ok := billing_setting.ResolveTaskBillingExpr(p.Plugin, p.ModelName, "")
		if !ok || !override || expression == "" || expression != p.LastExpr {
			return false
		}
	}
	return true
}

func ApplyTaskPrice(c *gin.Context) {
	r, ok := checkedTaskWrite(c, false)
	if !ok {
		return
	}
	taskPluginSyncState.Lock()
	defer taskPluginSyncState.Unlock()
	if !taskRuntimeMatchesLocked(r.Policy) {
		taskFailure(c, 409, "TASK_RUNTIME_CHANGED")
		return
	}
	var err error
	if r.State == "price" {
		err = model.ApplyPriceSyncTaskPrice(r.Policy, r.Change, r.Rule.Expr)
	} else {
		err = model.PublishPriceSyncTask(r.Policy, r.Channel, r.Version, func(ch *model.Channel) error {
			return validateChannel(ch, false)
		})
	}
	if err != nil {
		taskFailure(c, 409, "TASK_APPLY_FAILED")
		return
	}
	recordManageAudit(c, "price_sync.task_apply", map[string]any{"scope": r.Policy.Scope, "stage": r.State, "channel": r.Channel.Id})
	common.ApiSuccess(c, gin.H{"stage": r.State})
}

var priceSyncInstallSlots = make(chan struct{}, 2)

func taskSettingsRevision() string {
	common.OptionMapRWMutex.RLock()
	defer common.OptionMapRWMutex.RUnlock()
	return operation_setting.UpstreamPriceSyncConfigRevision()
}

func PrepareTaskPlugin(c *gin.Context) {
	r, ok := checkedTaskWrite(c, true)
	if !ok {
		return
	}
	p := r.Policy
	select {
	case priceSyncInstallSlots <- struct{}{}:
	default:
		common.ApiSuccess(c, gin.H{"state": "pending"})
		return
	}
	claimed, err := model.ClaimPriceSyncInstall(p)
	if err != nil || !claimed {
		<-priceSyncInstallSlots
	}
	if err != nil {
		taskFailure(c, 503, "TASK_QUEUE_UNAVAILABLE")
		return
	}
	if claimed {
		recordManageAudit(c, "price_sync.task_prepare", map[string]any{"scope": p.Scope, "plugin": p.Plugin, "version": p.Version})
		revision := taskSettingsRevision()
		go func() {
			defer func() { <-priceSyncInstallSlots }()
			runPriceSyncInstall(p, r.Rule, r.Input, revision)
		}()
	}
	common.ApiSuccess(c, gin.H{"state": "pending"})
}

func runPriceSyncInstall(p model.PriceSyncTaskPolicy, rule service.TaskRule, item service.TaskPriceInput, revision string) {
	status := "install_failed"
	defer func() {
		if recover() != nil {
			status = "install_failed"
		}
		if err := model.FinishPriceSyncInstall(p, status); err != nil {
			common.SysError("price sync plugin status update failed")
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	plugin, err := service.DownloadTaskRelease(ctx, p, rule)
	if err != nil {
		status = "download_or_validation_failed"
		return
	}
	operation_setting.UpstreamPriceSyncConfigWrites.Lock()
	defer operation_setting.UpstreamPriceSyncConfigWrites.Unlock()
	up, ok := service.TaskSource(p.UpstreamID)
	if !ok || !taskWriteAllowed(item) || taskSettingsRevision() != revision || p.AddressHash != service.TaskDigest(up.BaseURL) || taskPluginHasFactory(p.Plugin) {
		status = "approval_changed"
		return
	}
	snapshot, err := model.GetModelPricingSnapshot([]string{item.Model})
	if err != nil {
		return
	}
	before := service.CheckTaskPrice(item, snapshot.Entries[0])
	if before.State != "prepare" || before.Policy.Revision != p.Revision || before.Policy.Scope != p.Scope {
		status = "approval_changed"
		return
	}
	refs, inFlight, err := model.GetTaskPluginUsage(p.Plugin)
	if err != nil || len(refs) > 0 || inFlight > 0 {
		status = "route_conflict"
		return
	}
	if _, err = service.ValidateTaskRelease(p, rule, []byte(plugin.Source)); err != nil {
		status = "route_conflict"
		return
	}
	if err := model.InsertPriceSyncPlugin(p, plugin); err != nil {
		return
	}
	status = "reload_failed"
	if err := SyncTaskPluginsOnceContext(ctx); err == nil {
		actual := service.CheckTaskPrice(item, snapshot.Entries[0])
		if actual.SHA256 == p.Digest && actual.PluginVersion == p.Version && taskRuntimeMatches(p) {
			status = "installed"
			return
		}
	}
	if err := model.QuarantinePriceSyncPlugin(plugin); err == nil {
		_ = SyncTaskPluginsOnceContext(context.Background())
	}
}

func reviewMatchesReport(report taskReportHeader, inputs []service.TaskPriceInput, policies []model.PriceSyncTaskPolicy, batch bool) bool {
	if len(inputs) == 0 || len(inputs) != len(policies) {
		return false
	}
	type diagnostic struct {
		service.TaskComparisonKey
		InspectOnly  bool              `json:"inspect_only"`
		State        string            `json:"state"`
		Contracts    map[string]string `json:"contracts"`
		Hashes       map[string]string `json:"rule_hashes"`
		PriceCurrent bool              `json:"price_current"`
	}
	rows := make(map[service.TaskComparisonKey]diagnostic)
	for _, raw := range report.Rows {
		var row diagnostic
		if common.Unmarshal(raw, &row) != nil {
			return false
		}
		if _, duplicate := rows[row.TaskComparisonKey]; duplicate {
			return false
		}
		rows[row.TaskComparisonKey] = row
	}
	for i, input := range inputs {
		p := policies[i]
		row, ok := rows[service.TaskComparisonKey{UpstreamID: p.UpstreamID, Group: p.GroupName, ChannelID: input.ChannelID, Model: p.ModelName}]
		if !ok || row.InspectOnly || row.Contracts[p.Branch] == "" || row.Contracts[p.Branch] != p.Contract ||
			len(row.Hashes) != len(input.Rules) || (batch && (row.State != "approval_required" || !row.PriceCurrent || len(input.Rules) != 1)) {
			return false
		}
		for _, rule := range input.Rules {
			if row.Hashes[rule.Branch] != service.TaskDigest(rule.Expr) {
				return false
			}
		}
		if batch {
			snap, err := model.GetModelPricingSnapshot([]string{input.Model})
			if err != nil || len(snap.Entries) != 1 {
				return false
			}
			current := service.CheckTaskPrice(input, snap.Entries[0])
			if current.State != "approval_required" || !current.PriceCurrent || current.Contracts[p.Branch] != p.Contract || current.Branch != p.Branch {
				return false
			}
		}
	}
	return true
}

func validSingleReview(r service.TaskPriceResult, p model.PriceSyncTaskPolicy) bool {
	if r.Contracts[p.Branch] == "" || r.Contracts[p.Branch] != p.Contract || len(r.BranchIssues[p.Branch]) > 0 || r.Input.InspectOnly {
		return false
	}
	if r.Input.ChannelID == 0 && !p.Bind {
		return false
	}
	switch r.State {
	case "approval_required":
		if r.Channel != nil && (!r.PriceCurrent || !currentTaskRuntime(r)) {
			return false
		}
	case "binding_required":
		if !p.Bind {
			return false
		}
	case "plugin_missing":
		return p.Install && p.Bind
	case "branch_ambiguous":
		if len(r.Input.Rules) < 2 || len(r.BranchIssues[p.Branch]) != 0 {
			return false
		}
	case "verification_required", "stopped", "synced", "candidate", "publish", "price", "prepare":
		if !r.Managed {
			return false
		}
		if r.SHA256 == "" {
			return r.Policy.Plugin == p.Plugin && r.Policy.Version == p.Version && r.Policy.Digest == p.Digest && r.Policy.Protocol == p.Protocol
		}
	default:
		return false
	}
	return r.Plugin == p.Plugin && r.PluginVersion == p.Version && r.SHA256 == p.Digest && slices.Contains(r.Protocols, p.Protocol)
}
