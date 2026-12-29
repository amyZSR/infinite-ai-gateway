package controller

import (
	"bufio"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/authz"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// setupUpstreamPriceSyncTest opens an options table and restores the option
// map, the registered settings and the group ratio maps the test changes.
func setupUpstreamPriceSyncTest(t *testing.T) {
	t.Helper()
	db := setupModelListControllerTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.Option{}))
	originalOptionMap := common.OptionMap
	originalConfigs := config.GlobalConfig.ExportAllConfigs()
	originalGroupRatio := ratio_setting.GroupRatio2JSONString()
	originalGroupGroupRatio := ratio_setting.GroupGroupRatio2JSONString()
	t.Cleanup(func() {
		common.OptionMap = originalOptionMap
		require.NoError(t, config.GlobalConfig.LoadFromDB(originalConfigs))
		require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(originalGroupRatio))
		require.NoError(t, ratio_setting.UpdateGroupGroupRatioByJSONString(originalGroupGroupRatio))
	})
	common.OptionMap = map[string]string{}
}

func storedOption(t *testing.T, key string) string {
	t.Helper()
	var option model.Option
	require.NoError(t, model.DB.Where("key = ?", key).First(&option).Error)
	return option.Value
}

func priceSyncRevision(t *testing.T) string {
	t.Helper()
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodGet, "/api/upstream_price_sync/revision", nil)
	GetUpstreamPriceSyncRevision(ctx)
	require.Equal(t, http.StatusOK, recorder.Code)
	var response struct {
		Success bool `json:"success"`
		Data    struct {
			Revision string `json:"revision"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	require.True(t, response.Success)
	require.Len(t, response.Data.Revision, 32)
	return response.Data.Revision
}

// This is the dashboard's Continue path. Fetch methods and verify through
// the HTTP handlers instead of issuing a proof directly in the fixture.
func TestPriceSyncTaskApprovalVerification(t *testing.T) {
	user, _ := setupAccessTokenAudit(t)
	hash, err := common.Password2Hash("example-verification-only")
	require.NoError(t, err)
	require.NoError(t, model.DB.Model(user).Updates(map[string]any{"role": common.RoleRootUser, "password": hash}).Error)
	require.NoError(t, model.DB.AutoMigrate(&model.PriceSyncTaskPolicy{}))
	encrypted := common.PasswordLoginEncryptionEnabled
	common.PasswordLoginEncryptionEnabled = false
	t.Cleanup(func() { common.PasswordLoginEncryptionEnabled = encrypted })

	router := newAccessTokenTestRouter()
	const path = "/api/option/price_sync/task_policy"
	const scope = "price_sync.task.approve"
	const discovery = "/api/verify/methods?scope=" + scope
	router.PUT(path, middleware.RootAuth(), ApproveTaskPricePolicy)
	identity, browser := createAccessTokenTestSession(t, user.Id, "example-review")
	_, other := createAccessTokenTestSession(t, user.Id, "example-other")
	policy := model.PriceSyncTaskPolicy{UpstreamID: "example", GroupName: "demo", ModelName: "example-video", Enabled: true}
	policy.Scope = service.TaskScope(policy.UpstreamID, policy.GroupName, policy.ModelName)
	require.NoError(t, model.SavePriceSyncTaskPolicy(policy))

	methods := decodeSecurityEnrollmentResponse(t, accessTokenRequest(router, "GET", discovery, browser, "", ""))
	require.True(t, methods.Success, methods.Message)
	var options service.VerificationRequirements
	require.NoError(t, common.Unmarshal(methods.Data, &options))
	require.Equal(t, scope, options.Scope)
	require.Len(t, options.Methods, 1)
	require.Equal(t, "password", options.Methods[0].Method)
	require.True(t, options.Methods[0].Available)

	verify := func() string {
		body := `{"scope":"price_sync.task.approve","method":"password","password":"example-verification-only"}`
		result := decodeSecurityEnrollmentResponse(t, accessTokenRequest(router, "POST", "/api/verify", browser, "", body))
		require.True(t, result.Success, result.Message)
		var proof service.SecurityProof
		require.NoError(t, common.Unmarshal(result.Data, &proof))
		require.Equal(t, scope, proof.Scope)
		require.NotEmpty(t, proof.ProofToken)
		return proof.ProofToken
	}
	bad := accessTokenRequest(router, "POST", "/api/verify", browser, "", `{"scope":"price_sync.task.approve","method":"password","password":"invalid-example"}`)
	require.False(t, decodeSecurityEnrollmentResponse(t, bad).Success)
	require.NotContains(t, bad.Body.String(), "proof_token")

	// A stale review must reach the pricing guard after proof validation
	// without contacting any upstream or changing the saved policy.
	const stale = `{"upstream_id":"example","group":"demo","model":"example-video","revision":1,"enabled":true,"batch":"expired","checked_at":1,"channel_id":7}`
	const disable = `{"upstream_id":"example","group":"demo","model":"example-video","revision":1,"enabled":false}`
	for _, token := range []string{"", issuePriceSyncTokenProof(t, identity)} {
		require.Equal(t, http.StatusForbidden, accessTokenRequest(router, "PUT", path, browser, token, stale).Code)
	}
	first := verify()
	review := accessTokenRequest(router, "PUT", path, browser, first, stale)
	require.Equal(t, http.StatusConflict, review.Code, review.Body.String())
	require.Contains(t, review.Body.String(), "TASK_REPORT_EXPIRED")
	// Cross a scheduled check with the same content. This fixture has no
	// upstream configured, so the live check must still reject the request.
	t.Run("unchanged batch reaches live checks", func(t *testing.T) {
		original := common.OptionMap
		common.OptionMap = map[string]string{}
		t.Cleanup(func() { common.OptionMap = original })
		now := time.Now().Unix()
		common.OptionMap[operation_setting.UpstreamPriceSyncReportOptionKey] = fmt.Sprintf(`{"task_pricing":{"batch":"0123456789abcdef","total":1,"checked_at":%d,"config_revision":"%s","rows":[{}]}}`, now, taskSettingsRevision())
		body := fmt.Sprintf(`{"upstream_id":"example","group":"demo","model":"example-video","revision":1,"enabled":true,"batch":"0123456789abcdef","checked_at":%d,"channel_id":7,"evidence":"example-review"}`, now-5)
		result := accessTokenRequest(router, "PUT", path, browser, verify(), body)
		require.Equal(t, http.StatusConflict, result.Code)
		require.Contains(t, result.Body.String(), "TASK_CHANNEL_CHANGED")
	})
	require.Equal(t, http.StatusForbidden, accessTokenRequest(router, "PUT", path, browser, first, disable).Code)
	proof := verify()
	require.Equal(t, http.StatusForbidden, accessTokenRequest(router, "PUT", path, other, proof, disable).Code)
	saved, err := model.GetPriceSyncTaskPolicy(policy.Scope)
	require.NoError(t, err)
	require.True(t, saved.Enabled)
	result := decodeSecurityEnrollmentResponse(t, accessTokenRequest(router, "PUT", path, browser, proof, disable))
	require.True(t, result.Success, result.Message)
	saved, err = model.GetPriceSyncTaskPolicy(policy.Scope)
	require.NoError(t, err)
	require.False(t, saved.Enabled)
	require.EqualValues(t, 2, saved.Revision)
	require.Equal(t, http.StatusForbidden, accessTokenRequest(router, "PUT", path, browser, proof, disable).Code)
	require.NoError(t, model.DB.Model(user).Update("role", common.RoleAdminUser).Error)
	require.Equal(t, http.StatusForbidden, accessTokenRequest(router, "GET", discovery, browser, "", "").Code)
}

func TestPriceSyncTaskFromApprovalToPublication(t *testing.T) {
	setupUpstreamPriceSyncTest(t)
	require.NoError(t, model.DB.AutoMigrate(&model.TaskPlugin{}, &model.PriceSyncTaskPolicy{}, &model.SystemTask{}, &model.Task{}))
	address := "https://upstream.example"
	setting := `{"unrelated":"preserved","future_id":9007199254740993}`
	ch := model.Channel{Id: 1, Name: "example", Type: 60, Models: "example-text", BaseURL: &address, Group: "demo", Setting: &setting, Status: 1}
	require.NoError(t, model.DB.Create(&ch).Error)
	common.OptionMap[operation_setting.UpstreamPriceSyncUpstreamsOptionKey] = `[{"id":"demo","base_url":"https://upstream.example","enabled":true}]`
	common.OptionMap[operation_setting.UpstreamPriceSyncChannelsOptionKey] = `[{"channel_id":1,"upstream_id":"demo","upstream_group":"demo","auto_apply":true}]`
	common.OptionMap[operation_setting.UpstreamPriceSyncLockedOptionKey] = "false"
	common.OptionMap[operation_setting.UpstreamPriceSyncEnabledOptionKey] = "true"
	rule := service.TaskRule{Mode: "tiered_expr", Expr: `tier("video",u("seconds") * 0.02)`, Fields: map[string]jsplugin.UsageFieldSchema{"seconds": {Type: "number", Unit: "second"}}}
	input := service.TaskPriceInput{Model: "example-task-video", UpstreamID: "demo", Group: "demo", ChannelID: 1, Rules: []service.TaskRule{rule}}
	check := func() service.TaskPriceResult {
		snap, err := model.GetModelPricingSnapshot([]string{input.Model})
		require.NoError(t, err)
		return service.CheckTaskPrice(input, snap.Entries[0])
	}
	first := check()
	require.Equal(t, "plugin_missing", first.State)
	require.NotNil(t, first.Adapter)
	p := model.PriceSyncTaskPolicy{Scope: service.TaskScope("demo", "demo", input.Model), UpstreamID: "demo", GroupName: "demo", ModelName: input.Model, Plugin: first.Adapter.Key, Version: first.Adapter.Version, Digest: first.Adapter.Digest, Protocol: first.Adapter.Protocol, AddressHash: service.TaskDigest(address), Contract: first.Contracts[""], Enabled: true, Bind: true, Install: true, Evidence: "fixture"}
	require.Empty(t, singleReviewIssue(first, p))
	unbound := p
	unbound.Bind = false
	assert.Equal(t, "TASK_CHANNEL_CHANGED", singleReviewIssue(first, unbound))
	require.NoError(t, model.SavePriceSyncTaskPolicy(p))
	prep := check()
	require.Equal(t, "prepare", prep.State)
	claimed, err := model.ClaimPriceSyncInstall(prep.Policy)
	require.NoError(t, err)
	require.True(t, claimed)
	claimed, err = model.ClaimPriceSyncInstall(prep.Policy)
	require.NoError(t, err)
	require.False(t, claimed)
	require.True(t, taskRatioAllowed(taskWriteRequest{Item: input, TargetRatio: 1.3, UpstreamRatio: 1}, 1.3))
	require.False(t, taskRatioAllowed(taskWriteRequest{Item: input, TargetRatio: 1, UpstreamRatio: 1}, 1.3))
	runPriceSyncInstall(prep.Policy, rule, input, "expired")
	require.Equal(t, "approval_changed", check().Policy.JobState)
	require.Equal(t, "prepare", check().State)
	runPriceSyncInstall(prep.Policy, rule, input, taskSettingsRevision())
	t.Cleanup(func() {
		model.DB.Where(&model.TaskPlugin{Key: p.Plugin}).Delete(&model.TaskPlugin{})
		SyncTaskPluginsOnceContext(context.Background())
	})
	priced := check()
	require.Equal(t, "price", priced.State, "install state %s", priced.Policy.JobState)
	require.NoError(t, model.ApplyPriceSyncTaskPrice(priced.Policy, priced.Change, rule.Expr))
	require.ErrorIs(t, model.ApplyPriceSyncTaskPrice(priced.Policy, priced.Change, rule.Expr), model.ErrModelPricingConflict)
	ready := check()
	require.Equal(t, "publish", ready.State)
	require.NoError(t, model.PublishPriceSyncTask(ready.Policy, ready.Channel, ready.Version, func(channel *model.Channel) error { return validateChannel(channel, false) }))
	published := check()
	require.Equal(t, "synced", published.State)
	require.True(t, canEnableTaskChannel(ch.Id))
	require.Equal(t, ready.Policy.Revision+1, published.Policy.Revision)
	require.Error(t, model.PublishPriceSyncTask(ready.Policy, published.Channel, ready.Version, nil))
	for _, state := range []string{"image_submit_404", "upstream_model_unavailable", "usage_unverified"} {
		require.NoError(t, model.DB.Model(&model.PriceSyncTaskPolicy{}).Where("scope = ?", p.Scope).Update("job_state", state).Error)
		blocked := check()
		require.Equal(t, "verification_required", blocked.State)
		require.Equal(t, state != "image_submit_404", blocked.Unsafe)
		require.False(t, canEnableTaskChannel(ch.Id))
		require.ErrorIs(t, model.PublishPriceSyncTask(published.Policy, published.Channel, published.Version, nil), model.ErrModelPricingConflict)
	}
	require.NoError(t, model.DB.Model(&model.PriceSyncTaskPolicy{}).Where("scope = ?", p.Scope).Update("job_state", "").Error)
	bindingsKey := operation_setting.UpstreamPriceSyncChannelsOptionKey
	original := common.OptionMap[bindingsKey]
	for _, changed := range []string{
		strings.Replace(original, `"upstream_group":"demo"`, `"upstream_group":"other"`, 1),
		strings.Replace(original, `"auto_apply":true`, `"auto_apply":false`, 1),
	} {
		common.OptionMap[bindingsKey] = changed
		require.False(t, canEnableTaskChannel(ch.Id))
	}
	common.OptionMap[bindingsKey] = original
	require.NoError(t, model.DB.Model(&model.Channel{}).Where("id = ?", ch.Id).Update("model_mapping", `{"example-task-video":"other"}`).Error)
	require.False(t, canEnableTaskChannel(ch.Id))
	require.NoError(t, model.DB.Model(&model.Channel{}).Where("id = ?", ch.Id).Update("model_mapping", nil).Error)
	require.True(t, canEnableTaskChannel(ch.Id))
	require.Contains(t, *published.Channel.Setting, "preserved")
	require.Contains(t, *published.Channel.Setting, "9007199254740993")
	require.True(t, service.TaskSubmitRouteReady(jsplugin.DefaultRegistry.Generation(), p.Plugin, input.Model, p.Protocol))
	require.False(t, service.TaskSubmitRouteReady(jsplugin.DefaultRegistry.Generation(), p.Plugin, input.Model, "openai_image"))
	require.True(t, published.Channel.GetSetting().BindsTaskPlugin(p.Plugin))
	require.ElementsMatch(t, []string{input.Model, "example-text"}, published.Channel.GetModels())
	expr, override, ok := billing_setting.ResolveTaskBillingExpr(p.Plugin, input.Model, "")
	require.True(t, ok && override)
	require.Equal(t, rule.Expr, expr)
	// The model plaza reads the public pricing snapshot, not the management draft.
	listed := false
	for _, item := range model.GetPricing() {
		if item.ModelName != input.Model {
			continue
		}
		require.Contains(t, item.EnableGroup, "demo")
		require.Len(t, item.BillingPluginVariants, 1)
		require.Equal(t, p.Plugin, item.BillingPluginVariants[0].PluginKey)
		require.Equal(t, rule.Expr, item.BillingPluginVariants[0].BillingExpr)
		listed = true
	}
	require.True(t, listed)
	// The operator has removed the plugin. An old approval cannot bind it again.
	require.NoError(t, model.DB.Model(&model.Channel{}).Where("id = ?", ch.Id).Update("setting", setting).Error)
	require.Equal(t, "binding_required", check().State)
	require.False(t, canEnableTaskChannel(ch.Id))
	require.NoError(t, model.DB.Model(&model.Channel{}).Where("id = ?", ch.Id).Update("setting", *published.Channel.Setting).Error)
	require.Equal(t, "synced", check().State)
	input.Rules[0].Expr = `tier("video",u("seconds") * 0.04)`
	require.Equal(t, "price", check().State)
	input.Rules[0].Fields["seconds"] = jsplugin.UsageFieldSchema{Type: "number", Unit: "credit"}
	require.Equal(t, "verification_required", check().State)
	input.Rules[0].Fields["seconds"] = jsplugin.UsageFieldSchema{Type: "number", Unit: "second"}
	other := model.Channel{Id: 2, Name: "other", Type: 60, Models: input.Model, BaseURL: &address, Group: "other", Setting: published.Channel.Setting, Status: 1}
	require.NoError(t, model.DB.Create(&other).Error)
	require.ErrorIs(t, model.PublishPriceSyncTask(published.Policy, &other, published.Version, nil), model.ErrModelPricingConflict)
	require.Equal(t, "price_conflict", check().State)
	require.NoError(t, model.DB.Model(&model.PriceSyncTaskPolicy{}).Where("scope = ?", p.Scope).Update("job_state", "usage_unverified").Error)
	require.True(t, check().Unsafe)
	require.False(t, canEnableTaskChannel(ch.Id))
	common.OptionMap[bindingsKey] = strings.Replace(original, `"channel_id":1`, `"channel_id":2`, 1)
	input.ChannelID = other.Id
	replacement := check()
	require.Equal(t, "binding_required", replacement.State)
	require.False(t, replacement.Unsafe)
	require.False(t, canEnableTaskChannel(other.Id))
	input.ChannelID = ch.Id
	common.OptionMap[bindingsKey] = original
	require.NoError(t, model.DB.Model(&model.Channel{}).Where("id = ?", ch.Id).Update("setting", setting).Error)
	require.False(t, check().Unsafe)
	require.NoError(t, model.DB.Model(&model.Channel{}).Where("id = ?", ch.Id).Update("setting", *published.Channel.Setting).Error)
	stopped := check().Policy
	stopped.Enabled = false
	require.NoError(t, model.SavePriceSyncTaskPolicy(stopped))
	require.ErrorIs(t, model.SavePriceSyncTaskPolicy(stopped), model.ErrModelPricingConflict)
	require.Equal(t, "stopped", check().State)
	require.False(t, canEnableTaskChannel(ch.Id))
}

func TestPriceSyncMissingGroupRemoval(t *testing.T) {
	for _, mode := range []string{"exclusive", "shared", "pending", "rollback", "stale", "locked", "protected", "remapped", "lost_binding", "conflict", "multiple_groups", "auto_off"} {
		t.Run(mode, func(t *testing.T) {
			setupUpstreamPriceSyncTest(t)
			require.NoError(t, model.DB.AutoMigrate(&model.Channel{}, &model.Ability{}, &model.Task{}, &model.PriceSyncTaskPolicy{}, &model.SystemTask{}))
			original := setting.UserUsableGroups2JSONString()
			auto := setting.AutoGroups2JsonString()
			t.Cleanup(func() {
				require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(original))
				require.NoError(t, setting.UpdateAutoGroupsByJsonString(auto))
			})
			address := "https://upstream.example"
			group := "retired"
			if mode == "protected" {
				group = "default"
			}
			ch := model.Channel{Id: 7, Name: "example", Type: 60, Models: "demo", Group: group, BaseURL: &address, Status: 1}
			if mode == "multiple_groups" {
				ch.Group = "retired,other"
			}
			if mode == "remapped" {
				mapping := `{"demo":"other"}`
				ch.ModelMapping = &mapping
			}
			require.NoError(t, model.DB.Create(&ch).Error)
			require.NoError(t, ch.AddAbilities(nil))
			if mode == "shared" {
				require.NoError(t, model.DB.Create(&model.Channel{Id: 9, Type: 60, Group: "other,retired", Status: 2}).Error)
			}
			if mode == "pending" {
				require.NoError(t, model.DB.Create(&model.Task{ChannelId: 7, Status: model.TaskStatusInProgress}).Error)
			}
			policy := model.PriceSyncTaskPolicy{Scope: "test", UpstreamID: "demo", GroupName: "source", ModelName: "demo", Enabled: true, Revision: 1}
			require.NoError(t, model.DB.Create(&policy).Error)
			bindKey := operation_setting.UpstreamPriceSyncChannelsOptionKey
			options := map[string]string{
				operation_setting.UpstreamPriceSyncUpstreamsOptionKey: `[{"id":"demo","name":"Example","base_url":"https://upstream.example","enabled":true}]`,
				operation_setting.UpstreamPriceSyncEnabledOptionKey:   "true",
				operation_setting.UpstreamPriceSyncLockedOptionKey:    "false",
				bindKey:      `[{"channel_id":7,"upstream_id":"demo","upstream_group":"source","auto_apply":true}]`,
				"GroupRatio": `{"retired":1.3,"other":1}`, "UserUsableGroups": `{"retired":"demo","other":"other"}`,
				"GroupGroupRatio": `{"vip":{"retired":1.1,"other":0.9}}`,
				"group_ratio_setting.group_special_usable_group": `{"vip":{"+:retired":"example","+:other":"ok"}}`,
				"AutoGroups": `["other","retired"]`,
			}
			if mode == "locked" {
				options[operation_setting.UpstreamPriceSyncLockedOptionKey] = "true"
			}
			if mode == "auto_off" {
				options[bindKey] = strings.Replace(options[bindKey], `"auto_apply":true`, `"auto_apply":false`, 1)
			}
			if mode == "conflict" {
				options["group_ratio_setting.group_ratio"] = `{"retired":1.3,"other":2}`
			}
			if mode == "exclusive" {
				common.OptionMap["group_ratio_setting.group_ratio"] = `{"default":1}`
			}
			for k, v := range options {
				common.OptionMap[k] = v
				require.NoError(t, model.DB.Create(&model.Option{Key: k, Value: v}).Error)
			}
			if mode == "rollback" {
				require.NoError(t, model.DB.Exec("CREATE TRIGGER prevent_remove BEFORE DELETE ON channels BEGIN SELECT RAISE(ABORT,'example'); END").Error)
			}
			if mode == "lost_binding" {
				require.NoError(t, model.DB.Where(map[string]any{"key": bindKey}).Delete(&model.Option{}).Error)
			}
			binding := operation_setting.UpstreamPriceSyncChannels()[0]
			if mode == "stale" {
				binding.UpstreamGroup = "changed"
			}
			up, ok := service.TaskSource("demo")
			require.True(t, ok)
			removed, shared, err := model.RemovePriceSyncGroup(binding, up, group)
			var channels, abilities int64
			require.NoError(t, model.DB.Model(&model.Channel{}).Where("id = ?", 7).Count(&channels).Error)
			require.NoError(t, model.DB.Model(&model.Ability{}).Where("channel_id = ?", 7).Count(&abilities).Error)
			after, getErr := model.GetPriceSyncTaskPolicy(policy.Scope)
			require.NoError(t, getErr)
			if mode != "exclusive" && mode != "shared" {
				require.Error(t, err)
				if mode == "pending" {
					require.ErrorIs(t, err, model.ErrPriceSyncPendingTasks)
				}
				require.EqualValues(t, 1, channels)
				require.EqualValues(t, len(ch.GetGroups()), abilities)
				require.True(t, after.Enabled)
				if mode != "lost_binding" {
					require.Equal(t, options[bindKey], storedOption(t, bindKey))
				} else {
					var count int64
					require.NoError(t, model.DB.Model(&model.Option{}).Where(map[string]any{"key": bindKey}).Count(&count).Error)
					require.Zero(t, count)
				}
				require.Equal(t, options["GroupRatio"], storedOption(t, "GroupRatio"))
				return
			}
			require.NoError(t, err)
			require.Equal(t, 7, removed.Id)
			require.Zero(t, channels)
			require.Zero(t, abilities)
			require.False(t, after.Enabled)
			require.JSONEq(t, "[]", storedOption(t, bindKey))
			require.Empty(t, operation_setting.UpstreamPriceSyncChannels())
			require.Equal(t, mode == "shared", shared)
			if shared {
				require.Equal(t, options["UserUsableGroups"], storedOption(t, "UserUsableGroups"))
				require.Equal(t, options["GroupRatio"], storedOption(t, "GroupRatio"))
				return
			}
			for _, key := range []string{"GroupRatio", "group_ratio_setting.group_ratio", "GroupGroupRatio", "group_ratio_setting.group_group_ratio", "AutoGroups", "UserUsableGroups", "group_ratio_setting.group_special_usable_group"} {
				require.NotContains(t, storedOption(t, key), "retired", key)
				require.Contains(t, storedOption(t, key), "other", key)
			}
			require.False(t, ratio_setting.ContainsGroupRatio("retired"))
			require.NotContains(t, service.GetUserUsableGroups("vip"), "retired")
			require.Contains(t, service.GetUserUsableGroups("vip"), "other")
			require.False(t, setting.ContainsAutoGroup("retired"))
		})
	}
}

func TestPriceSyncComparisonRequiresBrowserSession(t *testing.T) {
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/option/price_sync/task_compare", strings.NewReader("{}"))
	c.Request.Header.Set("Authorization", "Bearer example-worker")
	CompareTaskPrices(c)
	require.Equal(t, http.StatusForbidden, recorder.Code)
	require.Equal(t, "no-store", recorder.Header().Get("Cache-Control"))
}

func TestPriceSyncRemoveGroupRequiresWorkerLock(t *testing.T) {
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/option/price_sync/remove_group", strings.NewReader("{}"))
	RemoveMissingPriceSyncGroup(c)
	require.Equal(t, http.StatusForbidden, recorder.Code)
}

func TestPriceSyncTaskBatchGuards(t *testing.T) {
	setupUpstreamPriceSyncTest(t)
	require.NoError(t, model.DB.AutoMigrate(&model.TaskPlugin{}, &model.PriceSyncTaskPolicy{}, &model.SystemTask{}, &model.Task{}))
	addr := "https://upstream.example"
	rule := service.TaskRule{Mode: "tiered_expr", Expr: `tier("clip",u("seconds") * 0.02)`, Fields: map[string]jsplugin.UsageFieldSchema{"seconds": {Type: "number", Unit: "second"}}}
	adapter := service.TaskAdapterFor("demo-first", rule)
	require.NotNil(t, adapter)
	source := strings.Replace(string(adapter.Source), "[profile.model]", `["demo-first","demo-second"]`, 1)
	key := adapter.Key
	require.NoError(t, model.SaveTaskPlugin(&model.TaskPlugin{Key: key, Version: adapter.Version, Enabled: true, Active: true, Source: model.LongText(source), SourceHash: fmt.Sprintf("%x", sha256.Sum256([]byte(source)))}))
	SyncTaskPluginsOnceContext(context.Background())
	t.Cleanup(func() {
		model.DB.Where(&model.TaskPlugin{Key: key}).Delete(&model.TaskPlugin{})
		SyncTaskPluginsOnceContext(context.Background())
	})
	setting := fmt.Sprintf(`{"task_extend_plugin_keys":[%q]}`, key)
	ch := model.Channel{Id: 1, Name: "fixture", Type: 60, Models: "demo-first", Group: "demo", Status: 1, BaseURL: &addr, Setting: &setting}
	require.NoError(t, model.DB.Create(&ch).Error)
	common.OptionMap[operation_setting.UpstreamPriceSyncUpstreamsOptionKey] = `[{"id":"demo","base_url":"https://upstream.example","enabled":true,"excluded_groups":["excluded"]}]`
	common.OptionMap[operation_setting.UpstreamPriceSyncChannelsOptionKey] = `[{"channel_id":1,"upstream_id":"demo","upstream_group":"demo","auto_apply":true}]`
	common.OptionMap[operation_setting.UpstreamPriceSyncLockedOptionKey] = "false"
	common.OptionMap[operation_setting.UpstreamPriceSyncEnabledOptionKey] = "true"
	var items []taskBatchApproval
	for _, name := range []string{"demo-first", "demo-second"} {
		input := service.TaskPriceInput{Model: name, Group: "demo", ChannelID: 1, UpstreamID: "demo", Rules: []service.TaskRule{rule}}
		snap, err := model.GetModelPricingSnapshot([]string{name})
		require.NoError(t, err)
		require.NoError(t, model.UpdateModelPricing([]model.ModelPricingChange{{ModelName: name, ExpectedVersion: snap.Entries[0].Version, Pricing: model.PricingValues{"billing_setting.billing_mode": "tiered_expr", "billing_setting.billing_expr": rule.Expr}}}))
		snap, err = model.GetModelPricingSnapshot([]string{name})
		require.NoError(t, err)
		entry := snap.Entries[0]
		r := service.CheckTaskPrice(input, entry)
		require.Equal(t, "approval_required", r.State)
		require.True(t, r.PriceCurrent)
		require.True(t, currentTaskRuntime(r))
		review := input
		review.Rules = []service.TaskRule{{Mode: rule.Mode, Fields: rule.Fields}}
		items = append(items, taskBatchApproval{Input: review, Version: entry.Version, PriceHash: r.PriceHash, Policy: model.PriceSyncTaskPolicy{ModelName: name, GroupName: "demo", UpstreamID: "demo", Enabled: true, Plugin: key, Version: r.PluginVersion, Digest: r.SHA256, Contract: r.Contracts[""], Protocol: r.Protocols[0], Evidence: "example-" + name}})
		approval := items[len(items)-1].Policy
		require.Empty(t, singleReviewIssue(r, approval))
		wrongProtocol := approval
		wrongProtocol.Protocol = "unsupported"
		assert.Equal(t, "TASK_PLUGIN_CHANGED", singleReviewIssue(r, wrongProtocol))
		entry.Configured[billing_setting.PluginBillingExprOption] = map[string]any{key: `tier("clip", 4)`}
		require.False(t, service.CheckTaskPrice(input, entry).PriceCurrent)
		assert.Equal(t, "TASK_RULE_CHANGED", singleReviewIssue(service.CheckTaskPrice(input, entry), approval))
		input.Rules = []service.TaskRule{rule, {Branch: "alternate", Mode: "tiered_expr", Expr: `tier("clip",u("other"))`}}
		choice := service.CheckTaskPrice(input, entry)
		require.Equal(t, "branch_ambiguous", choice.State)
		require.NotEmpty(t, choice.SHA256)
		require.NotEmpty(t, choice.BranchIssues["alternate"])
		require.False(t, choice.PriceCurrent)
		input.ChannelID = 0
		input.Group = "excluded"
		input.InspectOnly = true
		require.Equal(t, "branch_ambiguous", service.CheckTaskPrice(input, entry).State)
		input.ChannelID = 1
		input.Group = "demo"
		require.False(t, taskWriteAllowed(input))
	}
	for _, mutate := range []func(*taskBatchApproval){
		func(i *taskBatchApproval) { i.Policy.Evidence = " " },
		func(i *taskBatchApproval) { i.Policy.Install = true },
		func(i *taskBatchApproval) { i.Policy.Bind = true },
		func(i *taskBatchApproval) { i.Input.InspectOnly = true },
		func(i *taskBatchApproval) { i.Input.ChannelID = 2 },
		func(i *taskBatchApproval) { i.Policy.Digest = "stale" },
		func(i *taskBatchApproval) { i.Policy.Contract = "stale" },
		func(i *taskBatchApproval) { i.Version = "stale" },
		func(i *taskBatchApproval) { i.PriceHash = "stale" },
		func(i *taskBatchApproval) { *i = items[0] },
	} {
		bad := items[1]
		mutate(&bad)
		_, ok := checkTaskBatch([]taskBatchApproval{items[0], bad})
		require.False(t, ok)
	}
	for _, n := range []int{1, 21} {
		_, ok := checkTaskBatch(make([]taskBatchApproval, n))
		assert.False(t, ok)
	}
	policies, ok := checkTaskBatch(items)
	require.True(t, ok)
	require.Error(t, model.CreatePriceSyncTaskPolicies([]model.PriceSyncTaskPolicy{policies[0], policies[0]}))
	saved, err := model.GetPriceSyncTaskPolicy(policies[0].Scope)
	require.NoError(t, err)
	require.Empty(t, saved.Scope)
	require.NoError(t, model.CreatePriceSyncTaskPolicies(policies))
	for _, p := range policies {
		saved, err = model.GetPriceSyncTaskPolicy(p.Scope)
		require.NoError(t, err)
		require.EqualValues(t, 1, saved.Revision)
		require.Zero(t, saved.VerifiedChannel)
	}
	_, ok = checkTaskBatch(items)
	require.False(t, ok)
	// Even a malformed single-model approval must not authorize taking an
	// existing listing offline before that policy has ever published it.
	bad := items[0].Input
	bad.Rules = []service.TaskRule{{Mode: "tiered_expr", Expr: `tier("clip",u("size"))`}}
	snap, err := model.GetModelPricingSnapshot([]string{bad.Model})
	require.NoError(t, err)
	require.NoError(t, model.DB.Model(&model.PriceSyncTaskPolicy{}).Where("scope = ?", policies[0].Scope).Update("contract", service.CheckTaskPrice(bad, snap.Entries[0]).Contracts[""]).Error)
	rejected := service.CheckTaskPrice(bad, snap.Entries[0])
	require.Equal(t, "usage_mismatch", rejected.State)
	require.False(t, rejected.Unsafe)
}

func TestUpdateOptionValidatesUpstreamPriceSyncSettings(t *testing.T) {
	setupUpstreamPriceSyncTest(t)
	channelsKey := operation_setting.UpstreamPriceSyncChannelsOptionKey
	commandKey := operation_setting.UpstreamPriceSyncCommandOptionKey
	reportKey := operation_setting.UpstreamPriceSyncReportOptionKey

	limitKey := operation_setting.UpstreamPriceSyncMaxRatioOptionKey
	defaultMarkupKey := operation_setting.UpstreamPriceSyncDefaultMarkupOptionKey
	upstreamsKey := operation_setting.UpstreamPriceSyncUpstreamsOptionKey
	templateKey := operation_setting.UpstreamPriceSyncAutoChannelOptionKey
	notifyKey := operation_setting.UpstreamPriceSyncNotifyOptionKey

	steps := []struct {
		name      string
		key       string
		value     string
		wantError string
	}{
		{"markup below the upstream cost", channelsKey, `[{"channel_id":3,"upstream_group":"GPT-Plus","markup":0.99}]`, "The markup of channel 3 must be from 1 to 10"},
		{"mistyped markup", channelsKey, `[{"channel_id":3,"upstream_group":"GPT-Plus","markup":13}]`, "The markup of channel 3 must be from 1 to 10"},
		{"channel listed twice", channelsKey, `[{"channel_id":3,"upstream_group":"A","markup":1.3},{"channel_id":3,"upstream_group":"B","markup":1.3}]`, "Each synced channel needs its own channel ID"},
		{"upstream group with a trailing space", channelsKey, `[{"channel_id":3,"upstream_group":"GPT-Plus ","markup":1.3}]`, "Channel 3 needs an upstream group name of up to 64 characters without leading or trailing spaces"},
		{"negative ratio limit", channelsKey, `[{"channel_id":3,"upstream_group":"GPT-Plus","markup":1.3,"max_ratio":-1}]`, "The ratio limit of channel 3 must be 0 or more"},
		{"channels not in a list", channelsKey, `{"3":"GPT-Plus"}`, "The synced channels must be a JSON list"},
		{"save channels, one with the default markup", channelsKey, `[{"channel_id":3,"upstream_group":"GPT-Plus","markup":1.05,"max_ratio":1,"auto_apply":true},{"channel_id":4,"upstream_id":"main","upstream_group":"Qwen","markup":0,"auto_apply":true,"auto_created":true}]`, ""},
		{"negative default limit", limitKey, "-0.01", "The ratio limit must be 0 or more"},
		{"default limit", limitKey, "1.2", ""},
		{"default markup at cost", defaultMarkupKey, "1", ""},
		{"channel markup at cost", channelsKey, `[{"channel_id":3,"upstream_group":"GPT-Plus","markup":1}]`, ""},
		{"poll interval too short", operation_setting.UpstreamPriceSyncPollSecondsOptionKey, "4", "The revision poll interval must be a whole number from 5 to 600 seconds"},
		{"upstream interval not a whole number", operation_setting.UpstreamPriceSyncUpstreamSecondsOptionKey, "90.5", "The upstream read interval must be a whole number from 60 to 86400 seconds"},
		{"full check every week", operation_setting.UpstreamPriceSyncFullSecondsOptionKey, "604800", ""},
		{"drop share above 1", operation_setting.UpstreamPriceSyncMaxDropRatioOptionKey, "1.5", "The share must be from 0 to 1"},
		{"upstream with a trailing slash", upstreamsKey, `[{"id":"main","name":"Main","base_url":"https://upstream.example/","enabled":true}]`, "The address of upstream Main must be an https address without a trailing slash"},
		{"upstream over plain http", upstreamsKey, `[{"id":"main","name":"Main","base_url":"http://upstream.example","enabled":true}]`, "The address of upstream Main must be an https address without a trailing slash"},
		{"upstream over plain http at a public address", upstreamsKey, `[{"id":"main","name":"Main","base_url":"http://203.0.113.9:3000","enabled":true}]`, "The address of upstream Main must be an https address without a trailing slash"},
		{"upstream over plain http inside the server", upstreamsKey, `[{"id":"a","name":"A","base_url":"http://upstream:3000"},{"id":"b","name":"B","base_url":"http://10.0.0.8:3000"}]`, ""},
		{"upstream id with capitals", upstreamsKey, `[{"id":"Main","name":"Main","base_url":"https://upstream.example","enabled":true}]`, "Each upstream needs its own ID of lowercase letters, digits and dashes"},
		{"two upstreams at one address", upstreamsKey, `[{"id":"a","name":"A","base_url":"https://upstream.example"},{"id":"b","name":"B","base_url":"https://upstream.example"}]`, "Upstream B has the address of another upstream"},
		{"group prefix with a comma", upstreamsKey, `[{"id":"main","name":"Main","base_url":"https://upstream.example","group_prefix":"a,b"}]`, "The group prefix of upstream Main must be up to 32 characters without spaces at either end or commas"},
		{"save upstreams", upstreamsKey, `[{"id":"main","name":"Main","base_url":"https://upstream.example","enabled":true,"auto_create":true,"excluded_groups":["auto"],"markup":1,"max_ratio":0,"auto_channel":{"type":60,"relay_key_daily_usd":10,"token_prefix":"resale-"}}]`, ""},
		{"template without a channel type", templateKey, `{"type":0,"token_prefix":"price-sync-"}`, "Choose the channel type of new channels"},
		{"negative daily limit of a relay key", templateKey, `{"type":60,"relay_key_daily_usd":-1,"token_prefix":"price-sync-"}`, "The daily limit of each relay key must be from 0 to 1000000 USD"},
		{"save template", templateKey, `{"type":60,"group_types":{"Midjourney":5},"relay_key_daily_usd":20,"token_prefix":"price-sync-"}`, ""},
		{"unknown kind of email", notifyKey, `{"enabled":true,"types":["gossip"],"digest_minutes":60}`, "Invalid email notification settings"},
		{"sender that is not an address", notifyKey, `{"enabled":true,"types":["alerts"],"digest_minutes":60,"from":"untoken"}`, "The sender must be an email address, optionally with a name"},
		{"save email settings", notifyKey, `{"enabled":true,"types":["prices","alerts"],"digest_minutes":0,"from":"untoken <noreply@untoken.example>"}`, ""},
		{"unknown request", commandKey, `{"id":"c1","action":"sync_everything"}`, "Invalid price sync request"},
		{"removal confirmation without the removals it confirms", commandKey, `{"id":"c2","action":"confirm_removals"}`, "Invalid price sync request"},
		{"accepting a drop without naming the upstream", commandKey, `{"id":"c4","action":"accept_drop"}`, "Invalid price sync request"},
		{"save request", commandKey, `{"id":"c3","action":"apply","channel_ids":[3]}`, ""},
		{"report that is not an object", reportKey, `["ok"]`, "The price sync report must be a JSON object of at most 512 KB"},
		{"save report", reportKey, `{"checked_at":1765000000}`, ""},
	}
	for _, step := range steps {
		err := model.UpdateOption(step.key, step.value)
		if step.wantError == "" {
			require.NoError(t, err, step.name)
			continue
		}
		require.Error(t, err, step.name)
		assert.Equal(t, step.wantError, err.Error(), step.name)
	}
	assert.JSONEq(t, `[{"channel_id":3,"upstream_group":"GPT-Plus","markup":1}]`, storedOption(t, channelsKey))
	assert.Equal(t, "604800", storedOption(t, operation_setting.UpstreamPriceSyncFullSecondsOptionKey))
}

func TestPriceSyncRecheckDoesNotReplacePendingApply(t *testing.T) {
	setupUpstreamPriceSyncTest(t)
	const key = operation_setting.UpstreamPriceSyncCommandOptionKey
	require.NoError(t, model.UpdateOption(key, `{"id":"pending","action":"apply"}`))
	before := storedOption(t, key)
	payload, err := common.Marshal(map[string]string{"key": key, "value": `{"id":"recheck","action":"recheck_task"}`})
	require.NoError(t, err)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPut, "/api/option/", strings.NewReader(string(payload)))
	UpdateOption(ctx)
	require.Equal(t, http.StatusConflict, recorder.Code, recorder.Body.String())
	require.Contains(t, recorder.Body.String(), "PRICE_SYNC_COMMAND_BUSY")
	require.Equal(t, before, storedOption(t, key))
	require.Equal(t, before, common.OptionMap[key])
}

func TestPriceSyncBindingUsesActualDownstreamGroup(t *testing.T) {
	setupUpstreamPriceSyncTest(t)
	require.NoError(t, model.DB.AutoMigrate(&model.Channel{}))
	address := "https://upstream.example"
	require.NoError(t, model.DB.Create(&[]model.Channel{
		{Id: 1, Name: "A", Group: "local-a", BaseURL: &address},
		{Id: 2, Name: "B", Group: "local-b", BaseURL: &address},
		{Id: 3, Name: "C", Group: "local-a", BaseURL: &address},
	}).Error)
	upstreams := []operation_setting.UpstreamPriceSyncUpstream{{ID: "main", BaseURL: address}}
	for _, test := range []struct {
		name       string
		bindings   string
		conflicted bool
	}{
		{"distinct groups on one upstream", `[{"channel_id":1,"upstream_id":"main","upstream_group":"A"},{"channel_id":2,"upstream_id":"main","upstream_group":"B"}]`, false},
		{"duplicate source including a legacy binding", `[{"channel_id":1,"upstream_id":"main","upstream_group":"A"},{"channel_id":2,"upstream_group":"A"}]`, true},
		{"duplicates actual downstream group", `[{"channel_id":1,"upstream_id":"main","upstream_group":"A"},{"channel_id":3,"upstream_id":"main","upstream_group":"C"}]`, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			err := service.ValidatePriceSyncBindings(upstreams, test.bindings)
			if test.conflicted {
				require.EqualError(t, err, "Each upstream group and downstream group can have only one synced channel")
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestPriceSyncRemovalRetryNormalizesLegacyBindings(t *testing.T) {
	setupUpstreamPriceSyncTest(t)
	t.Setenv("PRICE_SYNC_CREDENTIALS_DIR", "")
	address := "https://upstream.example"
	require.NoError(t, model.DB.Create(&model.Channel{Id: 1, Name: "Legacy", Group: "local", BaseURL: &address}).Error)
	require.NoError(t, model.UpdateOptionsBulk(map[string]string{
		operation_setting.UpstreamPriceSyncUpstreamsOptionKey: `[{"id":"main","name":"Main","base_url":"https://upstream.example"}]`,
		operation_setting.UpstreamPriceSyncChannelsOptionKey:  `[{"channel_id":1,"upstream_group":"vip"}]`,
	}))
	bindings := operation_setting.UpstreamPriceSyncChannels()
	update := service.PriceSyncUpstreamsUpdate{
		Expected: operation_setting.UpstreamPriceSyncUpstreams(), Upstreams: []operation_setting.UpstreamPriceSyncUpstream{},
		ExpectedChannels: &bindings, Channels: &bindings,
	}
	for range 2 {
		_, err := service.UpdatePriceSyncUpstreams(update)
		require.NoError(t, err)
		assert.Empty(t, operation_setting.UpstreamPriceSyncChannels())
	}
}

func TestPriceSyncCapStatusKeepsManualOwnershipAndRoutingInStep(t *testing.T) {
	db := setupModelListControllerTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.SystemTask{}))
	channel := model.Channel{Id: 1, Name: "VIP", Group: "vip", Models: "example-model", Status: common.ChannelStatusEnabled}
	require.NoError(t, db.Create(&channel).Error)
	require.NoError(t, channel.AddAbilities(nil))

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Params = gin.Params{{Key: "id", Value: "1"}}
	c.Request = httptest.NewRequest(http.MethodPost, "/api/channel/1/status", strings.NewReader(`{"status":2,"price_sync_ratio_limit":true}`))
	c.Request.Header.Set("Content-Type", "application/json")
	UpdateChannelStatus(c)
	assert.Contains(t, recorder.Body.String(), `"success":false`)

	checkState := func(expected int, enabled bool) {
		t.Helper()
		var stored model.Channel
		require.NoError(t, db.First(&stored, 1).Error)
		assert.Equal(t, expected, stored.Status)
		var ability model.Ability
		require.NoError(t, db.First(&ability, "channel_id = ?", 1).Error)
		assert.Equal(t, enabled, ability.Enabled)
	}
	checkState(common.ChannelStatusEnabled, true)
	applyCap := func(status int) bool {
		_, changed := model.UpdatePriceSyncCapStatus(1, status)
		return changed
	}
	t.Run("rolls back if the ability write fails", func(t *testing.T) {
		const hook = "test:cap-ability-write"
		require.NoError(t, db.Callback().Update().Before("gorm:update").Register(hook, func(tx *gorm.DB) {
			if tx.Statement.Table == "abilities" {
				_ = tx.AddError(fmt.Errorf("fixture ability update failed"))
			}
		}))
		t.Cleanup(func() { require.NoError(t, db.Callback().Update().Remove(hook)) })
		assert.False(t, applyCap(common.ChannelStatusManuallyDisabled))
		checkState(common.ChannelStatusEnabled, true)
	})

	require.True(t, applyCap(common.ChannelStatusManuallyDisabled))
	checkState(common.ChannelStatusManuallyDisabled, false)
	require.True(t, applyCap(common.ChannelStatusEnabled))
	checkState(common.ChannelStatusEnabled, true)
	require.True(t, applyCap(common.ChannelStatusManuallyDisabled))
	require.True(t, model.UpdateChannelStatus(1, "", common.ChannelStatusManuallyDisabled, "manual operation"))
	assert.False(t, applyCap(common.ChannelStatusManuallyDisabled))
	assert.False(t, applyCap(common.ChannelStatusEnabled))
	checkState(common.ChannelStatusManuallyDisabled, false)

	require.True(t, model.UpdateChannelStatus(1, "", common.ChannelStatusEnabled, "manual operation"))
	require.True(t, model.UpdateChannelStatus(1, "", common.ChannelStatusAutoDisabled, "provider health check failed"))
	require.True(t, applyCap(common.ChannelStatusManuallyDisabled))
	status, changed := model.UpdatePriceSyncCapStatus(1, common.ChannelStatusEnabled)
	require.True(t, changed)
	assert.Equal(t, common.ChannelStatusAutoDisabled, status)
	checkState(common.ChannelStatusAutoDisabled, false)
}

// The console writes GroupRatio, while group_ratio_setting.group_ratio loads
// into the same map: rows that differ would leave billing to whichever row
// loads last, so each write keeps both rows the same.
func TestGroupRatioKeysAreWrittenTogether(t *testing.T) {
	setupUpstreamPriceSyncTest(t)

	require.NoError(t, model.UpdateOption("GroupRatio", `{"default":1,"GPT-Plus":0.065}`))
	assert.JSONEq(t, `{"default":1,"GPT-Plus":0.065}`, storedOption(t, "group_ratio_setting.group_ratio"))

	require.NoError(t, model.UpdateOption("group_ratio_setting.group_ratio", `{"default":1,"GPT-Plus":0.078}`))
	assert.JSONEq(t, `{"default":1,"GPT-Plus":0.078}`, storedOption(t, "GroupRatio"))
	assert.Equal(t, 0.078, ratio_setting.GetGroupRatio("GPT-Plus"))

	require.NoError(t, model.UpdateOption("GroupGroupRatio", `{"vip":{"GPT-Plus":0.07}}`))
	assert.JSONEq(t, `{"vip":{"GPT-Plus":0.07}}`, storedOption(t, "group_ratio_setting.group_group_ratio"))

	err := model.UpdateOption("group_ratio_setting.group_ratio", `{"GPT-Plus":-0.1}`)
	require.Error(t, err, "a negative ratio is refused through either key")
	err = model.UpdateOptionsBulk(map[string]string{"GroupRatio": `{"GPT-Plus":0.1}`, "group_ratio_setting.group_ratio": `{"GPT-Plus":0.2}`})
	require.Error(t, err)
	assert.Equal(t, "Both keys of a group ratio setting must be saved with the same value", err.Error())
	assert.JSONEq(t, `{"default":1,"GPT-Plus":0.078}`, storedOption(t, "GroupRatio"))
	assert.JSONEq(t, `{"default":1,"GPT-Plus":0.078}`, storedOption(t, "group_ratio_setting.group_ratio"))
}

func TestUpstreamPriceSyncRevisionFollowsWhatTheServiceActsOn(t *testing.T) {
	setupUpstreamPriceSyncTest(t)
	revision := priceSyncRevision(t)
	assert.Equal(t, revision, priceSyncRevision(t), "the same settings give the same revision")

	changes := []struct {
		name    string
		key     string
		value   string
		changes bool
	}{
		{"synced channels", operation_setting.UpstreamPriceSyncChannelsOptionKey, `[{"channel_id":3,"upstream_group":"GPT-Plus","markup":1.3}]`, true},
		{"console request", operation_setting.UpstreamPriceSyncCommandOptionKey, `{"id":"c1","action":"check"}`, true},
		{"global lock", operation_setting.UpstreamPriceSyncLockedOptionKey, "true", true},
		{"poll interval", operation_setting.UpstreamPriceSyncPollSecondsOptionKey, "30", true},
		{"upstreams", operation_setting.UpstreamPriceSyncUpstreamsOptionKey, `[{"id":"main","name":"Main","base_url":"https://upstream.example","enabled":true}]`, true},
		{"group ratio", "GroupRatio", `{"default":1,"GPT-Plus":0.065}`, true},
		{"special group ratio", "GroupGroupRatio", `{"vip":{"GPT-Plus":0.06}}`, true},
		{"the service's own report", operation_setting.UpstreamPriceSyncReportOptionKey, `{"checked_at":1765000000}`, false},
		{"unrelated setting", "SystemName", "untoken", false},
	}
	for _, change := range changes {
		require.NoError(t, model.UpdateOption(change.key, change.value), change.name)
		next := priceSyncRevision(t)
		if change.changes {
			assert.NotEqual(t, revision, next, change.name)
		} else {
			assert.Equal(t, revision, next, change.name)
		}
		revision = next
	}

	// Model prices are written by their own API and change the revision too.
	require.NoError(t, model.UpdateModelPricing([]model.ModelPricingChange{{
		ModelName:       "price-sync-model",
		ExpectedVersion: model.ModelPricingVersion(model.PricingValues{}),
		Pricing: model.PricingValues{
			"billing_setting.billing_mode": "tiered_expr",
			"billing_setting.billing_expr": `tier("base", p * 2 + c * 8)`,
		},
	}}))
	t.Cleanup(func() {
		snapshot, err := model.GetModelPricingSnapshot([]string{"price-sync-model"})
		require.NoError(t, err)
		require.NoError(t, model.UpdateModelPricing([]model.ModelPricingChange{{ModelName: "price-sync-model", ExpectedVersion: snapshot.Entries[0].Version, Reset: true}}))
	})
	assert.NotEqual(t, revision, priceSyncRevision(t), "model price")
}

// newPriceSyncCredentialsRouter serves the credential routes on their
// production paths, so the access token rules keyed by path apply.
func newPriceSyncCredentialsRouter() *gin.Engine {
	router := newAccessTokenTestRouter()
	option := router.Group("/api/option", middleware.RootAuth())
	option.GET("/price_sync/credentials", GetUpstreamPriceSyncCredentials)
	option.PUT("/price_sync/credentials", UpdateUpstreamPriceSyncCredentials)
	option.POST("/price_sync/token", GenerateUpstreamPriceSyncToken)
	option.PUT("/price_sync/upstreams", UpdateUpstreamPriceSyncUpstreams)
	option.POST("/price_sync/send_email", SendUpstreamPriceSyncEmail)
	return router
}

func readPriceSyncCredentialsFile(t *testing.T, dir string) service.PriceSyncCredentials {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "credentials.json"))
	require.NoError(t, err)
	var credentials service.PriceSyncCredentials
	require.NoError(t, common.Unmarshal(data, &credentials))
	return credentials
}

// Credentials reach the service only through the file: the console sends them
// in and gets back their last characters, and the audit names what changed.
// An upstream's token is bound to the address saved for it, and the file
// lives in a directory of its own.
func TestUpstreamPriceSyncCredentialsStayInTheFile(t *testing.T) {
	user, _ := setupAccessTokenAudit(t)
	require.NoError(t, model.DB.Model(user).Update("role", common.RoleRootUser).Error)
	router := newPriceSyncCredentialsRouter()
	_, browser := createAccessTokenTestSession(t, user.Id, "price-sync-credentials")
	const upstreamToken = "nap_upstreamSecretValue0123456789"
	common.OptionMapRWMutex.Lock()
	if common.OptionMap == nil {
		common.OptionMap = map[string]string{}
	}
	common.OptionMap[operation_setting.UpstreamPriceSyncUpstreamsOptionKey] = `[{"id":"main","name":"Main","base_url":"https://upstream.example","enabled":true}]`
	common.OptionMapRWMutex.Unlock()
	t.Cleanup(func() {
		common.OptionMapRWMutex.Lock()
		delete(common.OptionMap, operation_setting.UpstreamPriceSyncUpstreamsOptionKey)
		common.OptionMapRWMutex.Unlock()
	})

	t.Setenv("PRICE_SYNC_CREDENTIALS_DIR", "")
	response := accessTokenRequest(router, "GET", "/api/option/price_sync/credentials", browser, "", "")
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	assert.Contains(t, response.Body.String(), `"available":false`)
	response = accessTokenRequest(router, "PUT", "/api/option/price_sync/credentials", browser, "", `{"recipients":["ops@example.com"]}`)
	assert.Contains(t, response.Body.String(), "This server has no directory for the price sync credentials (PRICE_SYNC_CREDENTIALS_DIR)")

	dir := filepath.Join(t.TempDir(), "price-sync")
	t.Setenv("PRICE_SYNC_CREDENTIALS_DIR", dir)
	response = accessTokenRequest(router, "PUT", "/api/option/price_sync/credentials", browser, "", `{"upstream_tokens":{"other":"`+upstreamToken+`"}}`)
	assert.Contains(t, response.Body.String(), "Save the upstream before entering its token")
	body := `{"upstream_tokens":{"main":"` + upstreamToken + `"},"recipients":["ops@example.com","owner@example.com","ops@example.com"]}`
	response = accessTokenRequest(router, "PUT", "/api/option/price_sync/credentials", browser, "", body)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	var saved struct {
		Success bool                               `json:"success"`
		Data    service.PriceSyncCredentialsStatus `json:"data"`
	}
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &saved))
	require.True(t, saved.Success)
	assert.Equal(t, map[string]service.PriceSyncUpstreamTokenState{"main": {Hint: "…6789", BaseURL: "https://upstream.example"}}, saved.Data.UpstreamTokens)
	assert.Equal(t, []string{"o***@example.com", "o***@example.com"}, saved.Data.Recipients)
	for _, secret := range []string{upstreamToken, "ops@example.com", "owner@example.com"} {
		assert.NotContains(t, response.Body.String(), secret)
	}
	stored := readPriceSyncCredentialsFile(t, dir)
	assert.Equal(t, map[string]service.PriceSyncUpstreamCredential{"main": {Token: upstreamToken, BaseURL: "https://upstream.example"}}, stored.UpstreamTokens)
	require.NotNil(t, stored.MailEnabled)
	assert.True(t, *stored.MailEnabled)
	assert.Equal(t, []string{"ops@example.com", "owner@example.com"}, stored.Recipients)
	info, err := os.Stat(filepath.Join(dir, "credentials.json"))
	require.NoError(t, err)
	if runtime.GOOS != "windows" {
		assert.Equal(t, os.FileMode(0o600), info.Mode().Perm(), "only the owner reads the file")
	}

	for _, invalid := range []string{
		`{"upstream_tokens":{"Main":"` + upstreamToken + `"}}`,
		`{"upstream_tokens":{"main":"short"}}`,
		`{"recipients":["not an address"]}`,
	} {
		response = accessTokenRequest(router, "PUT", "/api/option/price_sync/credentials", browser, "", invalid)
		assert.Contains(t, response.Body.String(), "Tokens and keys must be 8 to 512 characters without spaces", invalid)
	}
	// A write that stopped halfway leaves a temporary file; the next write
	// removes it. Anything else in the directory stops the writes: the
	// service gets the whole directory.
	leftover := filepath.Join(dir, ".credentials-123.tmp")
	require.NoError(t, os.WriteFile(leftover, []byte(upstreamToken), 0o600))
	response = accessTokenRequest(router, "PUT", "/api/option/price_sync/credentials", browser, "", `{"upstream_tokens":{"main":""}}`)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	stored = readPriceSyncCredentialsFile(t, dir)
	assert.Empty(t, stored.UpstreamTokens)
	assert.Len(t, stored.Recipients, 2, "recipients left out stay")
	assert.NoFileExists(t, leftover)
	foreign := filepath.Join(dir, "one-api.db")
	require.NoError(t, os.WriteFile(foreign, []byte("data"), 0o600))
	response = accessTokenRequest(router, "PUT", "/api/option/price_sync/credentials", browser, "", `{"recipients":[]}`)
	assert.Contains(t, response.Body.String(), "The price sync credentials cannot be saved on the server")
	assert.Len(t, readPriceSyncCredentialsFile(t, dir).Recipients, 2)
	require.NoError(t, os.Remove(foreign))

	scoped, _ := createScopedAccessToken(t, user.Id, 0, "option:read", "option:write")
	for _, method := range []string{"GET", "PUT"} {
		response = accessTokenRequest(router, method, "/api/option/price_sync/credentials", scoped, "", `{"recipients":[]}`)
		assert.Equal(t, http.StatusForbidden, response.Code)
		assert.Contains(t, response.Body.String(), `"code":"AUTH_SESSION_REQUIRED"`, method)
	}

	var audits []model.AuditLog
	require.NoError(t, model.LOG_DB.Where("action = ?", "price_sync.credentials_update").Find(&audits).Error)
	require.Len(t, audits, 2)
	encoded, err := common.Marshal(audits)
	require.NoError(t, err)
	assert.Contains(t, string(encoded), `"upstream_tokens_set":["main"]`)
	assert.Contains(t, string(encoded), `"upstream_token_addresses":{"main":"https://upstream.example"}`)
	for _, secret := range []string{upstreamToken, "ops@example.com"} {
		assert.NotContains(t, string(encoded), secret)
	}
}

func TestPriceSyncMigrationAndRemoval(t *testing.T) {
	setupUpstreamPriceSyncTest(t)
	dir := filepath.Join(t.TempDir(), "price-sync")
	t.Setenv("PRICE_SYNC_CREDENTIALS_DIR", dir)
	require.NoError(t, model.DB.AutoMigrate(&model.Channel{}))

	legacy := "https://legacy.example/"
	legacyWithoutSlash := "https://legacy.example"
	saved := "https://saved.example"
	other := "https://other.example/api"
	ineligible := "http://public.example"
	notEnrolled := "https://not-enrolled.example"
	require.NoError(t, model.DB.Create(&[]model.Channel{
		{Id: 73, Name: "Legacy channel", BaseURL: &legacy},
		{Id: 74, Name: "Same address", BaseURL: &legacyWithoutSlash},
		{Id: 75, Name: "Saved upstream", BaseURL: &saved},
		{Id: 76, Name: "Another upstream", BaseURL: &other},
		{Id: 77, Name: "Unsupported address", BaseURL: &ineligible},
		{Id: 78, Name: "Channel outside price sync", BaseURL: &notEnrolled},
	}).Error)

	require.NoError(t, model.UpdateOption(operation_setting.UpstreamPriceSyncChannelsOptionKey,
		`[{"channel_id":73,"upstream_group":"default","auto_apply":true},{"channel_id":74,"upstream_group":"extra","auto_apply":false},
		  {"channel_id":75,"upstream_group":"default","auto_apply":true},{"channel_id":76,"upstream_group":"default","auto_apply":true},
		  {"channel_id":77,"upstream_group":"default","auto_apply":true}]`))
	require.NoError(t, model.UpdateOption(operation_setting.UpstreamPriceSyncUpstreamsOptionKey,
		`[{"id":"saved","name":"Saved upstream","base_url":"https://saved.example","enabled":false,"auto_create":true}]`))

	require.NoError(t, os.Mkdir(dir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "credentials.json"), []byte(
		`{"version":2,"upstream_tokens":{"legacy-account":{"token":"fixture-provider-token","base_url":"https://legacy.example"}}}`,
	), 0o600))

	require.NoError(t, service.MigratePriceSyncUpstreams())
	upstreams := operation_setting.UpstreamPriceSyncUpstreams()
	require.Len(t, upstreams, 3)
	assert.Equal(t, "saved", upstreams[0].ID)
	assert.False(t, upstreams[0].Enabled)
	assert.True(t, upstreams[0].AutoCreate)
	assert.Equal(t, "legacy-account", upstreams[1].ID)
	assert.Equal(t, "legacy.example", upstreams[1].Name)
	assert.Equal(t, legacyWithoutSlash, upstreams[1].BaseURL)
	assert.True(t, upstreams[1].Enabled)
	assert.False(t, upstreams[1].AutoCreate)
	assert.Equal(t, other, upstreams[2].BaseURL)
	assert.Equal(t, "other.example", upstreams[2].Name)
	assert.False(t, upstreams[2].AutoCreate)
	bindings := operation_setting.UpstreamPriceSyncChannels()
	require.Len(t, bindings, 5)
	assert.Equal(t, "legacy-account", bindings[0].UpstreamID)
	assert.Equal(t, "legacy-account", bindings[1].UpstreamID)
	assert.False(t, bindings[1].AutoApply)
	assert.Equal(t, "saved", bindings[2].UpstreamID)
	assert.Equal(t, upstreams[2].ID, bindings[3].UpstreamID)
	assert.Empty(t, bindings[4].UpstreamID)
	status, err := service.GetPriceSyncCredentialsStatus()
	require.NoError(t, err)
	assert.Equal(t, legacyWithoutSlash, status.UpstreamTokens["legacy-account"].BaseURL)

	_, err = service.UpdatePriceSyncUpstreams(service.PriceSyncUpstreamsUpdate{
		Expected: upstreams, Upstreams: []operation_setting.UpstreamPriceSyncUpstream{upstreams[0], upstreams[2]},
	})
	require.NoError(t, err)
	require.NoError(t, service.MigratePriceSyncUpstreams())
	assert.Len(t, operation_setting.UpstreamPriceSyncUpstreams(), 2)
	assert.Len(t, operation_setting.UpstreamPriceSyncChannels(), 3)
	assert.Empty(t, readPriceSyncCredentialsFile(t, service.PriceSyncCredentialsDir()).UpstreamTokens)
	require.NoError(t, model.DB.First(&model.Channel{}, 73).Error, "the existing channel survives removal")
}

func TestPriceSyncMailUsesSystemProviderAndSavedRecipients(t *testing.T) {
	user, _ := setupAccessTokenAudit(t)
	require.NoError(t, model.DB.Model(user).Update("role", common.RoleRootUser).Error)
	configureEmailDelivery(t, map[string]string{
		"EmailProvider": "resend", "ResendApiKey": "system-mail-key", "ResendFrom": "sender@example.com",
	})
	t.Setenv("PRICE_SYNC_CREDENTIALS_DIR", filepath.Join(t.TempDir(), "price-sync"))
	recipients := []string{"one@example.com", "two@example.com"}
	_, _, err := service.UpdatePriceSyncCredentials(service.PriceSyncCredentialsUpdate{Recipients: &recipients})
	require.NoError(t, err)
	_, err = service.MintPriceSyncToken(user.Id)
	require.NoError(t, err)
	token := readPriceSyncCredentialsFile(t, service.PriceSyncCredentialsDir()).Token
	router := newPriceSyncCredentialsRouter()
	sent := 0
	http.DefaultTransport = emailHTTPTransport(func(request *http.Request) (*http.Response, error) {
		sent++
		assert.Equal(t, "Bearer system-mail-key", request.Header.Get("Authorization"))
		var body struct {
			To   []string `json:"to"`
			HTML string   `json:"html"`
		}
		require.NoError(t, common.DecodeJson(request.Body, &body))
		assert.Equal(t, recipients, body.To)
		assert.Contains(t, body.HTML, "&lt;b&gt;sample&lt;/b&gt;")
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"id":"price-sync-test"}`)), Header: make(http.Header)}, nil
	})
	const payload = `{"subject":"Test","text":"<b>sample</b>","to":["ignored@example.com"]}`
	req := httptest.NewRequest(http.MethodPost, "/api/option/price_sync/send_email", strings.NewReader(payload))
	req.RemoteAddr = "127.0.0.1:50001"
	req.Header.Set("Authorization", "Bearer "+token)
	out := httptest.NewRecorder()
	router.ServeHTTP(out, req)
	assert.Contains(t, out.Body.String(), `"success":true`)
	assert.Equal(t, 1, sent)

	scoped, _ := createScopedAccessToken(t, user.Id, 0, "option:write")
	refused := accessTokenRequest(router, http.MethodPost, "/api/option/price_sync/send_email", scoped, "", payload)
	assert.Equal(t, http.StatusForbidden, refused.Code)
	assert.Equal(t, 1, sent)
}

func TestPriceSyncSMTPErrorDoesNotExposeSavedRecipient(t *testing.T) {
	user, _ := setupAccessTokenAudit(t)
	require.NoError(t, model.DB.Model(user).Update("role", common.RoleRootUser).Error)
	configureEmailDelivery(t, map[string]string{"EmailProvider": "smtp"})
	port, ssl, startTLS, token := common.SMTPPort, common.SMTPSSLEnabled, common.SMTPStartTLSEnabled, common.SMTPToken
	t.Cleanup(func() {
		common.SMTPPort, common.SMTPSSLEnabled, common.SMTPStartTLSEnabled, common.SMTPToken = port, ssl, startTLS, token
	})
	t.Setenv("PRICE_SYNC_CREDENTIALS_DIR", filepath.Join(t.TempDir(), "price-sync"))
	addresses := []string{"fixture-ops@example.invalid"}
	_, _, err := service.UpdatePriceSyncCredentials(service.PriceSyncCredentialsUpdate{Recipients: &addresses})
	require.NoError(t, err)
	_, err = service.MintPriceSyncToken(user.Id)
	require.NoError(t, err)
	internal := readPriceSyncCredentialsFile(t, service.PriceSyncCredentialsDir()).Token
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = l.Close() })
	common.SMTPServer, common.SMTPFrom, common.SMTPToken = "127.0.0.1", "gateway@example.invalid", ""
	common.SMTPPort, common.SMTPSSLEnabled, common.SMTPStartTLSEnabled = l.Addr().(*net.TCPAddr).Port, false, false
	go func() {
		conn, err := l.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
		_, _ = fmt.Fprint(conn, "220 fixture ESMTP\r\n")
		lines := bufio.NewScanner(conn)
		for lines.Scan() {
			if strings.HasPrefix(lines.Text(), "RCPT TO:") {
				_, _ = fmt.Fprint(conn, "550 5.1.1 fixture-ops@example.invalid rejected\r\n")
				return
			}
			_, _ = fmt.Fprint(conn, "250 OK\r\n")
		}
	}()
	req := httptest.NewRequest(http.MethodPost, "/api/option/price_sync/send_email", strings.NewReader(`{"subject":"Fixture","text":"Fixture"}`))
	req.RemoteAddr = "127.0.0.1:4510"
	req.Header.Set("Authorization", "Bearer "+internal)
	out := httptest.NewRecorder()
	newPriceSyncCredentialsRouter().ServeHTTP(out, req)
	require.Contains(t, out.Body.String(), "Email delivery failed")
	require.NotContains(t, out.Body.String(), addresses[0])
}

func TestPriceSyncStaleWritesCannotUndoUpstreamChanges(t *testing.T) {
	user, _ := setupAccessTokenAudit(t)
	require.NoError(t, model.DB.Model(user).Update("role", common.RoleRootUser).Error)
	configureEmailDelivery(t, map[string]string{operation_setting.UpstreamPriceSyncEnabledOptionKey: "true"})
	t.Setenv("PRICE_SYNC_CREDENTIALS_DIR", filepath.Join(t.TempDir(), "price-sync"))
	_, err := service.MintPriceSyncToken(user.Id)
	require.NoError(t, err)
	internal := readPriceSyncCredentialsFile(t, service.PriceSyncCredentialsDir()).Token
	require.NoError(t, model.DB.AutoMigrate(&model.Channel{}))
	address := "https://fixture.invalid"
	require.NoError(t, model.DB.Create(&model.Channel{Id: 73, Name: "Fixture", BaseURL: &address}).Error)
	require.NoError(t, model.UpdateOption(operation_setting.UpstreamPriceSyncUpstreamsOptionKey, `[{"id":"fixture","name":"Fixture","base_url":"https://fixture.invalid","enabled":true}]`))
	const bindingsKey = operation_setting.UpstreamPriceSyncChannelsOptionKey
	require.NoError(t, model.UpdateOption(bindingsKey, `[{"channel_id":73,"upstream_group":"default","auto_apply":true}]`))
	staleList := storedOption(t, bindingsKey)
	common.OptionMapRWMutex.RLock()
	staleRevision := operation_setting.UpstreamPriceSyncConfigRevision()
	common.OptionMapRWMutex.RUnlock()

	middleware.DeclareAccessTokenPermissionRoute(http.MethodPost, "/api/channel/:id/status", authz.ChannelOperate)
	router := newPriceSyncCredentialsRouter()
	router.PUT("/api/option/", middleware.RootAuth(), UpdateOption)
	router.POST("/api/channel/:id/status", middleware.AdminAuth(), func(c *gin.Context) { c.Status(http.StatusNoContent) })
	request := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.RemoteAddr = "127.0.0.1:4510"
		req.Header.Set("Authorization", "Bearer "+internal)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(operation_setting.UpstreamPriceSyncConfigRevisionHeader, staleRevision)
		out := httptest.NewRecorder()
		router.ServeHTTP(out, req)
		return out
	}
	require.Equal(t, http.StatusNoContent, request(http.MethodPost, "/api/channel/73/status", `{"status":2}`).Code)
	current := operation_setting.UpstreamPriceSyncUpstreams()
	paused := append([]operation_setting.UpstreamPriceSyncUpstream{}, current...)
	paused[0].Enabled = false
	_, err = service.UpdatePriceSyncUpstreams(service.PriceSyncUpstreamsUpdate{Expected: current, Upstreams: paused})
	require.NoError(t, err)
	require.Equal(t, http.StatusForbidden, request(http.MethodPost, "/api/channel/73/status", `{"status":2}`).Code)
	_, err = service.UpdatePriceSyncUpstreams(service.PriceSyncUpstreamsUpdate{Expected: paused, Upstreams: []operation_setting.UpstreamPriceSyncUpstream{}})
	require.NoError(t, err)

	workerList := strings.TrimSuffix(staleList, "]") + `,{"channel_id":74,"upstream_id":"other","upstream_group":"default","auto_apply":true}]`
	body, err := common.Marshal(OptionUpdateRequest{Key: bindingsKey, Value: workerList})
	require.NoError(t, err)
	response := request(http.MethodPut, "/api/option/", string(body))
	require.Equal(t, http.StatusConflict, response.Code, response.Body.String())
	require.Contains(t, response.Body.String(), "PRICE_SYNC_SETTINGS_CHANGED")
	require.Empty(t, operation_setting.UpstreamPriceSyncChannels())
}

func issuePriceSyncTokenProof(t *testing.T, identity service.AuthIdentity) string {
	t.Helper()
	return issueSecurityEnrollmentProof(t, identity, service.VerificationOperation{Scope: service.VerificationScopePriceSyncTokenGenerate}, "password")
}

// Browser minting requires a proof of its own scope. Both it and the
// background bootstrap hand over the token in the file, and rotation
// respects revocation and the owner's token limit.
func TestPriceSyncTokenIsHandedOverAndReplaced(t *testing.T) {
	user, _ := setupAccessTokenAudit(t)
	require.NoError(t, model.DB.Model(user).Update("role", common.RoleRootUser).Error)
	dir := filepath.Join(t.TempDir(), "price-sync")
	t.Setenv("PRICE_SYNC_CREDENTIALS_DIR", dir)
	router := newPriceSyncCredentialsRouter()
	identity, browser := createAccessTokenTestSession(t, user.Id, "price-sync-token")
	key := operation_setting.UpstreamPriceSyncUpstreamsOptionKey
	common.OptionMapRWMutex.Lock()
	previousOptions := common.OptionMap
	common.OptionMap = map[string]string{key: `[{"id":"main","name":"Main","base_url":"https://upstream.example","enabled":true}]`}
	common.OptionMapRWMutex.Unlock()
	t.Cleanup(func() {
		common.OptionMapRWMutex.Lock()
		common.OptionMap = previousOptions
		common.OptionMapRWMutex.Unlock()
	})
	response := accessTokenRequest(router, "POST", "/api/option/price_sync/token", browser, "", "")
	assert.Equal(t, http.StatusForbidden, response.Code)
	assert.Contains(t, response.Body.String(), `"code":"SECURITY_PROOF_REQUIRED"`)
	scoped, _ := createScopedAccessToken(t, user.Id, 0, "option:write")
	response = accessTokenRequest(router, "POST", "/api/option/price_sync/token", scoped, issuePriceSyncTokenProof(t, identity), "")
	assert.Contains(t, response.Body.String(), `"code":"AUTH_SESSION_REQUIRED"`, "an access token cannot mint another")
	response = accessTokenRequest(router, "POST", "/api/option/price_sync/token", browser, issueAccessTokenGenerateProof(t, identity, 0, service.PriceSyncTokenScopes...), "")
	assert.Contains(t, response.Body.String(), `"code":"SECURITY_PROOF_SCOPE_MISMATCH"`, "the proof for an ordinary token with this grant does not serve")
	_, err := os.Stat(filepath.Join(dir, "credentials.json"))
	assert.True(t, os.IsNotExist(err), "nothing is handed over without a valid proof")
	bootstrapped, err := service.RotatePriceSyncTokenIfDue(time.Now())
	require.NoError(t, err)
	require.NotNil(t, bootstrapped.Token)
	assert.True(t, bootstrapped.Token.InternalOnly)
	assert.Equal(t, user.Id, bootstrapped.Token.UserId)

	proof := issuePriceSyncTokenProof(t, identity)
	response = accessTokenRequest(router, "POST", "/api/option/price_sync/token", browser, proof, "")
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	first := readPriceSyncCredentialsFile(t, dir)
	require.True(t, strings.HasPrefix(first.Token, model.AccessTokenPrefix))
	assert.NotContains(t, response.Body.String(), first.Token, "the console never sees the token")
	assert.Contains(t, response.Body.String(), `"hint":"…`+first.Token[len(first.Token)-4:]+`"`)
	assert.Contains(t, response.Body.String(), `"active":true`)
	token, err := model.GetUserAccessToken(user.Id, first.TokenID)
	require.NoError(t, err)
	assert.Equal(t, model.AccessTokenFingerprint(first.Token), token.TokenHash)
	assert.True(t, token.InternalOnly)
	assert.Equal(t, service.PriceSyncTokenScopes, token.GetScopes())
	assert.InDelta(t, time.Now().Add(30*24*time.Hour).Unix(), token.ExpiresAt, 60)
	response = accessTokenRequest(router, "POST", "/api/option/price_sync/token", browser, proof, "")
	assert.Contains(t, response.Body.String(), `"code":"SECURITY_PROOF_CONSUMED"`)

	// The owner now has as many tokens as allowed; the token replaced does not
	// count.
	var count int64
	require.NoError(t, model.DB.Model(&model.UserAccessToken{}).Where("user_id = ?", user.Id).Count(&count).Error)
	for range service.AccessTokenMaxPerUser - int(count) {
		createScopedAccessToken(t, user.Id, 0, "option:read")
	}
	response = accessTokenRequest(router, "POST", "/api/option/price_sync/token", browser, issuePriceSyncTokenProof(t, identity), "")
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	second := readPriceSyncCredentialsFile(t, dir)
	assert.NotEqual(t, first.Token, second.Token)
	_, err = model.GetUserAccessToken(user.Id, first.TokenID)
	assert.ErrorIs(t, err, model.ErrAccessTokenNotFound, "the replaced token is deleted once the new one is handed over")
	require.NoError(t, model.DB.Model(&model.UserAccessToken{}).Where("user_id = ?", user.Id).Count(&count).Error)
	assert.EqualValues(t, service.AccessTokenMaxPerUser, count)

	change, err := service.RotatePriceSyncTokenIfDue(time.Now())
	require.NoError(t, err)
	assert.Nil(t, change.Token, "a fresh token is kept")
	change, err = service.RotatePriceSyncTokenIfDue(time.Now().Add(21 * 24 * time.Hour))
	require.NoError(t, err)
	require.NotNil(t, change.Token)
	assert.Equal(t, second.TokenID, change.Replaced.Id)
	third := readPriceSyncCredentialsFile(t, dir)
	assert.Equal(t, change.Token.Id, third.TokenID)

	_, err = model.DeleteUserAccessToken(user.Id, third.TokenID)
	require.NoError(t, err)
	change, err = service.RotatePriceSyncTokenIfDue(time.Now().Add(42 * 24 * time.Hour))
	require.NoError(t, err)
	assert.Nil(t, change.Token, "a token an administrator deleted is not brought back")
	status, err := service.GetPriceSyncCredentialsStatus()
	require.NoError(t, err)
	require.NotNil(t, status.Token)
	assert.False(t, status.Token.Active)

	var history []model.AuditLog
	require.NoError(t, model.LOG_DB.Find(&history).Error)
	encoded, err := common.Marshal(history)
	require.NoError(t, err)
	assert.Contains(t, string(encoded), `"internal_only":true`)
	for _, secret := range []string{first.Token, second.Token, third.Token, browser} {
		assert.NotContains(t, string(encoded), secret)
	}
}

func TestPriceSyncDiagnosticPagesAndApprovalGuards(t *testing.T) {
	setupUpstreamPriceSyncTest(t)
	now := time.Now().Unix()
	batch := "1234567890abcdef"
	up := operation_setting.UpstreamPriceSyncUpstreamsOptionKey
	common.OptionMap[up] = `[{"id":"demo","base_url":"https://upstream.example","enabled":true}]`
	header := taskReportHeader{Batch: batch, CheckedAt: now, Config: taskSettingsRevision(), Total: 1}
	value, err := common.Marshal(map[string]any{"task_pricing": header})
	require.NoError(t, err)
	input := service.TaskPriceInput{Model: "example", Group: "demo", ChannelID: 1, UpstreamID: "demo", Rules: []service.TaskRule{{Expr: "example"}}}
	policy := model.PriceSyncTaskPolicy{ModelName: "example", GroupName: "demo", UpstreamID: "demo", Contract: "approved"}
	rows, err := common.Marshal([]map[string]any{{"model": "example", "group": "demo", "channel_id": 1, "upstream_id": "demo", "contracts": map[string]string{"": "approved"}, "rule_hashes": map[string]string{"": service.TaskDigest("example")}, "state": "approval_required", "price_current": true}})
	require.NoError(t, err)
	require.Error(t, storeTaskReport(string(value), []byte("[]")))
	require.NoError(t, storeTaskReport(string(value), rows))
	t.Cleanup(func() { taskPages.Lock(); taskPages.batch = ""; taskPages.rows = nil; taskPages.Unlock() })
	report := currentTaskReport()
	require.True(t, report.matches(batch, now))
	assert.False(t, report.matches("another-batch", now))
	assert.False(t, report.matches(batch, now-1))
	// An intervening scheduled check with identical content permits a
	// manual review. Grants and automation still require an exact match.
	require.Empty(t, report.approvalIssue(batch, now))
	require.Empty(t, report.approvalIssue(batch, now-5))
	assert.Equal(t, "TASK_REPORT_CHANGED", report.approvalIssue("fedcba9876543210", now-5))
	assert.Equal(t, "TASK_REPORT_EXPIRED", report.approvalIssue(batch, now-3601))
	assert.Equal(t, "TASK_REPORT_EXPIRED", report.approvalIssue(batch, now+1))
	assert.Equal(t, "TASK_REPORT_EXPIRED", header.approvalIssue(batch, now))
	future := report
	future.CheckedAt = now + 120
	assert.Equal(t, "TASK_REPORT_EXPIRED", future.approvalIssue(batch, now))
	expired := report
	expired.CheckedAt = now - 3601
	assert.False(t, expired.matches(batch, expired.CheckedAt))
	assert.Empty(t, taskReviewIssue(report, []service.TaskPriceInput{input}, []model.PriceSyncTaskPolicy{policy}, false))
	input.ChannelID = 2
	assert.Equal(t, "TASK_CHANNEL_CHANGED", taskReviewIssue(report, []service.TaskPriceInput{input}, []model.PriceSyncTaskPolicy{policy}, false))
	input.ChannelID = 1
	input.Rules[0].Expr = "new"
	assert.Equal(t, "TASK_RULE_CHANGED", taskReviewIssue(report, []service.TaskPriceInput{input}, []model.PriceSyncTaskPolicy{policy}, false))
	report.Stale = true
	assert.Equal(t, "TASK_REPORT_EXPIRED", report.approvalIssue(batch, now-5))
	assert.False(t, report.matches(batch, now))
	common.OptionMap[up] = "[]"
	assert.False(t, currentTaskReport().matches(batch, now))
	assert.Equal(t, "TASK_CONFIG_CHANGED", currentTaskReport().approvalIssue(batch, now-5))
}

func TestPriceSyncApprovalWriteErrors(t *testing.T) {
	for _, tc := range []struct {
		err    error
		status int
		code   string
	}{
		{model.ErrModelPricingConflict, http.StatusConflict, "TASK_REVISION_CHANGED"},
		{fmt.Errorf("private storage detail"), http.StatusServiceUnavailable, "TASK_POLICY_SAVE_FAILED"},
	} {
		recorder := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(recorder)
		taskPolicyWriteFailure(ctx, tc.err)
		require.Equal(t, tc.status, recorder.Code)
		require.Contains(t, recorder.Body.String(), tc.code)
		require.NotContains(t, recorder.Body.String(), "private storage detail")
	}
}

func TestPriceSyncTaskRowsSessionAndPaging(t *testing.T) {
	user, _ := setupAccessTokenAudit(t)
	require.NoError(t, model.DB.Model(user).Update("role", common.RoleRootUser).Error)
	require.NoError(t, model.DB.AutoMigrate(&model.Option{}))
	router := newAccessTokenTestRouter()
	const path = "/api/option/price_sync/task_rows"
	router.GET(path, middleware.RootAuth(), ListTaskPriceRows)
	_, browser := createAccessTokenTestSession(t, user.Id, "price-sync-pages")
	const batch = "1234567890abcdef"
	rows := make([]map[string]int, 101)
	for i := range rows {
		rows[i] = map[string]int{"index": i}
	}
	details, err := common.Marshal(rows)
	require.NoError(t, err)
	header := `{"task_pricing":{"batch":"` + batch + `","total":101,"rows":[]}}`
	original := common.OptionMap
	common.OptionMap = map[string]string{}
	t.Cleanup(func() {
		common.OptionMap = original
		taskPages.Lock()
		taskPages.batch, taskPages.rows = "", nil
		taskPages.Unlock()
	})
	require.NoError(t, storeTaskReport(header, details))
	request := func(id string, offset int) *httptest.ResponseRecorder {
		url := fmt.Sprintf("%s?batch=%s&offset=%d", path, id, offset)
		return accessTokenRequest(router, "GET", url, browser, "", "")
	}
	for _, offset := range []int{0, 100} {
		response := request(batch, offset)
		require.Equal(t, http.StatusOK, response.Code, response.Body.String())
		require.Equal(t, "no-store", response.Header().Get("Cache-Control"))
		var body struct {
			Data struct {
				Rows  []map[string]int `json:"rows"`
				Total int              `json:"total"`
			} `json:"data"`
		}
		require.NoError(t, common.Unmarshal(response.Body.Bytes(), &body))
		assert.Equal(t, len(rows), body.Data.Total)
		assert.Equal(t, rows[offset:min(offset+100, len(rows))], body.Data.Rows)
	}
	assert.Equal(t, http.StatusConflict, request(batch, 101).Code)
	assert.Equal(t, http.StatusConflict, request("newer", 0).Code)
	taskPages.Lock()
	taskPages.batch, taskPages.rows = "", nil
	taskPages.Unlock()
	assert.Equal(t, http.StatusConflict, request(batch, 0).Code)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodGet, path, nil)
	ListTaskPriceRows(c)
	assert.Equal(t, http.StatusForbidden, recorder.Code)
}
