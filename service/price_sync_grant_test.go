package service

import (
	"context"
	"errors"
	"fmt"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/stretchr/testify/require"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestTaskGrantPriceRange(t *testing.T) {
	base := `tier("video",u("seconds") * 0.10)`
	for _, test := range []struct {
		price string
		limit int
		allow bool
	}{{"0.10", 0, true}, {"0.11", 10, true}, {"0.12", 10, false}, {"0.09", 10, true}, {"0.08", 10, false}, {"0.11", 0, false}, {"0.1", 51, false}} {
		require.Equal(t, test.allow, TaskPriceInRange(base, strings.Replace(base, "0.10", test.price, 1), test.limit))
	}
	require.False(t, TaskPriceInRange(`tier("flat",1)`, `tier("flat",1.1)`, 50))
}

func TestTaskGrantTokenTier(t *testing.T) {
	const original = `u("resolution")=="720p" ? tier("video",u("tokens") * 42.5 / 1000000) : tier("other",u("tokens") * 10 / 1000000)`
	next := strings.Replace(original, "42.5", "43.5", 1)
	require.True(t, TaskPriceInRange(original, next, 10))
	require.False(t, TaskPriceInRange(original, next, 0))
	for _, incompatible := range []string{
		strings.Replace(next, "1000000", "1000", 1), strings.Replace(next, "720p", "720P", 1), strings.Replace(next, "43.5", "0", 1),
		strings.Replace(next, "* 10 ", "* 12 ", 1), strings.Replace(next, "tokens", "seconds", 1),
	} {
		require.False(t, TaskPriceInRange(original, incompatible, 10))
	}
}

func TestTaskGrantCatalog(t *testing.T) {
	const index = "https://www.newapi.ai/api/v1/plugins/index.json"
	digest := strings.Repeat("b", 64)
	body := fmt.Sprintf(`{"indexVersion":1,"plugins":[{"key":"example","latest":"1.0.0","models":["demo"],"protocols":[{"name":"openai_video"}],"versions":[{"version":"1.0.0","sha256":%q,"path":"demo.js"}]}]}`, digest)
	for _, tc := range []struct{ other, want string }{
		{body, "candidate"},
		{"", "catalog_unavailable"},
		{strings.Replace(body, digest, strings.Repeat("c", 64), 1), "package_conflict"},
		{fmt.Sprintf(`{"indexVersion":1,"plugins":[],"revoked":[{"sha256":%q}]}`, digest), "package_revoked"},
		{strings.Replace(body, "openai_video", "audio", 1), "protocol_mismatch"},
	} {
		count := 0
		_, result := taskCatalogCandidate(t.Context(), "demo", []string{index, index}, func(_ context.Context, url string, _ int64) ([]byte, error) {
			require.Equal(t, index, url)
			count++
			if count == 1 {
				return []byte(body), nil
			}
			if tc.other == "" {
				return nil, errors.New("offline")
			}
			return []byte(tc.other), nil
		}, TaskPackageCandidate{})
		require.Equal(t, tc.want, result)
	}
}

func TestSettlementOriginVerification(t *testing.T) {
	const expr = `tier("video",u("seconds")*0.02)`
	const name = "example-video"
	rule := TaskRule{Mode: "tiered_expr", Expr: expr}
	o := &model.TaskSettlementOrigin{Path: "/v1/videos", LocalRequest: "local", UpstreamRequest: TaskDigest("remote")}
	snap := &billingexpr.BillingSnapshot{ModelName: name, ExprString: expr, ExprHash: billingexpr.ExprHashString(expr), TaskUsageBilling: true, QuotaPerUnit: 500000, GroupRatio: 1.5}
	task := &model.Task{TaskID: "local-id", Quota: 75000, Status: model.TaskStatusSuccess}
	task.PrivateData.SettlementOrigin = o
	task.PrivateData.UpstreamTaskID = "remote-id"
	task.PrivateData.BillingContext = &model.TaskBillingContext{TieredSnapshot: snap, OriginModelName: name}
	const details = `{"task_id":"remote-id","is_task":true,"billing_mode":"tiered_expr","request_path":"/v1/videos","group_ratio":1,"usage_facts":{"seconds":5}}`
	a := videoLedgerRow{RequestID: "remote", Model: name, Quota: 50000, Type: model.LogTypeConsume, Other: details}
	b := videoLedgerRow{RequestID: "local", Model: name, Quota: 75000, Type: model.LogTypeConsume, Other: strings.NewReplacer("remote-id", "local-id", `"group_ratio":1`, `"group_ratio":1.5`).Replace(details)}
	check := func(remote ...videoLedgerRow) bool {
		return matchedTaskAmounts(task, rule, []videoLedgerRow{b}, remote, 1, 500000)
	}
	require.False(t, check(a))
	SealTaskMeasurements(o, map[string]any{"seconds": 5})
	require.True(t, check(a))
	require.False(t, check(a, a))
	refund := a
	refund.RequestID = "refund"
	refund.Type = model.LogTypeRefund
	require.False(t, check(a, refund))
	rule.Branch = "different"
	require.False(t, check(a))
	rule.Branch = ""
	for _, other := range []string{"", strings.Replace(details, "seconds", "duration", 1), strings.Replace(details, "remote-id", "changed", 1), strings.Replace(details, "5", "6", 1), strings.Replace(details, "is_task", `actual_quota":50000,"is_task`, 1)} {
		changed := a
		changed.Other = other
		require.False(t, check(changed))
	}
	a.Quota++
	require.False(t, check(a))
}

func TestTaskGrantTokenVideoExamples(t *testing.T) {
	const expr = `u("resolution") == "1080p" ? (u("video_input") == "video" ? tier("with",u("tokens")*25/1000000) : tier("without",u("tokens")*42.5/1000000)) : tier("other",u("tokens")*20/1000000)`
	rule := TaskRule{Mode: "tiered_expr", Expr: expr, Fields: map[string]jsplugin.UsageFieldSchema{
		"resolution":  {Type: "enum", Enum: []string{"720p", "1080p"}},
		"video_input": {Type: "enum", Enum: []string{"video", "none"}},
		"tokens":      {Type: "number", Unit: "token"},
	}}
	local := 1.3
	input := TaskPriceInput{Model: "example", Endpoints: []string{"openai-video"}, Rules: []TaskRule{rule}}
	before := taskContract(rule, input)
	require.NotEmpty(t, before)
	require.Equal(t, "openai_video", TaskTargetProtocol(input))
	rule.Expr = strings.Replace(expr, "42.5", "43.5", 1)
	require.Equal(t, before, taskContract(rule, input))
	require.True(t, TaskPriceInRange(expr, rule.Expr, 10))
	c := TaskPriceComparison{Fields: rule.Fields, Upstream: []TaskFormula{{Expr: rule.Expr}}, LocalExpr: expr, LocalRatio: &local, UpstreamRatio: 1}
	for _, tc := range []struct {
		res, video, tier             string
		upstream, current, projected float64
	}{
		{"1080p", "none", "without", 4.35, 5.525, 5.655},
		{"1080p", "video", "with", 2.5, 3.25, 3.25},
		{"720p", "none", "other", 2, 2.6, 2.6},
	} {
		q := c.Estimate(map[string]any{"resolution": tc.res, "video_input": tc.video, "tokens": float64(100000)})
		require.NotNil(t, q)
		require.NotNil(t, q.Current)
		require.Equal(t, tc.tier, q.Tier)
		require.Equal(t, tc.upstream, q.Upstream)
		require.Equal(t, tc.current, *q.Current)
		require.Equal(t, tc.projected, q.Projected)
	}
	require.Nil(t, c.Estimate(map[string]any{"resolution": "1080p", "tokens": float64(100000)}))
}

func TestTaskGrantReadOnlySettlement(t *testing.T) {
	truncate(t)
	const name = "demo-video"
	const expr = `tier("video",u("seconds")*0.02)`
	const details = `{"task_id":"up-id","is_task":true,"billing_mode":"tiered_expr","request_path":"/v1/videos","group_ratio":1,"usage_facts":{"seconds":5}}`
	row := videoLedgerRow{RequestID: "remote", Model: name, Quota: 50000, Type: model.LogTypeConsume, Other: details}
	payload, err := common.Marshal(map[string]any{"success": true, "data": []videoLedgerRow{row}})
	require.NoError(t, err)
	var unavailable atomic.Bool
	var reads atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			t.Error("unexpected write")
			w.WriteHeader(405)
			return
		}
		reads.Add(1)
		switch r.URL.Path {
		case "/api/status":
			_, _ = w.Write([]byte(`{"success":true,"data":{"quota_per_unit":500000}}`))
		case "/api/log/token":
			if unavailable.Load() {
				w.WriteHeader(http.StatusGatewayTimeout)
				return
			}
			if r.Header.Get("Authorization") != "Bearer example" {
				t.Error("invalid key")
			}
			_, _ = w.Write(payload)
		default:
			t.Error("unexpected URL")
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	previous, options := httpClient, common.OptionMap
	httpClient = server.Client()
	common.OptionMap = map[string]string{operation_setting.UpstreamPriceSyncChannelsOptionKey: `[{"channel_id":190,"upstream_id":"demo","upstream_group":"demo","auto_apply":true}]`}
	t.Cleanup(func() { httpClient = previous; common.OptionMap = options })
	ch := &model.Channel{Id: 190, Name: "demo", Models: name, Key: "example", BaseURL: &server.URL, Type: constant.ChannelTypeNewAPI, Group: "demo", Status: common.ChannelStatusEnabled}
	require.NoError(t, model.DB.Create(ch).Error)
	now := time.Now().Unix()
	p := model.PriceSyncTaskPolicy{Scope: "example", ModelName: name, AddressHash: TaskDigest(server.URL), Plugin: "sample", Digest: "digest", Protocol: "openai_video", Contract: "demo"}
	task := model.Task{Platform: "sample", ChannelId: ch.Id, TaskID: "local-id", UserId: 190, Group: "demo", Quota: 75000, Status: model.TaskStatusSuccess, SubmitTime: now - 30, FinishTime: now - 2}
	task.PrivateData.Key = ch.Key
	task.PrivateData.UpstreamTaskID = "up-id"
	task.PrivateData.SettlementOrigin = &model.TaskSettlementOrigin{Path: "/v1/videos", LocalRequest: "local", UpstreamRequest: TaskDigest("remote"), ChannelHash: p.AddressHash, BindingHash: TaskBindingHash(ch.Id), PluginHash: p.Digest, Protocol: p.Protocol}
	SealTaskMeasurements(task.PrivateData.SettlementOrigin, map[string]any{"seconds": 5})
	task.PrivateData.BillingContext = &model.TaskBillingContext{OriginModelName: name, TieredSnapshot: &billingexpr.BillingSnapshot{ModelName: name, ExprString: expr, ExprHash: billingexpr.ExprHashString(expr), TaskUsageBilling: true, GroupRatio: 1.5, QuotaPerUnit: 500000}}
	require.NoError(t, model.DB.Create(&task).Error)
	history, complete := TaskGrantSaleHistory(t.Context(), ch.Id, name)
	require.True(t, history && complete)
	task.PrivateData.SettlementOrigin.Unlisted = true
	require.NoError(t, model.DB.Save(&task).Error)
	history, complete = TaskGrantSaleHistory(t.Context(), ch.Id, name)
	require.True(t, !history && complete)
	line := model.Log{UserId: task.UserId, RequestId: "local", ModelName: name, ChannelId: ch.Id, Type: model.LogTypeConsume, CreatedAt: now - 30, Quota: task.Quota, Other: strings.NewReplacer("up-id", "local-id", `"group_ratio":1`, `"group_ratio":1.5`).Replace(details)}
	require.NoError(t, model.LOG_DB.Create(&line).Error)
	check := func() (string, string) {
		return VerifyTaskSettlement(t.Context(), p, ch, TaskRule{Mode: "tiered_expr", Expr: expr}, 1, 1.5, expr, 0)
	}
	id, result := check()
	require.Equal(t, "verified", result)
	require.Len(t, id, 64)
	for i := range 81 {
		other := model.Task{Platform: task.Platform, ChannelId: ch.Id, TaskID: fmt.Sprintf("other-%d", i), Group: ch.Group, FinishTime: now - 1}
		other.Properties.OriginModelName = "other-model"
		require.NoError(t, model.DB.Create(&other).Error)
	}
	historical, result := VerifyTaskSettlement(t.Context(), p, ch, TaskRule{Mode: "tiered_expr", Expr: strings.Replace(expr, "0.02", "0.021", 1)}, 1.1, 1.43, expr, 10)
	require.Equal(t, "verified", result)
	require.Equal(t, id, historical)
	unavailable.Store(true)
	missing, result := check()
	require.Empty(t, missing)
	require.Equal(t, "ledger_unavailable", result)
	unavailable.Store(false)
	line.Id = 0
	line.RequestId = "refund"
	line.Type = model.LogTypeRefund
	require.NoError(t, model.LOG_DB.Create(&line).Error)
	id, result = check()
	require.Empty(t, id)
	require.Equal(t, "settlement_mismatch", result)
	require.NoError(t, model.DB.Model(ch).Update("key", "changed").Error)
	_, result = check()
	require.Equal(t, "no_evidence", result)
	require.EqualValues(t, 8, reads.Load()) // status and ledger for each of the four checks
}

func TestTaskGrantVerificationRequirements(t *testing.T) {
	for _, scope := range []string{VerificationScopePriceSyncGrant, VerificationScopePriceSyncTask} {
		methods, err := securityVerificationPolicy(scope, model.UserVerificationState{HasPassword: true, Role: common.RoleRootUser})
		require.NoError(t, err)
		require.NotEmpty(t, methods)
		_, err = securityVerificationPolicy(scope, model.UserVerificationState{HasPassword: true, Role: common.RoleCommonUser})
		require.ErrorIs(t, err, ErrVerificationForbidden)
	}
	_, err := BindVerificationOperation(VerificationOperation{Scope: VerificationScopePriceSyncGrant})
	require.ErrorIs(t, err, ErrVerificationContextInvalid)
}

func TestSettlementOriginImmediateImage(t *testing.T) {
	const expr = `tier("photo",u("image_count")*0.1)`
	o := &model.TaskSettlementOrigin{ImmediateImage: true, Protocol: "openai_image", Path: "/v1/images/generations", LocalRequest: "local", UpstreamRequest: TaskDigest("remote")}
	snap := &billingexpr.BillingSnapshot{ModelName: "example-image", ExprString: expr, ExprHash: billingexpr.ExprHashString(expr), TaskUsageBilling: true, QuotaPerUnit: 500000, GroupRatio: 1.5}
	task := &model.Task{TaskID: "local-id", Quota: 75000, Status: model.TaskStatusSuccess}
	task.PrivateData.SettlementOrigin = o
	task.PrivateData.UpstreamTaskID = task.TaskID
	task.PrivateData.BillingContext = &model.TaskBillingContext{TieredSnapshot: snap, OriginModelName: snap.ModelName}
	SealTaskMeasurements(o, map[string]any{"image_count": 1})
	const data = `{"task_id":"remote-id","is_task":true,"billing_mode":"tiered_expr","request_path":"/v1/images/generations","group_ratio":1,"usage_facts":{"image_count":1,"quality":"1K","size":"1K"}}`
	remote := videoLedgerRow{RequestID: "remote", Model: snap.ModelName, Type: model.LogTypeConsume, Quota: 50000, Other: data}
	local := videoLedgerRow{RequestID: "local", Model: snap.ModelName, Type: model.LogTypeConsume, Quota: 75000, Other: strings.NewReplacer("remote-id", "local-id", `"group_ratio":1`, `"group_ratio":1.5`, `,"quality":"1K","size":"1K"`, "").Replace(data)}
	check := func(rows ...videoLedgerRow) bool {
		return matchedTaskAmounts(task, TaskRule{Expr: expr}, []videoLedgerRow{local}, rows, 1, 500000)
	}
	require.True(t, check(remote))
	require.False(t, check(remote, remote))
	refund := remote
	refund.RequestID = "different"
	refund.Type = model.LogTypeRefund
	require.False(t, check(refund, remote))
	for _, other := range []string{strings.Replace(data, "remote-id", "", 1), strings.Replace(data, "quality", "price", 1), strings.Replace(data, `"image_count":1`, `"image_count":2`, 1), strings.Replace(data, `"is_task"`, `"actual_quota":0,"is_task"`, 1)} {
		bad := remote
		bad.Other = other
		require.False(t, check(bad))
	}
	o.ImmediateImage = false
	require.False(t, check(remote))
	o.ImmediateImage = true
	task.PrivateData.UpstreamTaskID = "known-id"
	require.False(t, check(remote))
	task.PrivateData.UpstreamTaskID = task.TaskID
	remote.RequestID = "foreign"
	require.False(t, check(remote))
	require.False(t, matchingSettlementUsage(o, `tier("photo",u("image_count")*u("size"))`, map[string]any{"image_count": 1}, map[string]any{"image_count": 1, "size": 2}))
}

func TestTaskGrantProtocolAndPrivateCatalog(t *testing.T) {
	const index = "https://www.newapi.ai/api/v1/plugins/index.json"
	digest := strings.Repeat("a", 64)
	body := fmt.Sprintf(`{"indexVersion":1,"plugins":[{"key":"example","latest":"1.0.0","models":["demo"],"protocols":[{"name":"openai_responses"},{"name":"openai_video","models":["demo"]}],"versions":[{"version":"1.0.0","sha256":%q,"path":"demo.js"}]}]}`, digest)
	input := TaskPriceInput{Endpoints: []string{"openai-video"}, Rules: []TaskRule{{Fields: map[string]jsplugin.UsageFieldSchema{"seconds": {}}}}}
	check := func(target TaskPackageCandidate, extra string) string {
		i := 0
		got, state := taskCatalogCandidate(t.Context(), "demo", []string{index, index}, func(context.Context, string, int64) ([]byte, error) {
			i++
			if i == 1 {
				return []byte(body), nil
			}
			return []byte(extra), nil
		}, target)
		if state == "candidate" {
			require.Equal(t, "openai_video", got.Protocol)
			require.Equal(t, "example", got.Plugin)
		}
		return state
	}
	filter := TaskPackageCandidate{Protocol: TaskTargetProtocol(input)}
	require.Equal(t, "candidate", check(filter, body))
	require.Equal(t, "protocol_mismatch", check(TaskPackageCandidate{}, body))
	require.Equal(t, "protocol_mismatch", check(TaskPackageCandidate{Protocol: "openai_image"}, body))
	require.Equal(t, "protocol_mismatch", check(filter, strings.Replace(body, "openai_responses", "openai_video", 1)))
	input.Endpoints = append(input.Endpoints, "image-generation")
	require.Empty(t, TaskTargetProtocol(input))
	input.Endpoints = []string{"image-generation"}
	require.Empty(t, TaskTargetProtocol(input))
	input.Rules[0].Fields = map[string]jsplugin.UsageFieldSchema{"image_count": {}}
	require.Equal(t, "openai_image", TaskTargetProtocol(input))
	filter.Plugin = "private"
	filter.Digest = strings.Repeat("c", 64)
	require.Equal(t, "installed_unverified", check(filter, body))
	require.Equal(t, "catalog_unavailable", check(filter, ""))
	require.Equal(t, "package_revoked", check(filter, fmt.Sprintf(`{"indexVersion":1,"plugins":[],"revoked":[{"sha256":%q}]}`, filter.Digest)))
	require.Equal(t, "package_conflict", check(filter, strings.NewReplacer("example", "private", "demo", "other").Replace(body)))
}
