package service

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/stretchr/testify/require"
)

func TestPriceSyncComparison(t *testing.T) {
	old, opts, cfg := model.DB, common.OptionMap, config.GlobalConfig.ExportAllConfigs()
	mainType, logType := common.MainDatabaseType(), common.LogDatabaseType()
	master, path := common.IsMasterNode, common.SQLitePath
	t.Cleanup(func() {
		model.DB, common.OptionMap = old, opts
		common.SetDatabaseTypes(mainType, logType)
		common.IsMasterNode, common.SQLitePath = master, path
		require.NoError(t, config.GlobalConfig.LoadFromDB(cfg))
	})
	t.Setenv("SQL_DSN", "")
	t.Setenv("LOG_SQL_DSN", "")
	common.IsMasterNode, common.SQLitePath = false, ":memory:"
	require.NoError(t, model.InitDB())
	db := model.DB
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.AutoMigrate(&model.Option{}, &model.Channel{}, &model.PriceSyncTaskPolicy{}))
	common.OptionMap = map[string]string{
		operation_setting.UpstreamPriceSyncUpstreamsOptionKey: `[{"id":"demo","base_url":"https://upstream.example","enabled":true,"excluded_groups":["video"],"user_id":42}]`,
		operation_setting.UpstreamPriceSyncChannelsOptionKey:  `[{"channel_id":7,"upstream_id":"demo","upstream_group":"video"}]`,
	}
	dir := t.TempDir()
	t.Setenv("PRICE_SYNC_CREDENTIALS_DIR", dir)
	t.Setenv("PRICE_SYNC_CREDENTIALS_UID", "")
	url := "https://upstream.example"
	require.NoError(t, writePriceSyncCredentials(dir, PriceSyncCredentials{Token: "example-worker", UpstreamTokens: map[string]PriceSyncUpstreamCredential{"demo": {BaseURL: url, Token: "example-only"}}}))
	require.NoError(t, db.Create(&model.Channel{Id: 7, Name: "demo", Type: 60, Group: "default", BaseURL: &url, Status: 1, Models: "clip"}).Error)
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		"billing_setting.billing_mode":          `{"clip":"tiered_expr"}`,
		"billing_setting.billing_expr":          `{"clip":"tier(\"flat\",3)"}`,
		billing_setting.PluginBillingExprOption: `{"video-driver::clip":"tier(\"flat\",2)"}`,
	}))
	key := TaskComparisonKey{UpstreamID: "demo", Model: "clip", Group: "video", ChannelID: 7}
	catalog := `{"success":true,"group_ratio":{"video":1},"data":[{"model_name":"clip","enable_groups":["video"],"billing_plugin_variants":[{"plugin_key":"first","billing_mode":"tiered_expr","billing_expr":"tier(\"flat\",2)"},{"plugin_key":"second","billing_mode":"tiered_expr","billing_expr":"tier(\"flat\",5)"}]},{"model_name":"private","enable_groups":["other"],"billing_expr":"not-relevant"}]}`
	account := `{"success":true,"data":{"video":{"ratio":0.125},"auto":{"ratio":"auto"}}}`
	calls := 0
	read := func(ctx context.Context, address string, limit int64, headers http.Header) ([]byte, error) {
		calls++
		require.Equal(t, "Bearer example-only", headers.Get("Authorization"))
		require.Equal(t, "42", headers.Get("New-Api-User"))
		if address == url+"/api/pricing" {
			return []byte(catalog), nil
		}
		require.Equal(t, url+"/api/user/self/groups", address)
		return []byte(account), nil
	}
	compare := func() (TaskPriceComparison, bool) { return compareTaskPrices(t.Context(), key, read) }
	result, ok := compare()
	require.True(t, ok)
	require.Equal(t, 0.125, result.UpstreamRatio)
	require.NotNil(t, result.LocalRatio)
	require.Equal(t, []TaskFormula{{Branch: "first", Expr: `tier("flat",2)`}, {Branch: "second", Expr: `tier("flat",5)`}}, result.Upstream)
	require.Equal(t, `tier("flat",3)`, result.LocalExpr)
	require.False(t, result.Override)
	policy := model.PriceSyncTaskPolicy{Scope: TaskScope("demo", "video", "clip"), UpstreamID: "demo", GroupName: "video", ModelName: "clip", Plugin: "video-driver", Revision: 1}
	require.NoError(t, db.Create(&policy).Error)
	result, ok = compare()
	require.True(t, ok)
	require.True(t, result.Override)
	require.Equal(t, `tier("flat",2)`, result.LocalExpr)
	require.Equal(t, "stopped", result.State)
	raw, err := common.Marshal(result)
	require.NoError(t, err)
	for _, secret := range []string{"example-only", "example-worker", "not-relevant", url} {
		require.NotContains(t, string(raw), secret)
	}
	key.ChannelID = 0
	result, ok = compare()
	require.True(t, ok)
	require.Nil(t, result.LocalRatio)
	before := calls
	key.ChannelID = 7
	key.Group = "other"
	_, ok = compare()
	require.False(t, ok)
	require.Equal(t, before, calls)
	key.Group = "video"
	account = `{"success":true,"data":{"other":{"ratio":1}}}`
	_, ok = compare()
	require.False(t, ok)
	after, err := model.GetPriceSyncTaskPolicy(policy.Scope)
	require.NoError(t, err)
	require.Equal(t, int64(1), int64(after.Revision))
	require.False(t, after.Enabled)
	var count int64
	require.NoError(t, db.Model(&model.Option{}).Count(&count).Error)
	require.Zero(t, count)

	// With an unchanged approval and no supported_endpoint_types, the
	// missing plugin should be reported, not a changed approval contract.
	policy.Enabled = true
	policy.AddressHash = TaskDigest(url)
	policy.Branch = "first"
	policy.Contract = taskContract(TaskRule{Branch: "first", Mode: "tiered_expr", Expr: `tier("flat",2)`},
		TaskPriceInput{UpstreamID: "demo", Group: "video", Model: "clip", Endpoints: []string{}})
	require.NotEmpty(t, policy.Contract)
	require.NoError(t, db.Save(&policy).Error)
	account = `{"success":true,"data":{"video":{"ratio":1}}}`
	result, ok = compare()
	require.True(t, ok)
	require.Equal(t, "plugin_missing", result.State)
}

func TestPriceSyncComparisonRejectsUnrelatedOrInvalidCatalog(t *testing.T) {
	key := TaskComparisonKey{UpstreamID: "demo", Group: "video", Model: "clip"}
	require.True(t, key.Valid())
	row := `{"model_name":"clip","enable_groups":["video"],"billing_mode":"tiered_expr","billing_expr":"tier(\"flat\",2)"}`
	catalog := func(rows string) []byte {
		return []byte(`{"success":true,"group_ratio":{"video":0},"data":[` + rows + `]}`)
	}
	unrelated := `{"model_name":"other","billing_plugin_variants":"unsupported"}`
	item, ratio, ok := comparisonModel(catalog(row+","+unrelated), nil, key)
	require.True(t, ok)
	require.Zero(t, ratio)
	require.Equal(t, `tier("flat",2)`, item.BillingExpr)
	for _, bad := range [][]byte{
		[]byte(`{"success":false}`), catalog(""), catalog(row + "," + row),
		catalog(strings.Replace(row, "video", "other", 1)),
		catalog(strings.Replace(row, "clip", "other", 1)),
		catalog(strings.Replace(unrelated, "other", "clip", 1)),
	} {
		_, _, ok = comparisonModel(bad, nil, key)
		require.False(t, ok)
	}
	key.Model = "clip::other"
	require.False(t, key.Valid())
}
