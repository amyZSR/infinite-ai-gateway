package service

import (
	"context"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
)

// NewTaskVideoReceipt binds the successful submit attempt, not a previous retry.
// Only the New API channel token already stored on the task may read its ledger.
func NewTaskVideoReceipt(info *relaycommon.RelayInfo, plugin string, h http.Header) *model.TaskVideoReceipt {
	if info.ChannelMeta == nil || info.ChannelType != constant.ChannelTypeNewAPI || !strings.HasPrefix(plugin, "sync_") ||
		info.OriginModelName == "" || info.OriginModelName != info.UpstreamModelName ||
		plugin != "sync_"+TaskDigest([]string{info.OriginModelName, "openai_video"})[:16] {
		return nil
	}
	requestID := h.Get("X-Oneapi-Request-Id")
	if requestID == "" {
		requestID = h.Get(common.RequestIdKey)
	}
	if requestID == "" || len(requestID) > 128 {
		return nil
	}
	base := strings.TrimRight(info.ChannelBaseUrl, "/")
	u, err := url.Parse(base)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return nil
	}
	return &model.TaskVideoReceipt{AddressHash: TaskDigest(base), RequestHash: TaskDigest(requestID)}
}

type videoLedgerRow struct {
	RequestID string `json:"request_id"`
	Model     string `json:"model_name"`
	Type      int    `json:"type"`
	Quota     int    `json:"quota"`
	Other     string `json:"other"`
}

type videoLedgerDetail struct {
	TaskID      string         `json:"task_id"`
	Path        string         `json:"request_path"`
	Task        bool           `json:"is_task"`
	Mode        string         `json:"billing_mode"`
	Ratio       float64        `json:"group_ratio"`
	Usage       map[string]any `json:"usage_facts"`
	PreConsumed *int           `json:"pre_consumed_quota"`
	Actual      *int           `json:"actual_quota"`
}

// An initial debit alone can be a reservation. Only use a single matching debit
// after a successful terminal poll, never an adjustment, refund or partial log.
func videoLedgerUsage(rows []videoLedgerRow, receipt model.TaskVideoReceipt, taskID string, snap *billingexpr.BillingSnapshot, unit float64, terminal map[string]any) (map[string]any, int) {
	if taskID == "" || terminal["id"] != taskID || terminal["status"] != "completed" || unit <= 0 || math.IsNaN(unit) || math.IsInf(unit, 0) {
		return nil, 0
	}
	var quota int
	var entry videoLedgerDetail
	for _, row := range rows {
		var item videoLedgerDetail
		if row.Other != "" && common.UnmarshalJsonStr(row.Other, &item) != nil {
			return nil, 0
		}
		sameRequest := row.RequestID != "" && TaskDigest(row.RequestID) == receipt.RequestHash
		if !sameRequest && item.TaskID != taskID {
			continue
		}
		if quota != 0 || !sameRequest || item.TaskID != taskID || row.Model != snap.ModelName ||
			row.Type != model.LogTypeConsume || row.Quota <= 0 || item.Path != "/v1/videos" || !item.Task ||
			item.PreConsumed != nil || item.Actual != nil || item.Mode != "tiered_expr" || !(item.Ratio > 0) {
			return nil, 0
		}
		quota, entry = row.Quota, item
	}
	if quota == 0 {
		return nil, 0
	}
	seconds, ok := entry.Usage["seconds"].(float64)
	estimate, known := snap.UsageFacts["seconds"].(float64)
	if !ok || !known || seconds < 1 || seconds > relaycommon.MaxTaskDurationSeconds || seconds != math.Trunc(seconds) || seconds > estimate {
		return nil, 0
	}
	if v, found := terminal["seconds"]; found && v != seconds && v != strconv.Itoa(int(seconds)) {
		return nil, 0
	}
	facts := map[string]any{"seconds": seconds}
	if requested, exists := snap.UsageFacts["resolution"]; exists {
		resolution, ok := entry.Usage["resolution"].(string)
		if !ok || !resolutionName.MatchString(resolution) || requested != resolution {
			return nil, 0
		}
		if v, found := terminal["resolution"]; found && v != resolution {
			return nil, 0
		}
		facts["resolution"] = resolution
	}
	if len(facts) != len(snap.UsageFacts) || len(facts) != len(entry.Usage) {
		return nil, 0
	}
	upstream := *snap
	upstream.UsageFacts = nil
	upstream.GroupRatio = entry.Ratio
	upstream.QuotaPerUnit = unit
	cost, _, err := EvaluateTaskCompletionUsage(&upstream, facts)
	if err != nil || cost.Clamp != nil || cost.ActualQuotaAfterGroup != quota {
		return nil, 0
	}
	return facts, quota
}

// Reading the log must not follow redirects, expose a management credential,
// or retain another customer's metadata. Both GETs share a bounded deadline.
func readVideoLedger(ctx context.Context, client *http.Client, base, key string) ([]videoLedgerRow, float64) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	scoped := http.Client{Transport: client.Transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	get := func(path string, limit int64, out any) bool {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+path, nil)
		if err != nil {
			return false
		}
		if path == "/api/log/token" {
			req.Header.Set("Authorization", "Bearer "+key)
		}
		resp, err := scoped.Do(req)
		if err != nil {
			return false
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return false
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
		return err == nil && int64(len(body)) <= limit && common.Unmarshal(body, out) == nil
	}
	var status struct {
		Success bool
		Data    struct {
			Unit float64 `json:"quota_per_unit"`
		}
	}
	var ledger struct {
		Success bool
		Data    []videoLedgerRow
	}
	if !get("/api/status", 512<<10, &status) || !status.Success || status.Data.Unit <= 0 ||
		!get("/api/log/token", 2<<20, &ledger) || !ledger.Success {
		return nil, 0
	}
	return ledger.Data, status.Data.Unit
}

// Check the identity before parsing any outcome, even a failure or a
// completion that supplies all usage fields and needs no ledger fallback.
func matchesTaskVideoResponse(task *model.Task, body []byte) bool {
	bc := task.PrivateData.BillingContext
	if task.PrivateData.VideoReceipt == nil && (bc == nil || bc.TieredSnapshot == nil ||
		!strings.HasPrefix(string(task.Platform), "sync_") ||
		string(task.Platform) != "sync_"+TaskDigest([]string{bc.TieredSnapshot.ModelName, "openai_video"})[:16]) {
		return true
	}
	var result struct {
		ID string `json:"id"`
	}
	return common.Unmarshal(body, &result) == nil && result.ID != "" && result.ID == task.PrivateData.UpstreamTaskID
}

func reconcileTaskVideo(ctx context.Context, ch *model.Channel, task *model.Task, result *relaycommon.TaskInfo, body []byte) {
	receipt := task.PrivateData.VideoReceipt
	bc := task.PrivateData.BillingContext
	if receipt == nil || receipt.Quota != 0 || bc == nil || bc.TieredSnapshot == nil || !bc.TieredSnapshot.TaskUsageBilling ||
		ch.Type != constant.ChannelTypeNewAPI || task.ChannelId != ch.Id || task.PrivateData.Key == "" || task.PrivateData.UpstreamTaskID == "" {
		return
	}
	snap := bc.TieredSnapshot
	base := strings.TrimRight(ch.GetBaseURL(), "/")
	if !strings.HasPrefix(base, "https://") || TaskDigest(base) != receipt.AddressHash ||
		string(task.Platform) != "sync_"+TaskDigest([]string{snap.ModelName, "openai_video"})[:16] ||
		!missingTaskAdapterFacts(string(task.Platform), snap.ModelName, snap.UsageFacts, result.UsageFacts) {
		return
	}
	var terminal map[string]any
	if common.Unmarshal(body, &terminal) != nil || terminal["id"] != task.PrivateData.UpstreamTaskID || terminal["status"] != "completed" {
		return
	}
	settings := ch.GetSetting()
	client, err := GetHttpClientWithProxySettings(settings.Proxy, settings)
	if err != nil {
		return
	}
	rows, unit := readVideoLedger(ctx, client, base, task.PrivateData.Key)
	facts, quota := videoLedgerUsage(rows, *receipt, task.PrivateData.UpstreamTaskID, snap, unit, terminal)
	if facts == nil {
		return
	}
	for k, v := range result.UsageFacts {
		if facts[k] != v {
			return
		}
	}
	result.UsageFacts = facts
	receipt.Quota = quota
	receipt.Seconds = int(facts["seconds"].(float64))
	receipt.Resolution, _ = facts["resolution"].(string)
}
