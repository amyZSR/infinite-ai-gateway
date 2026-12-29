package service

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/stretchr/testify/require"
)

func TestTaskPriceEstimateAndFollow(t *testing.T) {
	local := 1.3
	for _, tc := range []struct {
		key, unit, expr, old, next  string
		qty, base, projected, after float64
	}{
		{"seconds", "second", `u("resolution") == "720P" ? tier("720P",u("seconds")*0.60) : tier("other",u("seconds")*1.2)`, "0.60", "0.65", 5, 3, 3.9, 4.225},
		{"tokens", "token", `u("resolution") == "720P" ? tier("720P",u("tokens")*42.5/1000000) : tier("other",u("tokens")*25/1000000)`, "42.5", "43.5", 100000, 4.25, 5.525, 5.655},
		{"image_count", "count", `tier("per-image",u("image_count")*0.1)`, "0.1", "0.11", 2, 0.2, 0.26, 0.286},
	} {
		fields := map[string]jsplugin.UsageFieldSchema{tc.key: {Type: "number", Unit: tc.unit}}
		facts := map[string]any{tc.key: tc.qty}
		if tc.unit != "count" {
			fields["resolution"] = jsplugin.UsageFieldSchema{Type: "enum", Enum: []string{"720P", "1080P"}}
			facts["resolution"] = "720P"
		}
		rule := TaskRule{Mode: "tiered_expr", Expr: tc.expr, Fields: fields}
		key := TaskPriceInput{Model: "demo"}
		before := taskContract(rule, key)
		require.NotEmpty(t, before)
		c := TaskPriceComparison{Fields: fields, Upstream: []TaskFormula{{Expr: tc.expr}}, LocalExpr: tc.expr, UpstreamRatio: 1, LocalRatio: &local}
		initial := c.Estimate(facts)
		require.NotNil(t, initial)
		require.Equal(t, tc.base, initial.Upstream)
		require.Equal(t, tc.projected, initial.Projected)
		rule.Expr = strings.Replace(tc.expr, tc.old, tc.next, 1)
		require.Equal(t, before, taskContract(rule, key))
		require.True(t, TaskPriceInRange(tc.expr, rule.Expr, 10))
		c.Upstream[0].Expr = rule.Expr
		quote := c.Estimate(facts)
		require.NotNil(t, quote)
		require.NotNil(t, quote.Current)
		require.Equal(t, tc.projected, *quote.Current)
		require.Equal(t, tc.after, quote.Projected)
		if tc.unit == "token" {
			rule.Expr = strings.Replace(rule.Expr, "1000000", "1000", 1)
			require.NotEqual(t, before, taskContract(rule, key))
			require.Equal(t, "openai_video", TaskTargetProtocol(TaskPriceInput{Endpoints: []string{"openai-video"}, Rules: []TaskRule{rule}}))
		}
		for _, bad := range []any{0.0, -1.0, 1e50, "5", nil} {
			facts[tc.key] = bad
			require.Nil(t, c.Estimate(facts))
		}
		delete(facts, tc.key)
		require.Nil(t, c.Estimate(facts))
	}
}

func TestPriceSyncTaskRules(t *testing.T) {
	rule := TaskRule{Mode: "tiered_expr", Expr: `tier("basic", u("seconds") * 0.02)`, Fields: map[string]jsplugin.UsageFieldSchema{"seconds": {Type: "number", Unit: "second"}}}
	input := TaskPriceInput{Model: "example-video"}
	first := taskContract(rule, input)
	require.NotEmpty(t, first)
	rule.Fields["unused"] = jsplugin.UsageFieldSchema{Type: "number", Unit: "token"}
	require.Equal(t, first, taskContract(rule, input))
	delete(rule.Fields, "unused")
	rule.Expr = `tier("basic", u("seconds") * 0.07)`
	require.Equal(t, first, taskContract(rule, input))
	priced := rule
	priced.Expr = `tier("basic", u("seconds") * 0)`
	require.NotEqual(t, first, taskContract(priced, input))
	priced.Expr = `u("seconds") * 2 > 4 ? tier("short",1) : tier("long",2)`
	threshold := taskContract(priced, input)
	require.NotEmpty(t, threshold)
	priced.Expr = strings.Replace(priced.Expr, "* 2", "* 3", 1)
	require.NotEqual(t, threshold, taskContract(priced, input))
	require.Empty(t, TaskFieldIssues(rule, rule.Fields))
	require.NotEmpty(t, TaskFieldIssues(rule, map[string]jsplugin.UsageFieldSchema{"seconds": {Type: "number", Unit: "credit"}}))
	rule.Expr = `tier("basic",u("sec" + "onds"))`
	require.Empty(t, taskContract(rule, input))
	rule.Expr = `u("mode")=="pro" ? u("seconds") : u("units")`
	require.Len(t, TaskFieldIssues(rule, rule.Fields), 2)
}

func TestPriceSyncGroupConfirmationUsesBoundAccount(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PRICE_SYNC_CREDENTIALS_DIR", dir)
	t.Setenv("PRICE_SYNC_CREDENTIALS_UID", "")
	up := operation_setting.UpstreamPriceSyncUpstream{ID: "demo", BaseURL: "https://upstream.example", Enabled: true}
	creds := PriceSyncCredentials{Token: "example-worker"}
	var paths []string
	failAccount := false
	read := func(ctx context.Context, url string, limit int64, headers http.Header) ([]byte, error) {
		paths = append(paths, url)
		require.Equal(t, "Bearer example-token", headers.Get("Authorization"))
		require.Equal(t, "42", headers.Get("New-Api-User"))
		if url == up.BaseURL+"/api/pricing" {
			return []byte(`{"success":true,"data":[],"group_ratio":{}}`), nil
		}
		if failAccount {
			return nil, context.DeadlineExceeded
		}
		return []byte(`{"success":true,"data":{"auto":{"ratio":"auto"}}}`), nil
	}
	check := func() bool { return confirmMissingPriceSyncGroup(t.Context(), up, "retired", true, read) }
	require.False(t, check())
	require.NoError(t, writePriceSyncCredentials(dir, creds))
	require.False(t, check())
	creds.UpstreamTokens = map[string]PriceSyncUpstreamCredential{"demo": {BaseURL: "https://other.example", Token: "example-token"}}
	require.NoError(t, writePriceSyncCredentials(dir, creds))
	require.False(t, check())
	require.Empty(t, paths)
	up.UserID = 42
	creds.UpstreamTokens["demo"] = PriceSyncUpstreamCredential{BaseURL: up.BaseURL, Token: "example-token"}
	require.NoError(t, writePriceSyncCredentials(dir, creds))
	require.True(t, check())
	expected := []string{up.BaseURL + "/api/pricing", up.BaseURL + "/api/user/self/groups"}
	require.Equal(t, expected, paths)
	paths, failAccount = nil, true
	require.False(t, check())
	require.Equal(t, expected, paths)
}

func TestPriceSyncGroupAbsenceRequiresCompleteCatalog(t *testing.T) {
	catalog := []byte(`{"success":true,"data":[],"group_ratio":{"live":1}}`)
	groups := []byte(`{"success":true,"data":{"live":{"ratio":1}}}`)
	require.True(t, priceSyncGroupAbsent("gone", catalog, groups))
	require.True(t, priceSyncGroupAbsent("gone", catalog, []byte(`{"success":true,"data":{"auto":{"ratio":"auto"},"live":{"ratio":1}}}`)))
	require.True(t, priceSyncGroupAbsent("gone", []byte(`{"success":true,"data":[],"group_ratio":{}}`), []byte(`{"success":true,"data":{}}`)))
	require.False(t, priceSyncGroupAbsent("gone", catalog, []byte(`{"success":true,"data":{"live":{"ratio":"auto"}}}`)))
	require.False(t, priceSyncGroupAbsent("gone", []byte(`{"success":true,"data":[],"group_ratio":{},"usable_group":{"gone":"still present"}}`), groups))
	require.False(t, priceSyncGroupAbsent("gone", []byte(`{"success":true,"data":[],"group_ratio":{},"usable_group":null}`), groups))
	require.False(t, priceSyncGroupAbsent("live", catalog, nil))
	require.False(t, priceSyncGroupAbsent("gone", catalog, []byte(`{"success":true,"data":{"gone":{"ratio":1}}}`)))
	for _, bad := range []string{`{}`, `{"success":false,"data":[],"group_ratio":{}}`, `{"success":true,"data":null,"group_ratio":{}}`, `{"success":true,"data":[]}`, `{"success":true,"data":[],"group_ratio":{"broken":null}}`, `{"success":true,"data":[{"model_name":"test","enable_groups":["gone"]}],"group_ratio":{"live":1}}`} {
		require.False(t, priceSyncGroupAbsent("gone", []byte(bad), groups), bad)
	}
	for _, bad := range []string{`null`, `{"success":false,"data":{}}`, `{"success":true,"data":{"other":{}}}`, `{"success":true}`} {
		require.False(t, priceSyncGroupAbsent("gone", catalog, []byte(bad)), bad)
	}
}

func TestPriceSyncLiteralTaskTier(t *testing.T) {
	input := TaskPriceInput{Model: "example-flat"}
	rule := TaskRule{Mode: "tiered_expr", Expr: `tier("per clip",2.0)`, Fields: map[string]jsplugin.UsageFieldSchema{"seconds": {Type: "number", Unit: "second"}}}
	first := taskContract(rule, input)
	require.NotEmpty(t, first)
	require.True(t, taskRuleValid(rule, nil, false))
	require.Equal(t, []string{"per_call"}, taskBillingKinds([]TaskRule{rule}, map[string]string{"": first}))
	usage := TaskRule{Branch: "by-time", Mode: "tiered_expr", Expr: `tier("clip",u("seconds") * 0.2)`, Fields: rule.Fields}
	require.Equal(t, []string{"multiple", "per_call", "usage"}, taskBillingKinds([]TaskRule{rule, usage}, map[string]string{"": first, usage.Branch: taskContract(usage, input)}))
	require.Equal(t, []string{"unknown"}, taskBillingKinds([]TaskRule{rule}, nil))
	require.Nil(t, TaskAdapterFor(input.Model, rule))
	rule.Expr = `tier("per clip",3)`
	require.NotEmpty(t, taskContract(rule, input))
	require.NotEqual(t, first, taskContract(rule, input))
	for _, expr := range []string{`tier("x",0)`, `tier("x",-1)`, `tier("",1)`, `tier("x",1+2)`, `tier("x",p)`, `tier("x",1e999)`, "2", "true ? 2 : 1"} {
		rule.Expr = expr
		require.Empty(t, taskContract(rule, input), expr)
	}
}

func TestPriceSyncNativeSubmission(t *testing.T) {
	meta := jsplugin.Meta{Routes: []jsplugin.Route{
		{Type: jsplugin.RouteTypeQuery},
		{Type: jsplugin.RouteTypeSubmit, Models: []string{"other"}},
	}}
	require.Empty(t, TaskProtocols(meta, "example"))
	require.Contains(t, TaskProtocols(meta, "other"), "native")
}

func TestPriceSyncAdapter(t *testing.T) {
	for _, image := range []bool{true, false} {
		rule := TaskRule{Mode: "tiered_expr", Expr: `u("resolution")=="720p" ? tier("a",u("seconds") * 0.02) : tier("b",u("seconds") * 0.01)`, Fields: map[string]jsplugin.UsageFieldSchema{
			"resolution": {Enum: []string{"480p", "720p"}}, "seconds": {Type: "number", Unit: "second"}}}
		if image {
			rule.Expr = `tier("image",u("image_count") * 0.1)`
			rule.Fields = map[string]jsplugin.UsageFieldSchema{"image_count": {Type: "number", Unit: "count"}}
		}
		name := "example-task"
		adapter := TaskAdapterFor(name, rule)
		require.NotNil(t, adapter)
		estimate := map[string]any{"seconds": 5}
		require.True(t, missingTaskAdapterFacts(adapter.Key, name, estimate, nil))
		require.False(t, missingTaskAdapterFacts(adapter.Key, name, estimate, estimate))
		require.False(t, missingTaskAdapterFacts("manual", name, estimate, nil))
		require.Equal(t, adapter.Digest, TaskAdapterFor(name, rule).Digest)
		p := model.PriceSyncTaskPolicy{Enabled: true, Install: true, Plugin: adapter.Key, Version: adapter.Version, Digest: adapter.Digest, Protocol: adapter.Protocol, ModelName: name, Evidence: "fixture"}
		require.True(t, ReplayTaskPackage(t.Context(), p, rule, adapter.Source))
		require.False(t, ReplayTaskPackage(t.Context(), p, rule, []byte("changed")))
		_, err := DownloadTaskRelease(t.Context(), p, rule)
		require.NoError(t, err)
		plugin, err := jsplugin.CompilePlugin(string(adapter.Source), jsplugin.Options{})
		require.NoError(t, err)
		hook := func(name string, args ...any) any {
			output, err := plugin.Engine.Call(t.Context(), name, args...)
			require.NoError(t, err)
			return output
		}
		req := map[string]any{"prompt": "example", "seconds": 8, "resolution": "720p"}
		if image {
			req = map[string]any{"prompt": "example", "n": 3}
		}
		ctx := map[string]any{"publicTaskId": "public-id", "model": name, "upstream": map[string]any{"kind": "new_api"}, "baseUrl": "https://upstream.example", "apiKey": "example", "requestBody": req}
		submit := hook("buildSubmitRequest", ctx).(map[string]any)
		require.Contains(t, submit["url"], "https://upstream.example/v1/")
		initial := hook("extractUsage", ctx).(map[string]any)
		done := map[string]any{"status": "SUCCESS"}
		if image {
			require.EqualValues(t, 3, initial["image_count"])
			body := map[string]any{"data": []any{map[string]any{"url": "u"}, map[string]any{"b64_json": "b"}, map[string]any{"url": "u2"}, map[string]any{"revised_prompt": "ignored"}}}
			measured := hook("extractUsageOnComplete", ctx, done, body).(map[string]any)
			require.EqualValues(t, 2, measured["image_count"])
			req["n"] = 129
		} else {
			require.EqualValues(t, 8, initial["seconds"])
			measured := hook("extractUsageOnComplete", ctx, done, map[string]any{"seconds": 5, "resolution": "720p"}).(map[string]any)
			require.EqualValues(t, 5, measured["seconds"])
			_, err = plugin.Engine.Call(t.Context(), "extractUsageOnComplete", ctx, done, map[string]any{})
			require.Error(t, err)
			req["seconds"] = 3601
		}
		_, err = plugin.Engine.Call(t.Context(), "extractUsage", ctx)
		require.Error(t, err)
		p.Digest = strings.Repeat("0", 64)
		_, err = DownloadTaskRelease(t.Context(), p, rule)
		require.Error(t, err)
	}
}

func TestPriceSyncFrozenUsageBilling(t *testing.T) {
	for _, sample := range []struct {
		key                string
		estimate, measured int
		expr               string
		reserve, final     int
	}{
		{"seconds", 8, 5, `tier("video",u("seconds") * 0.02)`, 104000, 65000},
		{"image_count", 3, 2, `tier("image",u("image_count") * 0.1)`, 195000, 130000},
		{"seconds", 8, 5, `tier("per clip",2.0)`, 1300000, 1300000},
	} {
		snapshot := &billingexpr.BillingSnapshot{ExprString: sample.expr, ExprHash: billingexpr.ExprHashString(sample.expr), TaskUsageBilling: true, QuotaPerUnit: 500000, GroupRatio: 1.3, UsageFacts: map[string]any{sample.key: sample.estimate}}
		reserve, _, err := EvaluateTaskCompletionUsage(snapshot, nil)
		require.NoError(t, err)
		require.EqualValues(t, sample.reserve, reserve.ActualQuotaAfterGroup)
		final, _, err := EvaluateTaskCompletionUsage(snapshot, map[string]any{sample.key: sample.measured})
		require.NoError(t, err)
		require.EqualValues(t, sample.final, final.ActualQuotaAfterGroup)
		require.Equal(t, sample.estimate, snapshot.UsageFacts[sample.key])
	}
}

func TestPriceSyncAdapterSettlement(t *testing.T) {
	for _, tc := range []struct {
		name, protocol, key, expr string
		estimate                  int
		measured                  map[string]any
		reserved, final           int
		failed, review            bool
	}{
		{"video", "openai_video", "seconds", `tier("video",u("seconds")*0.02)`, 8, map[string]any{"seconds": float64(5)}, 120000, 75000, false, false},
		{"image", "openai_image", "image_count", `tier("image",u("image_count")*0.10)`, 3, map[string]any{"image_count": float64(2)}, 225000, 150000, false, false},
		{"failure", "openai_video", "seconds", `tier("video",u("seconds")*0.02)`, 8, nil, 120000, 0, true, false},
		{"missing", "openai_video", "seconds", `tier("video",u("seconds")*0.02)`, 8, nil, 120000, 120000, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			truncate(t)
			require.NoError(t, model.DB.AutoMigrate(&model.PriceSyncTaskPolicy{}))
			const userID, tokenID, channelID = 58, 58, 158
			const remaining = 800000
			seedUser(t, userID, remaining)
			seedToken(t, tokenID, userID, "example-token", remaining)
			seedTaskPollingChannel(t, channelID, true)
			name := "example-" + tc.name
			key := "sync_" + TaskDigest([]string{name, tc.protocol})[:16]
			policy := model.PriceSyncTaskPolicy{Scope: TaskScope("example", "group", name), Plugin: key, Enabled: true, ModelName: name, VerifiedChannel: channelID}
			require.NoError(t, model.SavePriceSyncTaskPolicy(policy))
			t.Cleanup(func() { model.DB.Where("scope = ?", policy.Scope).Delete(&model.PriceSyncTaskPolicy{}) })
			task := makeTask(userID, channelID, tc.reserved, tokenID, BillingSourceWallet, 0)
			task.Platform = constant.TaskPlatform(key)
			task.TaskID = "task_example_" + tc.name
			task.PrivateData.UpstreamTaskID = "upstream_" + tc.name
			snapshot := &billingexpr.BillingSnapshot{ModelName: name, ExprString: tc.expr, ExprHash: billingexpr.ExprHashString(tc.expr), TaskUsageBilling: true, QuotaPerUnit: 500000, GroupRatio: 1.5, UsageFacts: map[string]any{tc.key: float64(tc.estimate)}}
			estimated, _, err := EvaluateTaskCompletionUsage(snapshot, nil)
			require.NoError(t, err)
			require.EqualValues(t, tc.reserved, estimated.ActualQuotaAfterGroup)
			task.PrivateData.BillingContext.TieredSnapshot = snapshot
			require.NoError(t, model.DB.Create(task).Error)
			upstreamID := task.GetUpstreamTaskID()
			result := &BatchTaskResult{TaskInfo: relaycommon.TaskInfo{TaskID: upstreamID, Status: model.TaskStatusSuccess, UsageFacts: tc.measured}}
			if tc.failed {
				result.TaskInfo.Status = model.TaskStatusFailure
				result.TaskInfo.Reason = "simulated failure"
			}
			adaptor := &batchPollingAdaptor{results: map[string]*BatchTaskResult{upstreamID: result}}
			for range 2 {
				require.NoError(t, UpdateBatchTasks(t.Context(), adaptor, map[int][]string{channelID: {upstreamID}}, map[string]*model.Task{upstreamID: task}))
				require.Equal(t, remaining+tc.reserved-tc.final, getUserQuota(t, userID))
				require.Equal(t, remaining+tc.reserved-tc.final, getTokenRemainQuota(t, tokenID))
			}
			saved, err := model.GetPriceSyncTaskPolicy(policy.Scope)
			require.NoError(t, err)
			require.Equal(t, tc.review, saved.JobState == "usage_unverified")
		})
	}
}

func TestPriceSyncReconcileVideo(t *testing.T) {
	truncate(t)
	const userID, tokenID, chID = 72, 72, 172
	const remain = 800000
	seedUser(t, userID, remain)
	seedToken(t, tokenID, userID, "example-local-token", remain)
	seedTaskPollingChannel(t, chID, true)
	const name = "example-video"
	const expr = `u("resolution")=="480p" ? tier("normal",u("seconds")*0.02) : tier("large",u("seconds")*0.04)`
	const details = `{"task_id":"upstream_video","is_task":true,"billing_mode":"tiered_expr","request_path":"/v1/videos","group_ratio":1,"usage_facts":{"seconds":5,"resolution":"480p"}}`
	row := videoLedgerRow{RequestID: "request-example", Model: name, Type: model.LogTypeConsume, Quota: 50000, Other: details}
	payload, err := common.Marshal(map[string]any{"success": true, "data": []videoLedgerRow{row}})
	require.NoError(t, err)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			t.Errorf("unexpected generation request")
			w.WriteHeader(400)
			return
		}
		switch r.URL.Path {
		case "/api/status":
			if r.Header.Get("Authorization") != "" {
				t.Error("credential sent to status endpoint")
			}
			_, _ = w.Write([]byte(`{"success":true,"data":{"quota_per_unit":500000}}`))
		case "/api/log/token":
			if r.Header.Get("Authorization") != "Bearer example-scoped" {
				t.Error("incorrect channel identity")
			}
			_, _ = w.Write(payload)
		default:
			t.Error("unexpected endpoint")
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	original := httpClient
	httpClient = server.Client()
	t.Cleanup(func() { httpClient = original })
	info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{ChannelType: constant.ChannelTypeNewAPI, ChannelBaseUrl: server.URL, UpstreamModelName: name}, OriginModelName: name}
	plugin := "sync_" + TaskDigest([]string{name, "openai_video"})[:16]
	receipt := NewTaskVideoReceipt(info, plugin, http.Header{"X-Request-Id": {"request-example"}})
	require.NotNil(t, receipt)
	require.Nil(t, NewTaskVideoReceipt(info, plugin, nil))
	require.Nil(t, NewTaskVideoReceipt(info, "other", http.Header{"X-Request-Id": {"request-example"}}))
	task := makeTask(userID, chID, 120000, tokenID, BillingSourceWallet, 0)
	task.Platform = constant.TaskPlatform(plugin)
	task.PrivateData.Key = "example-scoped"
	task.PrivateData.VideoReceipt = receipt
	task.PrivateData.UpstreamTaskID = "upstream_video"
	snap := &billingexpr.BillingSnapshot{ModelName: name, ExprString: expr, ExprHash: billingexpr.ExprHashString(expr), TaskUsageBilling: true, QuotaPerUnit: 500000, GroupRatio: 1.5, UsageFacts: map[string]any{"seconds": float64(8), "resolution": "480p"}}
	task.PrivateData.BillingContext.TieredSnapshot = snap
	require.NoError(t, model.DB.Create(task).Error)
	ch := &model.Channel{Id: chID, Type: constant.ChannelTypeNewAPI, BaseURL: &server.URL, Key: "rotated-key"}
	const terminal = `{"id":"upstream_video","status":"completed"}`
	changed := "https://other.example"
	moved := &model.Channel{Id: chID, Type: constant.ChannelTypeNewAPI, BaseURL: &changed}
	require.ErrorContains(t, updateVideoSingleTask(t.Context(), &scriptedPollingAdaptor{}, moved, "upstream_video", map[string]*model.Task{"upstream_video": task}), "channel changed")
	for _, body := range []string{`{"id":"different","status":"completed","seconds":5,"resolution":"480p"}`, `{"status":"failed"}`} {
		ad := &scriptedPollingAdaptor{body: []byte(body), parse: &relaycommon.TaskInfo{Status: model.TaskStatusFailure}}
		before := task.Status
		require.NoError(t, updateVideoSingleTask(t.Context(), ad, ch, "upstream_video", map[string]*model.Task{"upstream_video": task}))
		require.Equal(t, before, task.Status)
		require.Equal(t, remain, getUserQuota(t, userID))
		require.Equal(t, remain, getTokenRemainQuota(t, tokenID))
		require.Zero(t, receipt.Quota)
	}
	task.PrivateData.VideoReceipt = nil
	require.False(t, matchesTaskVideoResponse(task, []byte(`{"id":"another","status":"completed"}`)))
	task.PrivateData.VideoReceipt = receipt
	// Two stale readers must not settle the same refund twice.
	var readers [2]model.Task
	for i := range readers {
		require.NoError(t, model.DB.First(&readers[i], task.ID).Error)
	}
	for _, pending := range readers {
		ad := &scriptedPollingAdaptor{body: []byte(terminal), parse: &relaycommon.TaskInfo{Status: model.TaskStatusSuccess}}
		require.NoError(t, updateVideoSingleTask(t.Context(), ad, ch, "upstream_video", map[string]*model.Task{"upstream_video": &pending}))
		require.Equal(t, remain+45000, getUserQuota(t, userID))
		require.Equal(t, remain+45000, getTokenRemainQuota(t, tokenID))
	}
	var settled model.Task
	require.NoError(t, model.DB.First(&settled, task.ID).Error)
	require.Equal(t, 75000, settled.Quota)
	require.NotNil(t, settled.PrivateData.VideoReceipt)
	require.Equal(t, 50000, settled.PrivateData.VideoReceipt.Quota)
	require.Equal(t, 5, settled.PrivateData.VideoReceipt.Seconds)
	require.Equal(t, "480p", settled.PrivateData.VideoReceipt.Resolution)
}

func TestPriceSyncRejectUnprovenLedger(t *testing.T) {
	const expr = `tier("video",u("seconds")*0.02)`
	snap := &billingexpr.BillingSnapshot{ModelName: "example", ExprString: expr, ExprHash: billingexpr.ExprHashString(expr), TaskUsageBilling: true, QuotaPerUnit: 500000, GroupRatio: 1.5, UsageFacts: map[string]any{"seconds": float64(8)}}
	receipt := model.TaskVideoReceipt{RequestHash: TaskDigest("r")}
	row := videoLedgerRow{RequestID: "r", Model: "example", Type: model.LogTypeConsume, Quota: 50000, Other: `{"task_id":"task_example","is_task":true,"request_path":"/v1/videos","billing_mode":"tiered_expr","group_ratio":1,"usage_facts":{"seconds":5}}`}
	terminal := map[string]any{"id": "task_example", "status": "completed"}
	facts, quota := videoLedgerUsage([]videoLedgerRow{row}, receipt, "task_example", snap, 500000, terminal)
	require.Equal(t, 50000, quota)
	require.EqualValues(t, 5, facts["seconds"])
	for _, tc := range []string{"missing", "duplicate", "different request", "wrong model", "refund", "unmatched refund", "pre_consumed_quota", "actual_quota", "amount", "task", "path", "duration", "oversize", "terminal conflicts", "unexpected fact", "unrelated task", "wrong unit", "malformed"} {
		t.Run(tc, func(t *testing.T) {
			rows := []videoLedgerRow{row}
			body := maps.Clone(terminal)
			unit := 500000.0
			switch tc {
			case "missing":
				rows = nil
			case "duplicate":
				rows = append(rows, row)
			case "different request":
				rows[0].RequestID = "other"
			case "wrong model":
				rows[0].Model = "else"
			case "refund":
				rows[0].Type = model.LogTypeRefund
			case "unmatched refund":
				rows = append(rows, videoLedgerRow{Type: model.LogTypeRefund, Other: row.Other})
			case "pre_consumed_quota", "actual_quota":
				rows[0].Other = strings.Replace(row.Other, "{", fmt.Sprintf(`{%q:0,`, tc), 1)
			case "amount":
				rows[0].Quota++
			case "task":
				rows[0].Other = strings.Replace(row.Other, "task_example", "other", 1)
			case "path":
				rows[0].Other = strings.Replace(row.Other, "videos", "images", 1)
			case "duration":
				rows[0].Other = strings.Replace(row.Other, ":5}", ":5.5}", 1)
				rows[0].Quota = 55000
			case "oversize":
				rows[0].Other = strings.Replace(row.Other, ":5}", ":3601}", 1)
				rows[0].Quota = 36010000
			case "terminal conflicts":
				body["seconds"] = "4"
			case "unexpected fact":
				rows[0].Other = strings.Replace(row.Other, ":5}", `:5,"other":1}`, 1)
			case "unrelated task":
				body["id"] = "else"
			case "wrong unit":
				unit = 1000000
			case "malformed":
				rows[0].Other = "{"
			}
			got, n := videoLedgerUsage(rows, receipt, "task_example", snap, unit, body)
			require.Nil(t, got)
			require.Zero(t, n)
		})
	}
}

func TestPriceSyncLedgerRefusesRedirect(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/status":
			_, _ = w.Write([]byte(`{"success":true,"data":{"quota_per_unit":500000}}`))
		case "/api/log/token":
			http.Redirect(w, r, "/wrong", http.StatusFound)
		default:
			t.Error("unexpected redirect")
		}
	}))
	defer server.Close()
	rows, _ := readVideoLedger(t.Context(), server.Client(), server.URL, "example")
	require.Empty(t, rows)
}

func TestPriceSyncImageRefusalOnlyFlagsPublishedChannel(t *testing.T) {
	require.NoError(t, model.DB.AutoMigrate(&model.PriceSyncTaskPolicy{}))
	const name = "example-image"
	plugin := "sync_" + TaskDigest([]string{name, "openai_image"})[:16]
	for _, channel := range []int{181, 182} {
		p := model.PriceSyncTaskPolicy{Scope: TaskScope("example", fmt.Sprint(channel), name), Enabled: true, VerifiedChannel: channel, ModelName: name, Plugin: plugin}
		require.NoError(t, model.SavePriceSyncTaskPolicy(p))
		t.Cleanup(func() { model.DB.Where("scope = ?", p.Scope).Delete(&model.PriceSyncTaskPolicy{}) })
	}
	for range 2 {
		ReviewImageSubmit404(181, plugin, name, []byte(`{"error":{"code":"model_not_found"}}`))
	}
	ReviewImageSubmit404(181, plugin, name, nil)
	a, err := model.GetPriceSyncTaskPolicy(TaskScope("example", "181", name))
	require.NoError(t, err)
	require.Equal(t, "upstream_model_unavailable", a.JobState)
	require.EqualValues(t, 2, a.Revision)
	b, err := model.GetPriceSyncTaskPolicy(TaskScope("example", "182", name))
	require.NoError(t, err)
	require.Empty(t, b.JobState)
	ReviewImageSubmit404(182, plugin, name, nil)
	b, err = model.GetPriceSyncTaskPolicy(b.Scope)
	require.NoError(t, err)
	require.Equal(t, "image_submit_404", b.JobState)
}

func TestPriceSyncApprovedMarketplaceDownload(t *testing.T) {
	rule := TaskRule{Mode: "tiered_expr", Expr: `tier("image",u("image_count")*0.04)`, Fields: map[string]jsplugin.UsageFieldSchema{"image_count": {Type: "number", Unit: "count"}}}
	const name = "example-market-model"
	a := TaskAdapterFor(name, rule)
	require.NotNil(t, a)
	p := model.PriceSyncTaskPolicy{Enabled: true, Install: true, Plugin: a.Key, Version: a.Version, Digest: a.Digest, Protocol: a.Protocol, ModelName: name, Evidence: "sample"}
	const index = "https://www.newapi.ai/api/v1/plugins/index.json"
	t.Run("later official index revokes the same digest", func(t *testing.T) {
		const second = "https://raw.githubusercontent.com/QuantumNous/new-api-plugins/main/index.json"
		fetch := func(ctx context.Context, url string, _ int64) ([]byte, error) {
			if url == index {
				return []byte(fmt.Sprintf(`{"indexVersion":1,"plugins":[{"key":%q,"versions":[{"version":%q,"path":"plugin.js","sha256":%q}]}]}`, a.Key, a.Version, a.Digest)), nil
			}
			require.Equal(t, second, url)
			return []byte(fmt.Sprintf(`{"indexVersion":1,"revoked":[{"sha256":%q}]}`, a.Digest)), nil
		}
		_, err := downloadApprovedTaskPackage(t.Context(), p, rule, []string{index, second}, fetch)
		require.ErrorIs(t, err, invalidRelease)
	})
	for _, tc := range []struct {
		name                  string
		version               int
		revoked, modified, ok bool
		reads                 int
	}{
		{"approved", 1, false, false, true, 2}, {"unknown index", 2, false, false, false, 1},
		{"revoked", 1, true, false, false, 1}, {"changed source", 1, false, true, false, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reads := 0
			fetch := func(ctx context.Context, url string, _ int64) ([]byte, error) {
				reads++
				if url == index {
					revoked := "[]"
					if tc.revoked {
						revoked = fmt.Sprintf(`[{"sha256":%q}]`, a.Digest)
					}
					return []byte(fmt.Sprintf(`{"indexVersion":%d,"revoked":%s,"plugins":[{"key":%q,"versions":[{"version":"2.0.0","path":"latest.js","sha256":%q},{"version":%q,"path":"plugin.js","sha256":%q}]}]}`, tc.version, revoked, a.Key, a.Digest, a.Version, a.Digest)), nil
				}
				require.Equal(t, "https://www.newapi.ai/api/v1/plugins/plugin.js", url)
				if tc.modified {
					return []byte("changed"), nil
				}
				return a.Source, nil
			}
			plugin, err := downloadApprovedTaskPackage(t.Context(), p, rule, []string{index}, fetch)
			if tc.ok {
				require.NoError(t, err)
				require.Equal(t, p.Digest, plugin.SourceHash)
			} else {
				require.Error(t, err)
			}
			require.Equal(t, tc.reads, reads)
		})
	}
}

func TestPriceSyncReleaseSource(t *testing.T) {
	p := model.PriceSyncTaskPolicy{Version: "1.0.0", Digest: strings.Repeat("a", 64)}
	r := taskRelease{Version: p.Version, SHA256: p.Digest, Path: "plugins/tasks/example/plugin.js"}
	const source = "https://www.newapi.ai/api/v1/plugins/index.json"
	_, err := priceSyncReleaseURL(source, r, p)
	require.NoError(t, err)
	_, err = priceSyncReleaseURL("https://example.org/index.json", r, p)
	require.Error(t, err)
	for _, path := range []string{"../plugin.js", "//example.org/plugin.js", "https://example.org/plugin.js", "a%2fb.js"} {
		r.Path = path
		_, err := priceSyncReleaseURL(source, r, p)
		require.Error(t, err)
	}
}
