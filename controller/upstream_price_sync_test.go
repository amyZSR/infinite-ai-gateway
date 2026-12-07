package controller

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// setupUpstreamPriceSyncTest opens an options table and restores the option
// map and the group ratio maps the test changes.
func setupUpstreamPriceSyncTest(t *testing.T) {
	t.Helper()
	db := setupModelListControllerTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.Option{}))
	originalOptionMap := common.OptionMap
	originalGroupRatio := ratio_setting.GroupRatio2JSONString()
	originalGroupGroupRatio := ratio_setting.GroupGroupRatio2JSONString()
	t.Cleanup(func() {
		common.OptionMap = originalOptionMap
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

func TestUpdateOptionValidatesUpstreamPriceSyncSettings(t *testing.T) {
	setupUpstreamPriceSyncTest(t)
	channelsKey := operation_setting.UpstreamPriceSyncChannelsOptionKey
	commandKey := operation_setting.UpstreamPriceSyncCommandOptionKey
	reportKey := operation_setting.UpstreamPriceSyncReportOptionKey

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
		{"save channels", channelsKey, `[{"channel_id":3,"upstream_group":"GPT-Plus","markup":1,"max_ratio":1,"auto_apply":true}]`, ""},
		{"unknown request", commandKey, `{"id":"c1","action":"sync_everything"}`, "Invalid price sync request"},
		{"removal confirmation without the removals it confirms", commandKey, `{"id":"c2","action":"confirm_removals"}`, "Invalid price sync request"},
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
	assert.JSONEq(t, `[{"channel_id":3,"upstream_group":"GPT-Plus","markup":1,"max_ratio":1,"auto_apply":true}]`, storedOption(t, channelsKey))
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
