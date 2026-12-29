package service

import (
	"context"
	"math"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
)

// A switched credential, group or upstream must never inherit a receipt.
func TaskBindingHash(channel int) string {
	var hash string
	for _, b := range operation_setting.UpstreamPriceSyncChannels() {
		if b.ChannelID != channel {
			continue
		}
		if hash != "" {
			return ""
		}
		hash = TaskDigest([]any{channel, b.UpstreamID, b.UpstreamGroup})
	}
	return hash
}

// A historical credential may be used only while it is still the single
// configured relay key. Never send a retired key through a new proxy.
func TaskCredentialHash(channel int) string {
	ch, err := model.GetChannelById(channel, true)
	if err != nil || ch.Key == "" || ch.ChannelInfo.IsMultiKey || len(ch.GetKeys()) != 1 {
		return ""
	}
	return TaskDigest(ch.Key)
}

// Capture the exact submit route and plugin generation. Never contact a
// provider on the submit path and never use an administrator-entered reference.
func NewSettlementOrigin(info *relaycommon.RelayInfo, plugin *jsplugin.LoadedPlugin, header http.Header, path, request string) *model.TaskSettlementOrigin {
	if info == nil || plugin == nil || info.ChannelMeta == nil || info.ChannelType != constant.ChannelTypeNewAPI || info.TieredBillingSnapshot == nil ||
		!info.TieredBillingSnapshot.TaskUsageBilling || info.OriginModelName != info.UpstreamModelName || info.OriginModelName == "" || request == "" || len(request) > 64 || len(path) > 191 {
		return nil
	}
	binding := TaskBindingHash(info.ChannelId)
	if binding == "" {
		return nil
	}
	upstream := header.Get("X-Oneapi-Request-Id")
	if upstream == "" {
		upstream = header.Get(common.RequestIdKey)
	}
	if upstream == "" || len(upstream) > 128 {
		return nil
	}
	protocols := TaskProtocols(plugin.Meta, info.OriginModelName)
	switch path {
	case "/v1/videos":
		protocols = taskTargetProtocols(protocols, "openai_video")
	case "/v1/images/generations":
		protocols = taskTargetProtocols(protocols, "openai_image")
	}
	loaded, found := jsplugin.DefaultRegistry.Generation().Get(plugin.Meta.Key)
	if !found || loaded != plugin || len(protocols) != 1 {
		return nil
	}
	digest, err := TaskPluginDigest(plugin)
	if err != nil {
		return nil
	}
	ch, err := model.CacheGetChannel(info.ChannelId)
	if err != nil || ch == nil {
		return nil
	}
	return &model.TaskSettlementOrigin{Unlisted: !slices.Contains(ch.GetModels(), info.OriginModelName), ChannelHash: TaskDigest(strings.TrimRight(info.ChannelBaseUrl, "/")), PluginHash: digest, UpstreamRequest: TaskDigest(upstream), LocalRequest: request, Path: path, Protocol: protocols[0], BindingHash: binding}
}

// Only terminal measurements qualify. Estimates retained after a failed or
// partial poll do not become evidence merely because the task was successful.
func SealTaskMeasurements(origin *model.TaskSettlementOrigin, facts map[string]any) {
	if origin == nil || len(facts) == 0 {
		return
	}
	origin.FinalHash = TaskDigest(facts)
}

type settlementLine struct {
	videoLedgerDetail
	Branch string `json:"billing_plugin"`
}

func matchSettlementLine(lines []videoLedgerRow, request, taskID, name, path, branch string, ratio float64) (settlementLine, int, bool) {
	var debit settlementLine
	amount := 0
	for _, line := range lines {
		var item settlementLine
		if line.Other != "" && common.UnmarshalJsonStr(line.Other, &item) != nil {
			return debit, 0, false
		}
		matched := line.RequestID != "" && TaskDigest(line.RequestID) == request
		if !matched && item.TaskID != taskID {
			continue
		}
		if !matched || item.TaskID != taskID || taskID == "" || item.Mode != "tiered_expr" || item.Path != path || !item.Task ||
			line.Type != model.LogTypeConsume || line.Model != name || amount != 0 || line.Quota <= 0 || item.Actual != nil || item.PreConsumed != nil ||
			item.Ratio != ratio || ratio <= 0 || branch != "" && item.Branch != branch {
			return debit, 0, false
		}
		debit, amount = item, line.Quota
	}
	return debit, amount, amount > 0
}

// Immediate image responses have no provider task ID. The gateway assigns its
// public ID as a placeholder. Resolve only that placeholder, using the request
// ID captured at submission. The second pass still rejects all adjustments
// and refunds for the resolved ID, including those with a new request ID.
func settlementTaskID(task *model.Task, rows []videoLedgerRow) string {
	id := task.PrivateData.UpstreamTaskID
	o := task.PrivateData.SettlementOrigin
	if !o.ImmediateImage || o.Protocol != "openai_image" || o.Path != "/v1/images/generations" || id == "" || id != task.TaskID {
		return id
	}
	var resolved string
	for _, row := range rows {
		if row.RequestID == "" || TaskDigest(row.RequestID) != o.UpstreamRequest {
			continue
		}
		var item settlementLine
		if resolved != "" || common.UnmarshalJsonStr(row.Other, &item) != nil || strings.TrimSpace(item.TaskID) == "" || len(item.TaskID) > 191 {
			return ""
		}
		resolved = item.TaskID
	}
	return resolved
}

// Upstreams may add image display metadata absent from the immediate response.
// Only count-only image pricing can ignore those two non-billable fields.
func matchingSettlementUsage(o *model.TaskSettlementOrigin, expr string, local, remote map[string]any) bool {
	keys := billingexpr.UsedUsageKeys(expr)
	for key := range keys {
		if local[key] == nil || remote[key] == nil || TaskDigest(local[key]) != TaskDigest(remote[key]) {
			return false
		}
	}
	if TaskDigest(remote) == o.FinalHash {
		return true
	}
	if !o.ImmediateImage || o.Protocol != "openai_image" || o.Path != "/v1/images/generations" || len(keys) != 1 || local["image_count"] == nil {
		return false
	}
	if _, ok := keys["image_count"]; !ok {
		return false
	}
	for key, value := range local {
		if TaskDigest(value) != TaskDigest(remote[key]) {
			return false
		}
	}
	for key := range remote {
		if _, ok := local[key]; !ok && key != "quality" && key != "size" {
			return false
		}
	}
	return true
}

func matchedTaskAmounts(task *model.Task, rule TaskRule, local, upstream []videoLedgerRow, ratio, unit float64) bool {
	origin := task.PrivateData.SettlementOrigin
	bc := task.PrivateData.BillingContext
	if origin == nil || origin.FinalHash == "" || bc == nil || bc.TieredSnapshot == nil || task.Status != model.TaskStatusSuccess || task.Quota <= 0 ||
		unit <= 0 || math.IsNaN(unit) || math.IsInf(unit, 0) {
		return false
	}
	snap := *bc.TieredSnapshot
	if !snap.TaskUsageBilling || snap.ExprString != rule.Expr || snap.ModelName != bc.OriginModelName || snap.QuotaPerUnit <= 0 {
		return false
	}
	ours, charged, ok := matchSettlementLine(local, TaskDigest(origin.LocalRequest), task.TaskID, snap.ModelName, origin.Path, "", snap.GroupRatio)
	if !ok || charged != task.Quota || TaskDigest(ours.Usage) != origin.FinalHash {
		return false
	}
	theirs, paid, ok := matchSettlementLine(upstream, origin.UpstreamRequest, settlementTaskID(task, upstream), snap.ModelName, origin.Path, rule.Branch, ratio)
	if !ok || len(theirs.Usage) == 0 || !matchingSettlementUsage(origin, rule.Expr, ours.Usage, theirs.Usage) {
		return false
	}
	snap.UsageFacts = nil
	result, _, err := EvaluateTaskCompletionUsage(&snap, ours.Usage)
	if err != nil || result.Clamp != nil || result.ActualQuotaAfterGroup != charged {
		return false
	}
	snap.GroupRatio, snap.QuotaPerUnit = ratio, unit
	result, _, err = EvaluateTaskCompletionUsage(&snap, theirs.Usage)
	return err == nil && result.Clamp == nil && result.ActualQuotaAfterGroup == paid
}

// Select the newest matching task before checking the receipt. A busy
// channel can have hundreds of unrelated tasks between two sales of a model.
// Use a keyset cursor rather than a dialect-specific JSON path. Never fall
// back to an older sale when the newest matching one cannot be verified.
func latestSettlementTask(ctx context.Context, ch *model.Channel, p model.PriceSyncTaskPolicy, since int64) (*model.Task, error) {
	const pageSize = 80
	var before, id int64
	for {
		var page []model.Task
		q := model.DB.WithContext(ctx).Omit("data").Where("channel_id = ? AND platform = ? AND finish_time >= ?", ch.Id, p.Plugin, since)
		if id > 0 {
			q = q.Where("finish_time < ? OR (finish_time = ? AND id < ?)", before, before, id)
		}
		if err := q.Order("finish_time DESC, id DESC").Limit(pageSize).Find(&page).Error; err != nil {
			return nil, err
		}
		for i := range page {
			t := &page[i]
			bc := t.PrivateData.BillingContext
			if t.Group == ch.Group && (t.Properties.OriginModelName == p.ModelName || bc != nil && bc.OriginModelName == p.ModelName) {
				return t, nil
			}
		}
		if len(page) < pageSize {
			return nil, nil
		}
		last := &page[len(page)-1]
		before, id = last.FinishTime, last.ID
	}
}

// Read the historical multiplier only from the correlated upstream debit.
// matchedTaskAmounts independently validates identifiers, amounts, usage,
// branch, duplicate debits and adjustments on both ledgers.
func settlementRatio(rows []videoLedgerRow, request string) float64 {
	for _, row := range rows {
		if row.RequestID == "" || TaskDigest(row.RequestID) != request || row.Type != model.LogTypeConsume {
			continue
		}
		var detail settlementLine
		if common.UnmarshalJsonStr(row.Other, &detail) == nil && detail.Ratio > 0 && !math.IsInf(detail.Ratio, 0) {
			return detail.Ratio
		}
	}
	return 0
}

// Bounded, read-only ledger check. No generator or top-up route is used.
// Reject adjustments and refunds, including a second log with a different
// request ID. No raw logs or customer identifiers leave this function.
func VerifyTaskSettlement(ctx context.Context, p model.PriceSyncTaskPolicy, ch *model.Channel, rule TaskRule, ratio, localRatio float64, baseline string, limit int) (string, string) {
	if ch == nil || TaskDigest(strings.TrimRight(ch.GetBaseURL(), "/")) != p.AddressHash || ch.Type != constant.ChannelTypeNewAPI || !strings.HasPrefix(ch.GetBaseURL(), "https://") || model.LOG_DB == nil {
		return "", "no_evidence"
	}
	credential := TaskCredentialHash(ch.Id)
	if credential == "" {
		return "", "no_evidence"
	}
	now := time.Now().Unix()
	if !(ratio > 0 && localRatio > 0) || math.IsInf(ratio, 0) || math.IsInf(localRatio, 0) {
		return "", "no_evidence"
	}
	task, err := latestSettlementTask(ctx, ch, p, now-7*86400)
	if err != nil {
		return "", "ledger_unavailable"
	}
	if task == nil {
		return "", "no_evidence"
	}
	bc := task.PrivateData.BillingContext
	if bc == nil || bc.OriginModelName != p.ModelName || task.Properties.OriginModelName != "" && task.Properties.OriginModelName != p.ModelName {
		return "", "no_evidence"
	}
	o := task.PrivateData.SettlementOrigin
	if o == nil || o.BindingHash == "" || o.BindingHash != TaskBindingHash(ch.Id) || o.ChannelHash != p.AddressHash || o.PluginHash != p.Digest || o.Protocol != p.Protocol ||
		task.Status != model.TaskStatusSuccess || task.FinishTime > now+60 || task.SubmitTime <= 0 || task.FinishTime < task.SubmitTime || TaskDigest(task.PrivateData.Key) != credential || task.PrivateData.Key == "" ||
		task.PrivateData.UpstreamTaskID == "" || bc.TieredSnapshot == nil || !(bc.TieredSnapshot.GroupRatio > 0) || o.FinalHash == "" {
		return "", "no_evidence"
	}
	var logs []model.Log
	if err := model.LOG_DB.WithContext(ctx).Select("request_id", "model_name", "quota", "type", "other").Where("user_id = ? AND channel_id = ? AND model_name = ? AND created_at >= ? AND type IN ?", task.UserId, ch.Id, p.ModelName, task.SubmitTime-1, []int{model.LogTypeConsume, model.LogTypeRefund}).Limit(501).Find(&logs).Error; err != nil || len(logs) > 500 {
		return "", "ledger_unavailable"
	}
	var local []videoLedgerRow
	for _, row := range logs {
		local = append(local, videoLedgerRow{RequestID: row.RequestId, Model: row.ModelName, Quota: row.Quota, Type: row.Type, Other: row.Other})
	}
	settings := ch.GetSetting()
	client, err := GetHttpClientWithProxySettings(settings.Proxy, settings)
	if err != nil {
		return "", "ledger_unavailable"
	}
	rows, unit := readVideoLedger(ctx, client, strings.TrimRight(ch.GetBaseURL(), "/"), task.PrivateData.Key)
	if rows == nil {
		return "", "ledger_unavailable"
	}
	charged := rule
	charged.Expr = bc.TieredSnapshot.ExprString
	if !TaskPriceInRange(baseline, rule.Expr, limit) {
		return "", "settlement_mismatch"
	}
	if !TaskPriceInRange(baseline, charged.Expr, limit) || !matchedTaskAmounts(task, charged, local, rows, settlementRatio(rows, o.UpstreamRequest), unit) {
		return "", "settlement_mismatch"
	}
	return TaskDigest([]any{p.Scope, p.AddressHash, p.Digest, p.Contract, charged.Expr, ch.Id, task.ID, o.UpstreamRequest, o.FinalHash, task.Quota}), "verified"
}

// A validation run on an unlisted route is not a prior public sale. Only
// exclude it when the submit-time record explicitly attests to that state.
// An incomplete history cannot be taken as proof of a first listing.
func TaskGrantSaleHistory(ctx context.Context, ch int, name string) (bool, bool) {
	var tasks []model.Task
	if err := model.DB.WithContext(ctx).Select("private_data").Where("channel_id = ?", ch).Order("id DESC").Limit(501).Find(&tasks).Error; err != nil {
		return false, false
	}
	complete := len(tasks) <= 500
	for _, t := range tasks {
		bc := t.PrivateData.BillingContext
		if bc == nil || bc.OriginModelName == "" {
			complete = false
			continue
		}
		if bc.OriginModelName != name {
			continue
		}
		if o := t.PrivateData.SettlementOrigin; o == nil || !o.Unlisted {
			return true, true
		}
	}
	return false, complete
}
