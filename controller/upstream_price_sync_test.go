package controller

import (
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
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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

func TestUpdateOptionValidatesUpstreamPriceSyncSettings(t *testing.T) {
	setupUpstreamPriceSyncTest(t)
	channelsKey := operation_setting.UpstreamPriceSyncChannelsOptionKey
	commandKey := operation_setting.UpstreamPriceSyncCommandOptionKey
	reportKey := operation_setting.UpstreamPriceSyncReportOptionKey

	marginKey := operation_setting.UpstreamPriceSyncMinMarginOptionKey
	defaultMarkupKey := operation_setting.UpstreamPriceSyncDefaultMarkupOptionKey
	upstreamsKey := operation_setting.UpstreamPriceSyncUpstreamsOptionKey
	templateKey := operation_setting.UpstreamPriceSyncAutoChannelOptionKey
	notifyKey := operation_setting.UpstreamPriceSyncNotifyOptionKey

	// The steps run in order: the minimum margin is checked against what is
	// saved by then.
	steps := []struct {
		name      string
		key       string
		value     string
		wantError string
	}{
		{"markup below the upstream cost", channelsKey, `[{"channel_id":3,"upstream_group":"GPT-Plus","markup":0.99}]`, "The markup of channel 3 must be from 1 to 10"},
		{"mistyped markup", channelsKey, `[{"channel_id":3,"upstream_group":"GPT-Plus","markup":13}]`, "The markup of channel 3 must be from 1 to 10"},
		{"markup under the default minimum margin of 5%", channelsKey, `[{"channel_id":3,"upstream_group":"GPT-Plus","markup":1.04}]`, "The markup of channel 3 must be at least 1.05 to keep the minimum margin"},
		{"channel listed twice", channelsKey, `[{"channel_id":3,"upstream_group":"A","markup":1.3},{"channel_id":3,"upstream_group":"B","markup":1.3}]`, "Each synced channel needs its own channel ID"},
		{"upstream group with a trailing space", channelsKey, `[{"channel_id":3,"upstream_group":"GPT-Plus ","markup":1.3}]`, "Channel 3 needs an upstream group name of up to 64 characters without leading or trailing spaces"},
		{"negative ratio limit", channelsKey, `[{"channel_id":3,"upstream_group":"GPT-Plus","markup":1.3,"max_ratio":-1}]`, "The ratio limit of channel 3 must be 0 or more"},
		{"channels not in a list", channelsKey, `{"3":"GPT-Plus"}`, "The synced channels must be a JSON list"},
		{"save channels, one with the default markup", channelsKey, `[{"channel_id":3,"upstream_group":"GPT-Plus","markup":1.05,"max_ratio":1,"auto_apply":true},{"channel_id":4,"upstream_id":"main","upstream_group":"Qwen","markup":0,"auto_apply":true,"auto_created":true}]`, ""},
		{"minimum margin a channel would not keep", marginKey, "0.1", "Raise the markup of channels #3 to at least 1.1 first"},
		{"minimum margin the default markup would not keep", marginKey, "0.31", "Raise the default markup to at least 1.31 first"},
		{"default markup under the minimum margin", defaultMarkupKey, "1.01", "The default markup must be at least 1.05 to keep the minimum margin"},
		{"lower minimum margin", marginKey, "0", ""},
		{"markup of 1 once no margin is required", channelsKey, `[{"channel_id":3,"upstream_group":"GPT-Plus","markup":1}]`, ""},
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
		{"save upstreams", upstreamsKey, `[{"id":"main","name":"Main","base_url":"https://upstream.example","enabled":true,"auto_create":true,"excluded_groups":["auto"]}]`, ""},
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
	const resendKey = "re_sendingKeyValue_abcdef4321"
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
	response = accessTokenRequest(router, "PUT", "/api/option/price_sync/credentials", browser, "", `{"resend_key":"`+resendKey+`"}`)
	assert.Contains(t, response.Body.String(), "This server has no directory for the price sync credentials (PRICE_SYNC_CREDENTIALS_DIR)")

	dir := filepath.Join(t.TempDir(), "price-sync")
	t.Setenv("PRICE_SYNC_CREDENTIALS_DIR", dir)
	response = accessTokenRequest(router, "PUT", "/api/option/price_sync/credentials", browser, "", `{"upstream_tokens":{"other":"`+upstreamToken+`"}}`)
	assert.Contains(t, response.Body.String(), "Save the upstream before entering its token")
	body := `{"upstream_tokens":{"main":"` + upstreamToken + `"},"resend_key":"` + resendKey + `","recipients":["ops@example.com","owner@example.com","ops@example.com"]}`
	response = accessTokenRequest(router, "PUT", "/api/option/price_sync/credentials", browser, "", body)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	var saved struct {
		Success bool                               `json:"success"`
		Data    service.PriceSyncCredentialsStatus `json:"data"`
	}
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &saved))
	require.True(t, saved.Success)
	assert.Equal(t, map[string]service.PriceSyncUpstreamTokenState{"main": {Hint: "…6789", BaseURL: "https://upstream.example"}}, saved.Data.UpstreamTokens)
	assert.Equal(t, "…4321", saved.Data.ResendKey)
	assert.Equal(t, []string{"o***@example.com", "o***@example.com"}, saved.Data.Recipients)
	for _, secret := range []string{upstreamToken, resendKey, "ops@example.com", "owner@example.com"} {
		assert.NotContains(t, response.Body.String(), secret)
	}
	stored := readPriceSyncCredentialsFile(t, dir)
	assert.Equal(t, map[string]service.PriceSyncUpstreamCredential{"main": {Token: upstreamToken, BaseURL: "https://upstream.example"}}, stored.UpstreamTokens)
	assert.Equal(t, resendKey, stored.ResendKey)
	assert.Equal(t, []string{"ops@example.com", "owner@example.com"}, stored.Recipients)
	info, err := os.Stat(filepath.Join(dir, "credentials.json"))
	require.NoError(t, err)
	if runtime.GOOS != "windows" {
		assert.Equal(t, os.FileMode(0o600), info.Mode().Perm(), "only the owner reads the file")
	}

	for _, invalid := range []string{
		`{"upstream_tokens":{"Main":"` + upstreamToken + `"}}`,
		`{"upstream_tokens":{"main":"short"}}`,
		`{"resend_key":"has a space in it"}`,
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
	assert.Equal(t, resendKey, stored.ResendKey, "a key left out stays")
	assert.NoFileExists(t, leftover)
	foreign := filepath.Join(dir, "one-api.db")
	require.NoError(t, os.WriteFile(foreign, []byte("data"), 0o600))
	response = accessTokenRequest(router, "PUT", "/api/option/price_sync/credentials", browser, "", `{"resend_key":""}`)
	assert.Contains(t, response.Body.String(), "The price sync credentials cannot be saved on the server")
	assert.Equal(t, resendKey, readPriceSyncCredentialsFile(t, dir).ResendKey)
	require.NoError(t, os.Remove(foreign))

	scoped, _ := createScopedAccessToken(t, user.Id, 0, "option:read", "option:write")
	for _, method := range []string{"GET", "PUT"} {
		response = accessTokenRequest(router, method, "/api/option/price_sync/credentials", scoped, "", `{"resend_key":""}`)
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
	for _, secret := range []string{upstreamToken, resendKey, "ops@example.com"} {
		assert.NotContains(t, string(encoded), secret)
	}
}

func issuePriceSyncTokenProof(t *testing.T, identity service.AuthIdentity) string {
	t.Helper()
	return issueSecurityEnrollmentProof(t, identity, service.VerificationOperation{Scope: service.VerificationScopePriceSyncTokenGenerate}, "password")
}

// The service's token is minted only from a browser session with a proof of
// its own scope, handed over in the file, never shown, and replaced before it
// expires, also when its owner has as many tokens as allowed; a token an
// administrator deleted stays deleted.
func TestPriceSyncTokenIsHandedOverAndReplaced(t *testing.T) {
	user, _ := setupAccessTokenAudit(t)
	require.NoError(t, model.DB.Model(user).Update("role", common.RoleRootUser).Error)
	dir := filepath.Join(t.TempDir(), "price-sync")
	t.Setenv("PRICE_SYNC_CREDENTIALS_DIR", dir)
	router := newPriceSyncCredentialsRouter()
	identity, browser := createAccessTokenTestSession(t, user.Id, "price-sync-token")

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
