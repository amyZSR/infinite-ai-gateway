package service

import (
	"context"
	"encoding/json"
	"math"
	"slices"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
)

// Classify accepted expressions by the facts they actually read. An optional
// schema can list fields even for a literal per-request price.
func taskBillingKinds(rules []TaskRule, contracts map[string]string) []string {
	var kinds []string
	if len(rules) > 1 {
		kinds = append(kinds, "multiple")
	}
	for _, rule := range rules {
		kind := "unknown"
		if contracts[rule.Branch] != "" {
			kind = "per_call"
			if len(billingexpr.UsedUsageKeys(rule.Expr)) > 0 {
				kind = "usage"
			}
		}
		if !slices.Contains(kinds, kind) {
			kinds = append(kinds, kind)
		}
	}
	return kinds
}

type TaskComparisonKey struct {
	UpstreamID string `json:"upstream_id"`
	ChannelID  int    `json:"channel_id"`
	Group      string `json:"group"`
	Model      string `json:"model"`
}

func (k TaskComparisonKey) Valid() bool {
	return operation_setting.ValidUpstreamPriceSyncID(k.UpstreamID) && k.ChannelID >= 0 &&
		k.Group != "" && k.Group != "auto" && len(k.Group) <= 191 && strings.TrimSpace(k.Group) == k.Group &&
		k.Model != "" && len(k.Model) <= 191 && strings.TrimSpace(k.Model) == k.Model &&
		!strings.ContainsAny(k.Model+k.Group, ",\r\n") && !strings.Contains(k.Model, "::")
}

type TaskFormula struct {
	Branch string `json:"branch"`
	Expr   string `json:"expr"`
}

type TaskExample struct {
	Tier      string   `json:"tier"`
	Base      float64  `json:"base"`
	Upstream  float64  `json:"upstream"`
	Current   *float64 `json:"current,omitempty"`
	Projected float64  `json:"projected"`
}

type TaskPriceComparison struct {
	Key           TaskComparisonKey                    `json:"key"`
	Fields        map[string]jsplugin.UsageFieldSchema `json:"fields,omitempty"`
	Example       *TaskExample                         `json:"example,omitempty"`
	TargetRatio   *float64                             `json:"target_ratio,omitempty"`
	Upstream      []TaskFormula                        `json:"upstream"`
	UpstreamRatio float64                              `json:"upstream_ratio"`
	LocalRatio    *float64                             `json:"local_ratio,omitempty"`
	Plugin        string                               `json:"plugin,omitempty"`
	LocalExpr     string                               `json:"local_expr,omitempty"`
	Override      bool                                 `json:"override"`
	State         string                               `json:"state"`
}

func CompareTaskPrices(ctx context.Context, key TaskComparisonKey) (TaskPriceComparison, bool) {
	return compareTaskPrices(ctx, key, readPriceSyncURL)
}

func compareTaskPrices(ctx context.Context, key TaskComparisonKey, read priceSyncReader) (TaskPriceComparison, bool) {
	var result TaskPriceComparison
	if !key.Valid() {
		return result, false
	}
	up, ok := TaskSource(key.UpstreamID)
	if !ok {
		return result, false
	}
	input := TaskPriceInput{UpstreamID: up.ID, Group: key.Group, ChannelID: key.ChannelID, Model: key.Model, InspectOnly: true}
	requireAccount := false
	if key.ChannelID > 0 {
		ch, err := model.GetChannelById(key.ChannelID, false)
		if err != nil || !TaskChannelMatches(input, up, ch) {
			return result, false
		}
		requireAccount = slices.ContainsFunc(operation_setting.UpstreamPriceSyncChannels(), func(b operation_setting.UpstreamPriceSyncChannel) bool {
			return b.ChannelID == key.ChannelID && b.AutoCreated
		})
	}
	catalog, account, ok := readPriceSyncCatalog(ctx, up, requireAccount, read)
	if !ok {
		return result, false
	}
	// A group or binding may have changed while waiting for the upstream.
	current, ok := TaskSource(key.UpstreamID)
	if !ok || current.BaseURL != up.BaseURL || current.UserID != up.UserID {
		return result, false
	}
	item, ratio, ok := comparisonModel(catalog, account, key)
	if !ok {
		return result, false
	}
	result.Key = key
	result.UpstreamRatio = ratio
	input, ok = taskInputForReview(input, item)
	if !ok {
		return TaskPriceComparison{}, false
	}
	if len(input.Rules) == 1 {
		rule := input.Rules[0]
		result.Fields = make(map[string]jsplugin.UsageFieldSchema)
		for name := range billingexpr.UsedUsageKeys(rule.Expr) {
			field := rule.Fields[name]
			result.Fields[name] = jsplugin.UsageFieldSchema{Type: field.Type, Unit: field.Unit, Enum: field.Enum}
		}
	}
	for _, rule := range input.Rules {
		result.Upstream = append(result.Upstream, TaskFormula{Branch: rule.Branch, Expr: rule.Expr})
	}
	snapshot, err := model.GetModelPricingSnapshot([]string{key.Model})
	if err != nil || len(snapshot.Entries) != 1 {
		return TaskPriceComparison{}, false
	}
	checked := CheckTaskPrice(input, snapshot.Entries[0])
	if key.ChannelID > 0 {
		if checked.Channel == nil {
			return TaskPriceComparison{}, false
		}
		if ratio, exists := ratio_setting.GetGroupRatioCopy()[checked.Channel.GetGroups()[0]]; exists {
			result.LocalRatio = &ratio
		}
	}
	result.State = checked.State
	result.Plugin = checked.Plugin
	// Never select a plugin from the upstream's branch order. When no route
	// can be resolved, a model default is only a reference for the operator.
	expr, override, exists := billing_setting.ResolveTaskBillingExpr(checked.Plugin, key.Model, "")
	if exists {
		relays := false
		if p, found := jsplugin.DefaultRegistry.Generation().Get(checked.Plugin); found {
			relays = p.Meta.RelaysModel(key.Model)
		}
		if billing_setting.TaskPriceExpr(expr, override, relays) {
			result.LocalExpr = expr
			result.Override = override
		}
	}
	return result, true
}

// Calculate only the server-resolved rule. No client expression, channel
// credential, model request, wallet or ledger is involved in a quote.
func (c TaskPriceComparison) Estimate(facts map[string]any) *TaskExample {
	if len(c.Upstream) != 1 || c.LocalRatio == nil || len(c.Fields) != len(facts) || len(facts) > 64 || common.QuotaPerUnit <= 0 {
		return nil
	}
	for key, f := range c.Fields {
		value, ok := facts[key]
		if !ok {
			return nil
		}
		if len(f.Enum) > 0 {
			v, ok := value.(string)
			if !ok || !slices.Contains(f.Enum, v) {
				return nil
			}
			continue
		}
		n, ok := value.(float64)
		if !ok || f.Type != "number" || !(n > 0) || math.IsInf(n, 0) {
			return nil
		}
		switch f.Unit {
		case "second":
			if n > relaycommon.MaxTaskDurationSeconds {
				return nil
			}
		case "count":
			if n > dto.MaxImageN || n != math.Trunc(n) {
				return nil
			}
		case "token", "credit":
			if n > math.MaxInt32 || f.Unit == "token" && n != math.Trunc(n) {
				return nil
			}
		default:
			return nil
		}
	}
	calc := func(expr string, ratio float64) (billingexpr.TieredResult, bool) {
		if expr == "" || !(ratio > 0) || math.IsInf(ratio, 0) || billingexpr.UsesChatQuantities(expr) || strings.Contains(expr, "|||") {
			return billingexpr.TieredResult{}, false
		}
		for field := range billingexpr.UsedUsageKeys(expr) {
			if _, ok := facts[field]; !ok {
				return billingexpr.TieredResult{}, false
			}
		}
		snap := &billingexpr.BillingSnapshot{TaskUsageBilling: true, ExprString: expr, ExprHash: billingexpr.ExprHashString(expr), ExprVersion: billingexpr.ExprVersion(expr), QuotaPerUnit: common.QuotaPerUnit, GroupRatio: ratio}
		result, _, err := EvaluateTaskCompletionUsage(snap, facts)
		return result, err == nil && result.Clamp == nil && result.ActualQuotaAfterGroup >= 0
	}
	remote, ok := calc(c.Upstream[0].Expr, c.UpstreamRatio)
	if !ok {
		return nil
	}
	target := *c.LocalRatio
	if c.TargetRatio != nil {
		target = *c.TargetRatio
	}
	next, ok := calc(c.Upstream[0].Expr, target)
	if !ok {
		return nil
	}
	example := &TaskExample{Tier: remote.MatchedTier, Base: remote.ActualQuotaBeforeGroup / common.QuotaPerUnit, Upstream: float64(remote.ActualQuotaAfterGroup) / common.QuotaPerUnit, Projected: float64(next.ActualQuotaAfterGroup) / common.QuotaPerUnit}
	if current, ok := calc(c.LocalExpr, *c.LocalRatio); ok {
		value := float64(current.ActualQuotaAfterGroup) / common.QuotaPerUnit
		example.Current = &value
	}
	return example
}

// Limit the response to the requested model. Account visibility and cost
// take precedence over the public ratio, just as in the sync worker.
func comparisonModel(catalog, account []byte, key TaskComparisonKey) (model.Pricing, float64, bool) {
	var body struct {
		Success bool                `json:"success"`
		Ratios  map[string]*float64 `json:"group_ratio"`
		Data    []json.RawMessage   `json:"data"`
	}
	if common.Unmarshal(catalog, &body) != nil || !body.Success || body.Ratios == nil {
		return model.Pricing{}, 0, false
	}
	ratio := body.Ratios[key.Group]
	if account != nil {
		var raw struct {
			Success bool                       `json:"success"`
			Data    map[string]json.RawMessage `json:"data"`
		}
		var info struct {
			Ratio *float64 `json:"ratio"`
		}
		if common.Unmarshal(account, &raw) != nil || !raw.Success || common.Unmarshal(raw.Data[key.Group], &info) != nil {
			return model.Pricing{}, 0, false
		}
		ratio = info.Ratio
	}
	if ratio == nil || *ratio < 0 {
		return model.Pricing{}, 0, false
	}
	var match *model.Pricing
	// Other plugins may use different metadata. Decode only the chosen
	// model in full, still rejecting duplicate names in the catalog.
	for _, raw := range body.Data {
		var header struct {
			ModelName string `json:"model_name"`
		}
		if common.Unmarshal(raw, &header) != nil {
			return model.Pricing{}, 0, false
		}
		if header.ModelName != key.Model {
			continue
		}
		if match != nil || common.Unmarshal(raw, &match) != nil || match == nil ||
			!slices.Contains(match.EnableGroup, key.Group) || len(match.BillingPluginVariants) > 32 {
			return model.Pricing{}, 0, false
		}
	}
	if match == nil {
		return model.Pricing{}, 0, false
	}
	return *match, *ratio, true
}

func taskInputForReview(input TaskPriceInput, item model.Pricing) (TaskPriceInput, bool) {
	input.Ordinary = item.OrdinaryPricing
	// The worker sends [] even when there are no endpoints. The serialized
	// value is part of the approval contract, so nil would change its hash.
	input.Endpoints = make([]string, 0, len(item.SupportedEndpointTypes))
	for _, e := range item.SupportedEndpointTypes {
		input.Endpoints = append(input.Endpoints, string(e))
	}
	slices.Sort(input.Endpoints)
	input.Endpoints = slices.Compact(input.Endpoints)
	if len(item.BillingPluginVariants) == 0 {
		input.Rules = []TaskRule{{Mode: item.BillingMode, Expr: item.BillingExpr, Fields: item.BillingUsageSchema}}
	} else {
		for _, v := range item.BillingPluginVariants {
			if strings.TrimSpace(v.PluginKey) == "" {
				return TaskPriceInput{}, false
			}
			input.Rules = append(input.Rules, TaskRule{Branch: v.PluginKey, Mode: v.BillingMode, Expr: v.BillingExpr, Fields: v.BillingUsageSchema})
		}
	}
	seen := map[string]bool{}
	for _, rule := range input.Rules {
		if seen[rule.Branch] || len(rule.Branch) > 128 || len(rule.Expr) > 16384 || len(rule.Fields) > 64 {
			return TaskPriceInput{}, false
		}
		seen[rule.Branch] = true
	}

	return input, true
}

// Read a single account-visible catalog per approval, before taking the
// configuration write lock. Callers revalidate the revision under the lock.
func LiveTaskInputs(ctx context.Context, keys []TaskComparisonKey) ([]TaskPriceInput, string) {
	if len(keys) == 0 || len(keys) > 20 {
		return nil, "TASK_BATCH_INVALID"
	}
	first := keys[0]
	up, ok := TaskSource(first.UpstreamID)
	if !ok || slices.Contains(up.ExcludedGroups, first.Group) || !first.Valid() {
		return nil, "TASK_CHANNEL_CHANGED"
	}
	bindings := operation_setting.UpstreamPriceSyncChannels()
	requireAccount := slices.ContainsFunc(bindings, func(b operation_setting.UpstreamPriceSyncChannel) bool {
		return b.ChannelID == first.ChannelID && b.AutoCreated
	})
	catalog, account, ok := readPriceSyncCatalog(ctx, up, requireAccount, readPriceSyncURL)
	if !ok {
		return nil, "TASK_UPSTREAM_UNAVAILABLE"
	}
	inputs := make([]TaskPriceInput, 0, len(keys))
	for _, key := range keys {
		if !key.Valid() || key.UpstreamID != up.ID || key.ChannelID != first.ChannelID || key.Group != first.Group {
			return nil, "TASK_BATCH_INVALID"
		}
		item, _, ok := comparisonModel(catalog, account, key)
		if !ok {
			return nil, "TASK_MODEL_UNAVAILABLE"
		}
		input, ok := taskInputForReview(TaskPriceInput{UpstreamID: up.ID, Group: key.Group, ChannelID: key.ChannelID, Model: key.Model}, item)
		if !ok {
			return nil, "TASK_RULE_CHANGED"
		}
		inputs = append(inputs, input)
	}
	return inputs, ""
}

// Read the ratio and rule from the same authenticated catalog.
func LiveGrantInput(ctx context.Context, key TaskComparisonKey) (TaskPriceInput, float64, bool) {
	var empty TaskPriceInput
	up, ok := TaskSource(key.UpstreamID)
	if !ok || key.ChannelID <= 0 || !key.Valid() || slices.Contains(up.ExcludedGroups, key.Group) {
		return empty, 0, false
	}
	bindings := operation_setting.UpstreamPriceSyncChannels()
	count := 0
	requireAccount := false
	for _, b := range bindings {
		if b.ChannelID == key.ChannelID || b.UpstreamGroup == key.Group && (b.UpstreamID == key.UpstreamID || b.UpstreamID == "") {
			if b.ChannelID != key.ChannelID || b.UpstreamGroup != key.Group || b.UpstreamID != key.UpstreamID || !b.AutoApply {
				return empty, 0, false
			}
			requireAccount = b.AutoCreated
			count++
		}
	}
	if count != 1 {
		return empty, 0, false
	}
	catalog, account, ok := readPriceSyncCatalog(ctx, up, requireAccount, readPriceSyncURL)
	if !ok {
		return empty, 0, false
	}
	item, ratio, ok := comparisonModel(catalog, account, key)
	if !ok || ratio <= 0 {
		return empty, 0, false
	}
	input, ok := taskInputForReview(TaskPriceInput{UpstreamID: key.UpstreamID, ChannelID: key.ChannelID, Group: key.Group, Model: key.Model}, item)
	return input, ratio, ok
}
