package controller

import (
	"context"
	"crypto/sha256"
	"fmt"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/stretchr/testify/require"
)

func TestTaskGrantSessionAndProof(t *testing.T) {
	user, _ := setupAccessTokenAudit(t)
	require.NoError(t, model.DB.Model(user).Update("role", common.RoleRootUser).Error)
	require.NoError(t, model.DB.AutoMigrate(&model.PriceSyncTaskGrant{}, &model.PriceSyncTaskDecision{}, &model.PriceSyncTaskPolicy{}))
	router := newAccessTokenTestRouter()
	const path = "/api/option/price_sync/task_grants"
	router.GET(path, middleware.RootAuth(), ListTaskGrants)
	router.POST(path, middleware.RootAuth(), PreviewTaskGrant)
	router.PUT(path, middleware.RootAuth(), UpdateTaskGrant)
	identity, browser := createAccessTokenTestSession(t, user.Id, "grant-session")
	bearer, _ := createScopedAccessToken(t, user.Id, time.Now().Unix()+600, "option:read", "option:write")
	scope := strings.Repeat("a", 64)
	g := model.PriceSyncTaskGrant{Scope: scope, Revision: 1, Actor: user.Id, ChannelID: 1, Plugin: "example", Status: "active", Pin: "private_pin", BaseExpr: "private_formula", Expires: time.Now().Unix() + 300}
	require.NoError(t, model.SaveTaskGrant(g, 0))
	body := fmt.Sprintf(`{"scope":%q,"action":"pause","revision":1}`, scope)
	for _, method := range []string{"GET", "POST", "PUT"} {
		response := accessTokenRequest(router, method, path, bearer, "", body)
		require.GreaterOrEqual(t, response.Code, 400)
	}
	r := accessTokenRequest(router, "GET", path, browser, "", "")
	require.Equal(t, 200, r.Code, r.Body.String())
	require.NotContains(t, r.Body.String(), "private_")
	require.Equal(t, "no-store", r.Header().Get("Cache-Control"))
	for _, payload := range []string{`{"action":"activate","paid":true}`, `{"action":"simulate","first_sale":true,"restore":true}`, `{"action":"simulate","max_change":51}`} {
		require.Equal(t, 400, accessTokenRequest(router, "POST", path, browser, "", payload).Code)
	}
	preview := fmt.Sprintf(`{"action":"simulate","model":"example","group":"group","upstream_id":"demo","channel_id":1,"expires":%d}`, time.Now().Unix()+60)
	r = accessTokenRequest(router, "POST", path, browser, "", preview)
	require.Contains(t, r.Body.String(), "snapshot_changed")
	require.NotContains(t, r.Body.String(), `"stamp"`)
	denied := accessTokenRequest(router, "PUT", path, browser, "", body)
	require.NotContains(t, denied.Body.String(), `"success":true`)
	unchanged, err := model.TaskGrant(scope)
	require.NoError(t, err)
	require.Equal(t, "active", unchanged.Status)
	manual := issueSecurityEnrollmentProof(t, identity, service.VerificationOperation{Scope: service.VerificationScopePriceSyncTask}, "password")
	require.NotContains(t, accessTokenRequest(router, "PUT", path, browser, manual, body).Body.String(), `"success":true`)
	proofFor := func(action string) string {
		payload, _ := common.Marshal(map[string]any{"action": action, "target": scope, "revision": 1})
		return issueSecurityEnrollmentProof(t, identity, service.VerificationOperation{Scope: service.VerificationScopePriceSyncGrant, Context: payload}, "password")
	}
	require.NotContains(t, accessTokenRequest(router, "PUT", path, browser, proofFor("revoke"), body).Body.String(), `"success":true`)
	proof := proofFor("pause")
	r = accessTokenRequest(router, "PUT", path, browser, proof, body)
	require.Contains(t, r.Body.String(), `"success":true`)
	g, err = model.TaskGrant(scope)
	require.NoError(t, err)
	require.Equal(t, "paused", g.Status)
	require.EqualValues(t, 2, g.Revision)
	replay := accessTokenRequest(router, "PUT", path, browser, proof, strings.ReplaceAll(strings.ReplaceAll(body, "pause", "revoke"), "revision\":1", "revision\":2"))
	require.NotContains(t, replay.Body.String(), `"success":true`)
}

func TestTaskGrantWriteScope(t *testing.T) {
	setupUpstreamPriceSyncTest(t)
	require.NoError(t, model.DB.AutoMigrate(&model.PriceSyncTaskGrant{}, &model.PriceSyncTaskDecision{}, &model.PriceSyncTaskPolicy{}))
	common.OptionMap[operation_setting.UpstreamPriceSyncUpstreamsOptionKey] = `[{"id":"demo","base_url":"https://upstream.example","enabled":true}]`
	common.OptionMap[operation_setting.UpstreamPriceSyncChannelsOptionKey] = `[{"channel_id":1,"upstream_id":"demo","upstream_group":"demo","auto_apply":true}]`
	common.OptionMap[operation_setting.UpstreamPriceSyncLockedOptionKey] = "false"
	common.OptionMap[operation_setting.UpstreamPriceSyncEnabledOptionKey] = "true"
	base := "https://upstream.example"
	settings := `{"task_extend_plugin_keys":["example"]}`
	ch := &model.Channel{Id: 1, Status: common.ChannelStatusEnabled, Type: 60, Group: "demo", Models: "demo-video", Key: "example-credential", BaseURL: &base, Setting: &settings}
	require.NoError(t, model.DB.Create(ch).Error)
	now := time.Now().Unix()
	g := model.PriceSyncTaskGrant{Scope: "test", Revision: 1, Actor: 1, ChannelID: 1, Status: "active", InitiallyListed: true, InitiallyBound: true, CheckedAt: now, Expires: now + 3600, Plugin: "example", ApprovedConfig: taskSettingsRevision(), ApprovedPrice: "price", ApprovedVersion: "version", ApprovedRoute: grantRoute(ch), Decision: "approved", EvidenceID: "receipt"}
	require.NoError(t, model.DB.Create(&g).Error)
	r := service.TaskPriceResult{Input: service.TaskPriceInput{UpstreamID: "demo", Group: "demo", ChannelID: 1, Model: "demo-video"}, Channel: ch, State: "price", Version: "version", PriceHash: "price", Policy: model.PriceSyncTaskPolicy{Scope: "test", Enabled: true, GrantRevision: 1, VerifiedChannel: 1, Plugin: "example", Evidence: "receipt", ModelName: "demo-video"}}
	require.False(t, taskGrantAllows(r), "missing report")
	reportKey := operation_setting.UpstreamPriceSyncReportOptionKey
	snapshot := fmt.Sprintf(`{"task_pricing":{"batch":"1234567890abcdef","total":1,"rows":[{}],"checked_at":%d,"config_revision":%q}}`, now, g.ApprovedConfig)
	common.OptionMap[reportKey] = strings.Replace(snapshot, `"total":1`, `"total":1,"stale":true`, 1)
	require.False(t, taskGrantAllows(r), "incomplete report")
	common.OptionMap[reportKey] = snapshot
	require.True(t, taskGrantAllows(r))
	ch.Models = "other"
	require.False(t, taskGrantAllows(r))
	ch.Models = "demo-video"
	r.PriceHash = "replaced"
	require.False(t, taskGrantAllows(r))
	r.PriceHash = "price"
	require.NoError(t, model.DB.Model(ch).Update("key", "rotated-example").Error)
	require.False(t, taskGrantAllows(r))
}

func TestTaskGrantRecheckCode(t *testing.T) {
	require.Equal(t, "TASK_REPORT_EXPIRED", grantRecheckCode("unavailable", "TASK_REPORT_EXPIRED"))
	require.Equal(t, "TASK_REVISION_CHANGED", grantRecheckCode("grant_changed", ""))
	require.Equal(t, "TASK_PLUGIN_CHANGED", grantRecheckCode("package_revoked", ""))
	require.Equal(t, "TASK_GRANT_LEDGER_UNAVAILABLE", grantRecheckCode("ledger_unavailable", ""))
	require.Equal(t, "TASK_GRANT_SETTLEMENT_MISMATCH", grantRecheckCode("settlement_mismatch", ""))
	require.Equal(t, "TASK_REPORT_CHANGED", grantRecheckCode("raw upstream message", ""))
}

func TestTaskGrantScheduledLifecycle(t *testing.T) {
	t.Run("builtin", func(t *testing.T) { testTaskGrantLifecycle(t, false, "") })
	t.Run("installed", func(t *testing.T) { testTaskGrantLifecycle(t, true, "") })
	for _, scenario := range []string{"first_price", "local_edit", "wrong_amount", "ledger_unavailable", "no_evidence", "package_revoked", "pause_during_check", "superseded", "changed_report"} {
		t.Run(scenario, func(t *testing.T) { testTaskGrantLifecycle(t, true, scenario) })
	}
}
func testTaskGrantLifecycle(t *testing.T, installed bool, scenario string) {
	setupUpstreamPriceSyncTest(t)
	require.NoError(t, model.DB.AutoMigrate(&model.PriceSyncTaskGrant{}, &model.PriceSyncTaskDecision{}, &model.TaskPlugin{}, &model.PriceSyncTaskPolicy{}, &model.SystemTask{}, &model.Task{}))
	const name = "demo-grant-video"
	addr := "https://upstream.example"
	rule := service.TaskRule{Mode: "tiered_expr", Expr: `tier("clip",u("seconds") * 0.02)`, Fields: map[string]jsplugin.UsageFieldSchema{"seconds": {Type: "number", Unit: "second"}}}
	adapter := service.TaskAdapterFor(name, rule)
	require.NotNil(t, adapter)
	if installed {
		adapter.Source = []byte(strings.ReplaceAll(string(adapter.Source), adapter.Key, "example_private"))
		adapter.Key = "example_private"
		adapter.Digest = fmt.Sprintf("%x", sha256.Sum256(adapter.Source))
	}
	require.NoError(t, model.SaveTaskPlugin(&model.TaskPlugin{Key: adapter.Key, Version: adapter.Version, Enabled: true, Active: true, Source: model.LongText(adapter.Source), SourceHash: adapter.Digest}))
	SyncTaskPluginsOnceContext(t.Context())
	before := ratio_setting.GroupRatio2JSONString()
	t.Cleanup(func() {
		model.DB.Where(&model.TaskPlugin{Key: adapter.Key}).Delete(&model.TaskPlugin{})
		SyncTaskPluginsOnceContext(context.Background())
		require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(before))
	})
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"demo":1.3}`))
	setting := fmt.Sprintf(`{"task_extend_plugin_keys":[%q]}`, adapter.Key)
	ch := model.Channel{Id: 1, Name: "fixture", Type: 60, Models: name, Key: "example", Group: "demo", Status: 1, BaseURL: &addr, Setting: &setting}
	require.NoError(t, model.DB.Create(&ch).Error)
	common.OptionMap[operation_setting.UpstreamPriceSyncUpstreamsOptionKey] = `[{"id":"demo","base_url":"https://upstream.example","enabled":true}]`
	common.OptionMap[operation_setting.UpstreamPriceSyncChannelsOptionKey] = `[{"channel_id":1,"upstream_id":"demo","upstream_group":"demo","auto_apply":true}]`
	common.OptionMap[operation_setting.UpstreamPriceSyncLockedOptionKey] = "false"
	common.OptionMap[operation_setting.UpstreamPriceSyncEnabledOptionKey] = "true"
	read := func() model.ModelPricingEntry {
		snap, err := model.GetModelPricingSnapshot([]string{name})
		require.NoError(t, err)
		return snap.Entries[0]
	}
	require.NoError(t, model.UpdateModelPricing([]model.ModelPricingChange{{ModelName: name, ExpectedVersion: read().Version, Pricing: model.PricingValues{"billing_setting.billing_mode": "tiered_expr", "billing_setting.billing_expr": rule.Expr}}}))
	input := service.TaskPriceInput{UpstreamID: "demo", Group: "demo", ChannelID: 1, Model: name, Rules: []service.TaskRule{rule}}
	now := time.Now().Unix()
	req := grantRequest{TaskComparisonKey: service.TaskComparisonKey{UpstreamID: "demo", Group: "demo", ChannelID: 1, Model: name}, CheckedAt: now - 10, Batch: "1234567890abcdef", Expires: now + 3600, MaxChange: 10}
	if installed {
		req.UntilRevoked = true
		req.FollowRatio = true
		req.Expires = 0
	}
	workerVersion := 1
	refresh := func() {
		r := service.CheckTaskPrice(input, read())
		raw, err := common.Marshal(map[string]any{"task_pricing": map[string]any{"follow_version": workerVersion, "batch": req.Batch, "checked_at": req.CheckedAt, "total": 1, "config_revision": taskSettingsRevision(), "rows": []any{map[string]any{"upstream_id": "demo", "group": "demo", "channel_id": 1, "model": name, "contracts": r.Contracts, "rule_hashes": r.RuleHashes}}}})
		require.NoError(t, err)
		common.OptionMap[operation_setting.UpstreamPriceSyncReportOptionKey] = string(raw)
	}
	refresh()
	reason := "no_evidence"
	catalogState := "installed_unverified"
	checks := grantChecks{
		catalog: func(_ context.Context, modelName string, candidate service.TaskPackageCandidate) (service.TaskPackageCandidate, string) {
			require.True(t, installed)
			require.Equal(t, name, modelName)
			require.Equal(t, adapter.Key, candidate.Plugin)
			require.Equal(t, adapter.Digest, candidate.Digest)
			return service.TaskPackageCandidate{}, catalogState
		},
		live: func(context.Context, service.TaskComparisonKey) (service.TaskPriceInput, float64, bool) {
			return input, 1, true
		},
		settlement: func(context.Context, model.PriceSyncTaskPolicy, *model.Channel, service.TaskRule, float64, float64, string, int) (string, string) {
			if reason == "verified" {
				return "example-receipt", reason
			}
			return "", reason
		},
	}
	simulate := func(active *model.PriceSyncTaskGrant) grantPreview { return checks.assess(t.Context(), req, 1, active) }
	if installed {
		v := simulate(nil)
		require.Equal(t, "installed_review", v.Reason)
		require.Empty(t, v.Stamp)
		require.Equal(t, adapter.Digest, v.Grant.Digest)
		req.TrustInstalled = v.Grant.Digest
	}
	waiting := simulate(nil)
	require.Equal(t, "no_evidence", waiting.Reason)
	require.NotEmpty(t, waiting.Stamp)
	require.True(t, waiting.fresh(req))
	if installed {
		workerVersion = 0
		refresh()
		require.False(t, waiting.fresh(req))
		require.Equal(t, "worker_upgrade", simulate(nil).Reason)
		workerVersion = 1
		refresh()
	}
	beforeRefresh := req.CheckedAt
	req.CheckedAt++
	refresh()
	req.CheckedAt = beforeRefresh
	require.True(t, waiting.fresh(req))
	require.Equal(t, waiting.Stamp, simulate(nil).Stamp)
	req.CheckedAt++
	oldFlag := req.FollowRatio
	req.FollowRatio = !oldFlag
	require.NotEqual(t, waiting.Stamp, simulate(nil).Stamp)
	req.FollowRatio = oldFlag
	var count int64
	require.NoError(t, model.DB.Model(&model.PriceSyncTaskGrant{}).Count(&count).Error)
	require.Zero(t, count)
	req.MaxChange = 1
	require.NotEqual(t, waiting.Stamp, simulate(nil).Stamp)
	req.MaxChange = 10
	g := waiting.Grant
	g.Status = "active"
	require.NoError(t, model.SaveTaskGrant(g, 0))
	req.Revision = 1
	cycle := func(expected string) {
		req.CheckedAt++
		refresh()
		var err error
		g, err = model.TaskGrant(g.Scope)
		require.NoError(t, err)
		checks.process(t.Context(), currentTaskReport(), g)
		g, err = model.TaskGrant(g.Scope)
		require.NoError(t, err)
		require.Equal(t, expected, g.Decision)
	}
	cycle("no_evidence")
	p, err := model.GetPriceSyncTaskPolicy(g.Scope)
	require.NoError(t, err)
	require.Empty(t, p.Scope)
	reason = "verified"
	if scenario != "" {
		input.Rules[0].Expr = `tier("clip",u("seconds") * 0.021)`
		if scenario == "local_edit" {
			require.NoError(t, model.UpdateModelPricing([]model.ModelPricingChange{{ModelName: name, ExpectedVersion: read().Version, Pricing: model.PricingValues{"billing_setting.billing_mode": "tiered_expr", "billing_setting.billing_expr": input.Rules[0].Expr}}}))
			cycle("price_conflict")
			return
		}
		poll := priceSyncRevision(t)
		cycle("approved")
		require.NotEqual(t, poll, priceSyncRevision(t))
		candidate := service.CheckTaskPrice(input, read())
		require.True(t, taskGrantAllows(candidate))
		switch scenario {
		case "superseded":
			input.Rules[0].Expr = `tier("clip",u("seconds") * 0.022)`
			cycle("approved")
			require.ErrorIs(t, model.ApplyPriceSyncTaskPrice(candidate.Policy, candidate.Change, candidate.Rule.Expr), model.ErrModelPricingConflict)
			require.Equal(t, candidate.Version, read().Version)
			return
		case "wrong_amount":
			reason = "settlement_mismatch"
		case "ledger_unavailable", "no_evidence":
			reason = scenario
		case "package_revoked":
			catalogState = scenario
		case "pause_during_check", "changed_report":
			checks.live = func(context.Context, service.TaskComparisonKey) (service.TaskPriceInput, float64, bool) {
				require.True(t, operation_setting.UpstreamPriceSyncConfigWrites.TryLock())
				defer operation_setting.UpstreamPriceSyncConfigWrites.Unlock()
				if scenario == "pause_during_check" {
					g.Status = "paused"
					require.NoError(t, model.SaveTaskGrant(g, g.Revision))
				} else {
					req.CheckedAt++
					refresh()
				}
				return input, 1, true
			}
		}
		operation_setting.UpstreamPriceSyncConfigWrites.Lock()
		defer operation_setting.UpstreamPriceSyncConfigWrites.Unlock()
		ok := checks.confirmWrite(t.Context(), candidate, 1)
		require.Equal(t, scenario == "first_price", ok)
		if ok {
			require.NoError(t, model.ApplyPriceSyncTaskPrice(candidate.Policy, candidate.Change, candidate.Rule.Expr))
		} else {
			require.Equal(t, candidate.Version, read().Version)
			if scenario != "changed_report" {
				require.False(t, taskGrantAllows(candidate))
			}
		}
		return
	}
	cycle("approved")
	r := service.CheckTaskPrice(input, read())
	require.Equal(t, "price", r.State)
	require.True(t, taskGrantAllows(r))
	require.NoError(t, model.ApplyPriceSyncTaskPrice(r.Policy, r.Change, r.Rule.Expr))
	cycle("approved")
	r = service.CheckTaskPrice(input, read())
	require.Equal(t, "synced", r.State)
	if installed {
		require.Equal(t, "installed", g.Source)
		target, valid := taskTargetRatio("demo", 1, 0.12345)
		require.True(t, valid)
		require.Equal(t, 0.1605, target)
		require.True(t, g.UntilRevoked && g.FollowRatio && g.Active(now+8*86400))
		require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"demo":1.43}`))
		common.OptionMap[operation_setting.UpstreamPriceSyncDefaultMarkupOptionKey] = "1.43"
		cycle("approved")
		require.True(t, taskGrantAllows(service.CheckTaskPrice(input, read())))
		common.OptionMap[operation_setting.UpstreamPriceSyncDefaultMarkupOptionKey] = "1.3"
		cycle("approved") // a shared group may still charge a higher ratio
		input.Rules[0].Expr = `tier("clip",u("seconds") * 0.022)`
		cycle("approved")
		r = service.CheckTaskPrice(input, read())
		require.Equal(t, "price", r.State)
		require.True(t, taskGrantAllows(r))
		require.NoError(t, model.ApplyPriceSyncTaskPrice(r.Policy, r.Change, r.Rule.Expr))
		cycle("approved")
		r = service.CheckTaskPrice(input, read())
		require.Equal(t, "synced", r.State)
		require.True(t, taskGrantAllows(r))
		workerVersion = 0
		refresh()
		require.False(t, taskGrantAllows(r))
		workerVersion = 1
		refresh()
		catalogState = "package_revoked"
		cycle("package_revoked")
		require.False(t, taskGrantAllows(r))
		catalogState = "installed_unverified"
		input.Rules[0].Expr = rule.Expr
		cycle("approved")
		r = service.CheckTaskPrice(input, read())
		require.Equal(t, "price", r.State)
		require.True(t, taskGrantAllows(r))
		g.Status = "revoked"
		require.NoError(t, model.SaveTaskGrant(g, g.Revision))
		require.False(t, taskGrantAllows(r))
		require.Error(t, model.ApplyPriceSyncTaskPrice(r.Policy, r.Change, r.Rule.Expr))
		require.Equal(t, r.Version, read().Version)
		return
	}
	input.Rules[0].Expr = `tier("clip",u("seconds") * 0.022)`
	cycle("approved")
	r = service.CheckTaskPrice(input, read())
	require.True(t, taskGrantAllows(r))
	input.Rules[0].Expr = `tier("clip",u("seconds") * 0.023)`
	cycle("outside_grant")
	require.False(t, taskGrantAllows(r))
	input.Rules[0].Expr = rule.Expr
	require.NoError(t, model.DB.Model(&ch).Update("models", "other").Error)
	cycle("sale_removed")
	require.False(t, taskGrantAllows(service.CheckTaskPrice(input, read())))
	// The original grant cannot list this model again. First listing is
	// insufficient even after a new simulation with the same price.
	req.FirstSale = true
	require.Equal(t, "restore_required", simulate(nil).Reason)
	req.FirstSale, req.Restore = false, true
	restore := simulate(nil)
	require.Equal(t, "approved", restore.Reason)
	require.True(t, restore.fresh(req))
	restore.Grant.Status = "active"
	require.NoError(t, model.SaveTaskGrant(restore.Grant, g.Revision))
	req.Revision++
	cycle("approved")
	r = service.CheckTaskPrice(input, read())
	require.Equal(t, "publish", r.State)
	require.True(t, taskGrantAllows(r))
	g.Status = "revoked"
	require.NoError(t, model.SaveTaskGrant(g, g.Revision))
	require.False(t, taskGrantAllows(r))
	require.Error(t, model.PublishPriceSyncTask(r.Policy, r.Channel, r.Version, func(*model.Channel) error { return nil }))
	unchanged, err := model.GetChannelById(ch.Id, false)
	require.NoError(t, err)
	require.Equal(t, "other", unchanged.Models)
}

func TestTaskGrantInstalledPriceOnly(t *testing.T) {
	d := service.TaskDigest("example")
	c := service.TaskPackageCandidate{Plugin: "demo", Version: "1.0", Digest: d, Protocol: "openai_video", Source: "installed"}
	req := grantRequest{}
	require.Equal(t, "installed_review", validateInstalledGrant(req, nil, c, true, true))
	req.TrustInstalled = service.TaskDigest("another")
	require.Equal(t, "outside_grant", validateInstalledGrant(req, nil, c, true, true))
	req.TrustInstalled = d
	require.Empty(t, validateInstalledGrant(req, nil, c, true, true))
	require.Equal(t, "route_conflict", validateInstalledGrant(req, nil, c, false, true))
	require.Equal(t, "route_conflict", validateInstalledGrant(req, nil, c, true, false))
	for _, bad := range []grantRequest{{Install: true}, {Bind: true}, {Restore: true}, {FirstSale: true}} {
		bad.TrustInstalled = d
		require.Equal(t, "route_conflict", validateInstalledGrant(bad, nil, c, true, true))
	}
	g := &model.PriceSyncTaskGrant{Plugin: c.Plugin, Version: c.Version, Digest: d, Protocol: c.Protocol, Source: c.Source, InitiallyListed: true, InitiallyBound: true}
	require.Empty(t, validateInstalledGrant(grantRequest{}, g, c, true, true))
	c.Version = "new"
	require.Equal(t, "outside_grant", validateInstalledGrant(grantRequest{}, g, c, true, true))
	c.Source = "official"
	require.Equal(t, "outside_grant", validateInstalledGrant(req, nil, c, true, true))
	require.Equal(t, "outside_grant", validateInstalledGrant(grantRequest{}, g, c, true, true))
}
