package controller

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Calcium-Ion/go-epay/epay"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The crypto gateway in these tests is the example merchant of EPUSDT's API
// documentation: merchant ID 1000 with the secret "epusdt_secret_key".
const (
	cryptoTestAddress = "https://pay.example.com/payments/epay/v1/order/create-transaction"
	cryptoTestPid     = "1000"
	cryptoTestSecret  = "epusdt_secret_key"
	mainEpayTestKey   = "main-epay-key"
)

// setupCryptoEpayTest configures the main Epay gateway (merchant "epay_id")
// and the crypto gateway, and lists one pay method for each. model.DB is nil
// until a test opens a database.
func setupCryptoEpayTest(t *testing.T) {
	t.Helper()
	setupEpayCallbackTest(t)
	operation_setting.EpayKey = mainEpayTestKey
	operation_setting.GetPaymentSetting().EpaySignType = operation_setting.EpaySignTypeMD5
	operation_setting.PayMethods = []map[string]string{
		{"name": "Alipay", "type": "alipay"},
		{"name": "USDT (TRC20)", "type": "usdt.tron"},
	}
	cryptoSetting := operation_setting.GetCryptoPaymentSetting()
	original := *cryptoSetting
	t.Cleanup(func() { *cryptoSetting = original })
	*cryptoSetting = operation_setting.CryptoPaymentSetting{
		EpayAddress: cryptoTestAddress,
		EpayPid:     cryptoTestPid,
		EpaySecret:  cryptoTestSecret,
	}
}

// epusdtDocumentedCallback is the Epay callback shown in EPUSDT's API
// documentation, signed by merchant 1000 with "epusdt_secret_key".
func epusdtDocumentedCallback() map[string]string {
	return map[string]string{
		"pid": "1000", "trade_no": "20260523171652123456001", "out_trade_no": "ORD202605230001",
		"type": "alipay", "name": "VIP", "money": "100.0000", "trade_status": "TRADE_SUCCESS",
		"sign": "cc44fab3f264615d859f8a1fd36d2f08", "sign_type": "MD5",
	}
}

func signEpayParamsForTest(t *testing.T, pid string, key string, fields map[string]string) map[string]string {
	t.Helper()
	signer, err := epay.NewClient(&epay.Config{PartnerID: pid, Key: key}, "https://pay.example.com")
	require.NoError(t, err)
	signed, err := signer.SignParams(fields)
	require.NoError(t, err)
	return signed
}

func sendEpayCallbackForTest(t *testing.T, router *gin.Engine, method string, path string, params map[string]string) string {
	t.Helper()
	values := url.Values{}
	for key, value := range params {
		values.Set(key, value)
	}
	request := httptest.NewRequest(method, path+"?"+values.Encode(), nil)
	if method == http.MethodPost {
		request = httptest.NewRequest(method, path, strings.NewReader(values.Encode()))
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	recorder := httptest.NewRecorder()
	require.NotPanics(t, func() { router.ServeHTTP(recorder, request) })
	require.Equal(t, http.StatusOK, recorder.Code)
	return recorder.Body.String()
}

func setupCryptoEpayTestDB(t *testing.T) {
	t.Helper()
	db := setupModelListControllerTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.TopUp{}, &model.Log{}, &model.SubscriptionPlan{}))
	setCryptoEpayTestQuota(t)
}

// cryptoEpayTestDatabases are the databases the stablecoin order tests run
// on: SQLite always, MySQL and PostgreSQL when the variable names a loopback
// instance.
var cryptoEpayTestDatabases = []struct{ kind, env string }{{"sqlite", ""}, {"mysql", "TEST_MYSQL_DSN"}, {"postgres", "TEST_POSTGRES_DSN"}}

// setupCryptoEpayTestDatabase opens a fresh database of the given kind for a
// test that already ran setupCryptoEpayTest, and skips the test when the
// database is not configured.
func setupCryptoEpayTestDatabase(t *testing.T, kind string, env string) {
	t.Helper()
	if env != "" && os.Getenv(env) == "" {
		t.Skip("set " + env + " to run this database")
	}
	db := modelManagementDB(t, kind, os.Getenv(env))
	require.NoError(t, db.AutoMigrate(&model.TopUp{}, &model.Log{}))
	setCryptoEpayTestQuota(t)
}

func setCryptoEpayTestQuota(t *testing.T) {
	t.Helper()
	originalQuotaPerUnit := common.QuotaPerUnit
	originalPrice := operation_setting.Price
	originalDisplayType := operation_setting.GetGeneralSetting().QuotaDisplayType
	t.Cleanup(func() {
		common.QuotaPerUnit = originalQuotaPerUnit
		operation_setting.Price = originalPrice
		operation_setting.GetGeneralSetting().QuotaDisplayType = originalDisplayType
	})
	common.QuotaPerUnit = 500000
	operation_setting.Price = 1
	operation_setting.GetGeneralSetting().QuotaDisplayType = operation_setting.QuotaDisplayTypeUSD
}

func TestCryptoEpayClientSignsLikeEPUSDT(t *testing.T) {
	setupCryptoEpayTest(t)
	client := GetCryptoEpayClient()
	require.NotNil(t, client)

	// The order of EPUSDT's documented signing example.
	order, err := client.SignParams(map[string]string{
		"money": "100", "name": "VIP", "notify_url": "https://merchant.example/notify",
		"out_trade_no": "ORD202605230001", "return_url": "https://merchant.example/return", "type": "alipay",
	})
	require.NoError(t, err)
	assert.Equal(t, "b865b0acbb2b01554c35a1bd33351452", order["sign"])

	// An RSA main gateway does not change how the crypto gateway signs.
	merchantPrivateKey, _ := newEpayRSAKeyPairForTest(t)
	_, platformPublicKey := newEpayRSAKeyPairForTest(t)
	paymentSetting := operation_setting.GetPaymentSetting()
	paymentSetting.EpaySignType = operation_setting.EpaySignTypeRSA
	paymentSetting.EpayMerchantPrivateKey = merchantPrivateKey
	paymentSetting.EpayPlatformPublicKey = platformPublicKey
	callback, err := GetCryptoEpayClient().Verify(epusdtDocumentedCallback())
	require.NoError(t, err)
	assert.True(t, callback.VerifyStatus)
}

func TestRequestEpaySendsEachPayMethodToItsGateway(t *testing.T) {
	setupCryptoEpayTest(t)
	setupCryptoEpayTestDB(t)
	require.NoError(t, model.DB.Create(&model.User{Id: 7, Username: "crypto_route_user", Group: "default", Status: common.UserStatusEnabled}).Error)

	testCases := []struct {
		payMethod  string
		provider   string
		paymentURL string
		notifyURL  string
		pid        string
		key        string
		otherKey   string
	}{
		{
			payMethod: "alipay", provider: model.PaymentProviderEpay,
			paymentURL: "https://pay.example.com/submit.php", notifyURL: "https://dashboard.example.com/api/user/epay/notify",
			pid: "epay_id", key: mainEpayTestKey, otherKey: cryptoTestSecret,
		},
		{
			payMethod: "usdt.tron", provider: model.PaymentProviderEpayCrypto,
			paymentURL: cryptoTestAddress + "/submit.php", notifyURL: "https://dashboard.example.com/api/user/epay/crypto/notify",
			pid: cryptoTestPid, key: cryptoTestSecret, otherKey: mainEpayTestKey,
		},
	}
	for _, tc := range testCases {
		t.Run(tc.payMethod, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(recorder)
			ctx.Set("id", 7)
			ctx.Request = httptest.NewRequest(http.MethodPost, "/api/user/pay", strings.NewReader(fmt.Sprintf(`{"amount":10,"payment_method":%q}`, tc.payMethod)))
			ctx.Request.Header.Set("Content-Type", "application/json")

			RequestEpay(ctx)

			var response struct {
				Message string            `json:"message"`
				Data    map[string]string `json:"data"`
				URL     string            `json:"url"`
			}
			require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
			require.Equal(t, "success", response.Message, recorder.Body.String())
			assert.Equal(t, tc.paymentURL, response.URL)
			assert.Equal(t, tc.notifyURL, response.Data["notify_url"])
			assert.Equal(t, tc.pid, response.Data["pid"])
			assert.Equal(t, tc.payMethod, response.Data["type"])
			assert.Equal(t, "10.00", response.Data["money"])
			for key, wantValid := range map[string]bool{tc.key: true, tc.otherKey: false} {
				verifier, err := epay.NewClient(&epay.Config{PartnerID: tc.pid, Key: key}, tc.paymentURL)
				require.NoError(t, err)
				verified, err := verifier.Verify(response.Data)
				require.NoError(t, err)
				assert.Equal(t, wantValid, verified.VerifyStatus, "signed with %q", key)
			}

			order := model.GetTopUpByTradeNo(response.Data["out_trade_no"])
			require.NotNil(t, order)
			assert.Equal(t, tc.provider, order.PaymentProvider)
			assert.Equal(t, tc.payMethod, order.PaymentMethod)
			assert.Equal(t, int64(10), order.Amount)
			assert.Equal(t, common.TopUpStatusPending, order.Status)
		})
	}
}

func TestCryptoEpayNotifyRejectsCallbacksBeforeSettlement(t *testing.T) {
	setupCryptoEpayTest(t)
	router := gin.New()
	router.Any(cryptoEpayNotifyPath, CryptoEpayNotify)
	paid := map[string]string{
		"trade_no": "T1", "out_trade_no": "ORDER1", "type": "usdt.tron", "name": "credits",
		"money": "10.0000", "trade_status": epay.StatusTradeSuccess,
	}
	waiting := map[string]string{
		"trade_no": "T1", "out_trade_no": "ORDER1", "type": "usdt.tron", "name": "credits",
		"money": "10.0000", "trade_status": "WAIT_BUYER_PAY",
	}
	invalidSign := signEpayParamsForTest(t, cryptoTestPid, cryptoTestSecret, paid)
	invalidSign["sign"] = "invalid"
	unsigned := signEpayParamsForTest(t, cryptoTestPid, cryptoTestSecret, paid)
	delete(unsigned, "sign")

	// model.DB is nil: a callback that reached settlement would panic.
	testCases := []struct {
		name   string
		params map[string]string
		want   string
	}{
		{"signed with the main gateway's key", signEpayParamsForTest(t, cryptoTestPid, mainEpayTestKey, paid), "fail"},
		{"signed for another merchant ID", signEpayParamsForTest(t, "1001", cryptoTestSecret, paid), "fail"},
		{"invalid signature", invalidSign, "fail"},
		{"missing signature", unsigned, "fail"},
		{"valid event that is not a payment", signEpayParamsForTest(t, cryptoTestPid, cryptoTestSecret, waiting), "success"},
	}
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		for _, tc := range testCases {
			t.Run(method+"/"+tc.name, func(t *testing.T) {
				assert.Equal(t, tc.want, sendEpayCallbackForTest(t, router, method, cryptoEpayNotifyPath, tc.params))
			})
		}
	}

	t.Run("gateway not configured", func(t *testing.T) {
		operation_setting.GetCryptoPaymentSetting().EpaySecret = ""
		body := sendEpayCallbackForTest(t, router, http.MethodGet, cryptoEpayNotifyPath, epusdtDocumentedCallback())
		assert.Equal(t, "fail", body)
	})
}

func TestCryptoEpayNotifyCompletesOnlyCryptoOrders(t *testing.T) {
	setupCryptoEpayTest(t)
	setupCryptoEpayTestDB(t)
	require.NoError(t, model.DB.Create(&model.User{Id: 8, Username: "crypto_notify_user", Status: common.UserStatusEnabled}).Error)
	createOrder := func(tradeNo string, provider string, payMethod string) {
		require.NoError(t, model.DB.Create(&model.TopUp{
			UserId: 8, Amount: 2, Money: 2, TradeNo: tradeNo, PaymentMethod: payMethod,
			PaymentProvider: provider, CreateTime: common.GetTimestamp(), Status: common.TopUpStatusPending,
		}).Error)
	}
	userQuota := func() int {
		var user model.User
		require.NoError(t, model.DB.Select("quota").Where("id = ?", 8).First(&user).Error)
		return user.Quota
	}
	orderStatus := func(tradeNo string) string {
		order := model.GetTopUpByTradeNo(tradeNo)
		require.NotNil(t, order)
		return order.Status
	}
	createOrder("ORD202605230001", model.PaymentProviderEpayCrypto, "usdt.tron")
	createOrder("CRYPTOORDER2", model.PaymentProviderEpayCrypto, "usdt.tron")
	createOrder("MAINORDER1", model.PaymentProviderEpay, "alipay")
	router := gin.New()
	router.Any(cryptoEpayNotifyPath, CryptoEpayNotify)
	router.Any("/api/user/epay/notify", EpayNotify)
	paidFields := func(tradeNo string) map[string]string {
		return map[string]string{
			"trade_no": "T-" + tradeNo, "out_trade_no": tradeNo, "type": "alipay", "name": "credits",
			"money": "2.0000", "trade_status": epay.StatusTradeSuccess,
		}
	}

	// EPUSDT's documented callback credits the stored order amount once.
	// Its type echoes "alipay", which must not replace the stored pay method.
	assert.Equal(t, "success", sendEpayCallbackForTest(t, router, http.MethodGet, cryptoEpayNotifyPath, epusdtDocumentedCallback()))
	assert.Equal(t, 2*500000, userQuota())
	order := model.GetTopUpByTradeNo("ORD202605230001")
	require.NotNil(t, order)
	assert.Equal(t, common.TopUpStatusSuccess, order.Status)
	assert.Equal(t, "usdt.tron", order.PaymentMethod)

	assert.Equal(t, "success", sendEpayCallbackForTest(t, router, http.MethodGet, cryptoEpayNotifyPath, epusdtDocumentedCallback()))
	assert.Equal(t, 2*500000, userQuota(), "a repeated callback must not credit again")

	// A crypto callback cannot complete a main gateway order, and the reverse.
	cryptoSigned := signEpayParamsForTest(t, cryptoTestPid, cryptoTestSecret, paidFields("MAINORDER1"))
	assert.Equal(t, "fail", sendEpayCallbackForTest(t, router, http.MethodGet, cryptoEpayNotifyPath, cryptoSigned))
	assert.Equal(t, common.TopUpStatusPending, orderStatus("MAINORDER1"))

	mainSigned := signEpayParamsForTest(t, "epay_id", mainEpayTestKey, paidFields("CRYPTOORDER2"))
	assert.Equal(t, "fail", sendEpayCallbackForTest(t, router, http.MethodGet, "/api/user/epay/notify", mainSigned))
	assert.Equal(t, common.TopUpStatusPending, orderStatus("CRYPTOORDER2"))
	assert.Equal(t, 2*500000, userQuota())
}

func TestRequestEpayCapsUnpaidCryptoOrdersPerUser(t *testing.T) {
	recent := time.Now().Add(-10 * time.Minute).Unix()
	pastPayWindow := time.Now().Add(-31 * time.Minute).Unix()
	type orders struct {
		provider string
		status   string
		created  int64
		count    int
	}
	testCases := []struct {
		name        string
		existing    []orders
		payMethod   string
		wantCreated bool
	}{
		{
			name:        "four unpaid crypto orders leave room for a fifth",
			existing:    []orders{{model.PaymentProviderEpayCrypto, common.TopUpStatusPending, recent, 4}},
			payMethod:   "usdt.tron",
			wantCreated: true,
		},
		{
			name:        "five unpaid crypto orders block a sixth",
			existing:    []orders{{model.PaymentProviderEpayCrypto, common.TopUpStatusPending, recent, 5}},
			payMethod:   "usdt.tron",
			wantCreated: false,
		},
		{
			name: "unpaid crypto orders past the gateway's pay window no longer count",
			existing: []orders{
				{model.PaymentProviderEpayCrypto, common.TopUpStatusPending, pastPayWindow, 5},
				{model.PaymentProviderEpayCrypto, common.TopUpStatusPending, recent, 4},
			},
			payMethod:   "usdt.tron",
			wantCreated: true,
		},
		{
			name: "unpaid Epay orders and paid or expired crypto orders do not count",
			existing: []orders{
				{model.PaymentProviderEpay, common.TopUpStatusPending, recent, 5},
				{model.PaymentProviderEpayCrypto, common.TopUpStatusSuccess, recent, 5},
				{model.PaymentProviderEpayCrypto, common.TopUpStatusExpired, recent, 5},
			},
			payMethod:   "usdt.tron",
			wantCreated: true,
		},
		{
			name:        "Epay orders are not capped by unpaid crypto orders",
			existing:    []orders{{model.PaymentProviderEpayCrypto, common.TopUpStatusPending, recent, 5}},
			payMethod:   "alipay",
			wantCreated: true,
		},
	}
	for _, database := range cryptoEpayTestDatabases {
		t.Run(database.kind, func(t *testing.T) {
			setupCryptoEpayTest(t)
			setupCryptoEpayTestDatabase(t, database.kind, database.env)
			for i, tc := range testCases {
				t.Run(tc.name, func(t *testing.T) {
					userId := 20 + i
					require.NoError(t, model.DB.Create(&model.User{
						Id: userId, Username: fmt.Sprintf("crypto_cap_user_%d", i), AffCode: fmt.Sprintf("CAP%d", userId),
						Group: "default", Status: common.UserStatusEnabled,
					}).Error)
					for j, group := range tc.existing {
						payMethod := "usdt.tron"
						if group.provider == model.PaymentProviderEpay {
							payMethod = "alipay"
						}
						for k := range group.count {
							require.NoError(t, model.DB.Create(&model.TopUp{
								UserId: userId, Amount: 10, Money: 10, TradeNo: fmt.Sprintf("CAP%d-%d-%d", userId, j, k), PaymentMethod: payMethod,
								PaymentProvider: group.provider, CreateTime: group.created, Status: group.status,
							}).Error)
						}
					}
					recorder := httptest.NewRecorder()
					ctx, _ := gin.CreateTestContext(recorder)
					ctx.Set("id", userId)
					ctx.Request = httptest.NewRequest(http.MethodPost, "/api/user/pay", strings.NewReader(fmt.Sprintf(`{"amount":10,"payment_method":%q}`, tc.payMethod)))
					ctx.Request.Header.Set("Content-Type", "application/json")

					RequestEpay(ctx)

					var response struct {
						Message       string         `json:"message"`
						MessageKey    string         `json:"message_key"`
						MessageParams map[string]any `json:"message_params"`
					}
					require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
					var created int64
					require.NoError(t, model.DB.Model(&model.TopUp{}).Where("user_id = ? AND trade_no LIKE ?", userId, "USR%").Count(&created).Error)
					if tc.wantCreated {
						assert.Equal(t, "success", response.Message, recorder.Body.String())
						assert.Equal(t, int64(1), created)
						return
					}
					assert.Equal(t, "error", response.Message)
					assert.Equal(t, "You already have {{max}} unpaid crypto orders. Pay one of them or try again later", response.MessageKey)
					assert.Equal(t, map[string]any{"max": float64(5)}, response.MessageParams)
					assert.Zero(t, created)
				})
			}
		})
	}
}

func TestExpiredCryptoTopUpsStillSettle(t *testing.T) {
	for _, database := range cryptoEpayTestDatabases {
		t.Run(database.kind, func(t *testing.T) {
			setupCryptoEpayTest(t)
			setupCryptoEpayTestDatabase(t, database.kind, database.env)
			const userId = 12
			require.NoError(t, model.DB.Create(&model.User{Id: userId, Username: "crypto_expiry_user", Status: common.UserStatusEnabled}).Error)
			now := time.Now()
			createOrder := func(tradeNo string, provider string, payMethod string, created time.Time) {
				require.NoError(t, model.DB.Create(&model.TopUp{
					UserId: userId, Amount: 2, Money: 2, TradeNo: tradeNo, PaymentMethod: payMethod,
					PaymentProvider: provider, CreateTime: created.Unix(), Status: common.TopUpStatusPending,
				}).Error)
			}
			orderStatus := func(tradeNo string) string {
				order := model.GetTopUpByTradeNo(tradeNo)
				require.NotNil(t, order)
				return order.Status
			}
			userQuota := func() int {
				var user model.User
				require.NoError(t, model.DB.Select("quota").Where("id = ?", userId).First(&user).Error)
				return user.Quota
			}
			createOrder("CRYPTOLATE", model.PaymentProviderEpayCrypto, "usdt.tron", now.Add(-2*time.Hour))
			createOrder("CRYPTOMANUAL", model.PaymentProviderEpayCrypto, "usdt.tron", now.Add(-2*time.Hour))
			createOrder("CRYPTORECENT", model.PaymentProviderEpayCrypto, "usdt.tron", now.Add(-10*time.Minute))
			createOrder("MAINOLD", model.PaymentProviderEpay, "alipay", now.Add(-2*time.Hour))

			// Only stablecoin orders created before the cutoff expire.
			expired, err := model.ExpireUnpaidCryptoTopUps(now.Add(-time.Hour).Unix())
			require.NoError(t, err)
			assert.Equal(t, int64(2), expired)
			for tradeNo, want := range map[string]string{
				"CRYPTOLATE": common.TopUpStatusExpired, "CRYPTOMANUAL": common.TopUpStatusExpired,
				"CRYPTORECENT": common.TopUpStatusPending, "MAINOLD": common.TopUpStatusPending,
			} {
				assert.Equal(t, want, orderStatus(tradeNo), tradeNo)
			}

			// A transfer the gateway confirms after expiry is still credited, once.
			router := gin.New()
			router.Any(cryptoEpayNotifyPath, CryptoEpayNotify)
			latePayment := signEpayParamsForTest(t, cryptoTestPid, cryptoTestSecret, map[string]string{
				"trade_no": "T-CRYPTOLATE", "out_trade_no": "CRYPTOLATE", "type": "usdt.tron", "name": "credits",
				"money": "2.0000", "trade_status": epay.StatusTradeSuccess,
			})
			assert.Equal(t, "success", sendEpayCallbackForTest(t, router, http.MethodPost, cryptoEpayNotifyPath, latePayment))
			assert.Equal(t, common.TopUpStatusSuccess, orderStatus("CRYPTOLATE"))
			assert.Equal(t, 2*500000, userQuota())
			assert.Equal(t, "success", sendEpayCallbackForTest(t, router, http.MethodPost, cryptoEpayNotifyPath, latePayment))
			assert.Equal(t, 2*500000, userQuota(), "a repeated callback must not credit again")

			// An admin completes an expired stablecoin order by hand.
			require.NoError(t, model.ManualCompleteTopUp("CRYPTOMANUAL", "127.0.0.1"))
			assert.Equal(t, common.TopUpStatusSuccess, orderStatus("CRYPTOMANUAL"))
			assert.Equal(t, 4*500000, userQuota())

			// An expired order of any other gateway stays closed.
			require.NoError(t, model.DB.Model(&model.TopUp{}).Where("trade_no = ?", "MAINOLD").Update("status", common.TopUpStatusExpired).Error)
			err = model.ManualCompleteTopUp("MAINOLD", "127.0.0.1")
			require.Error(t, err)
			assert.Equal(t, "Order is not pending payment and cannot be completed", err.Error())
			assert.Equal(t, 4*500000, userQuota())
		})
	}
}

func TestGetTopUpInfoListsPayMethodsOfConfiguredGateways(t *testing.T) {
	testCases := []struct {
		name            string
		mainKey         string
		cryptoSecret    string
		wantTypes       []string
		wantOnlineTopUp bool
	}{
		{"both gateways configured", mainEpayTestKey, cryptoTestSecret, []string{"alipay", "usdt.tron"}, true},
		{"only the main gateway configured", mainEpayTestKey, "", []string{"alipay"}, true},
		{"only the crypto gateway configured", "", cryptoTestSecret, []string{"usdt.tron"}, true},
		{"no gateway configured", "", "", []string{}, false},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			setupCryptoEpayTest(t)
			operation_setting.EpayKey = tc.mainKey
			operation_setting.GetCryptoPaymentSetting().EpaySecret = tc.cryptoSecret
			recorder := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(recorder)
			ctx.Request = httptest.NewRequest(http.MethodGet, "/api/user/topup/info", nil)

			GetTopUpInfo(ctx)

			var response struct {
				Success bool `json:"success"`
				Data    struct {
					EnableOnlineTopUp bool                `json:"enable_online_topup"`
					PayMethods        []map[string]string `json:"pay_methods"`
				} `json:"data"`
			}
			require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
			require.True(t, response.Success)
			types := []string{}
			for _, method := range response.Data.PayMethods {
				types = append(types, method["type"])
			}
			assert.Equal(t, tc.wantTypes, types)
			assert.Equal(t, tc.wantOnlineTopUp, response.Data.EnableOnlineTopUp)
		})
	}
}

func TestSubscriptionEpayRejectsCryptoPayMethod(t *testing.T) {
	setupCryptoEpayTest(t)
	setupCryptoEpayTestDB(t)
	plan := &model.SubscriptionPlan{
		Id: 9701, Title: "Crypto Guard Plan", PriceAmount: 9.99, Currency: "USD",
		DurationUnit: model.SubscriptionDurationMonth, DurationValue: 1, Enabled: true, TotalAmount: 1000,
	}
	require.NoError(t, model.DB.Create(plan).Error)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Set("id", 7)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/api/subscription/epay/pay", strings.NewReader(`{"plan_id":9701,"payment_method":"usdt.tron"}`))
	ctx.Request.Header.Set("Content-Type", "application/json")

	SubscriptionRequestEpay(ctx)

	var response struct {
		Success bool   `json:"success"`
		Message string `json:"message"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	assert.False(t, response.Success)
	assert.Equal(t, "Payment method does not exist", response.Message)
}

func TestUpdateOptionValidatesCryptoPaymentSettings(t *testing.T) {
	db := setupModelListControllerTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.Option{}))
	originalOptionMap := common.OptionMap
	originalEpayID := operation_setting.EpayId
	originalEpayKey := operation_setting.EpayKey
	cryptoSetting := operation_setting.GetCryptoPaymentSetting()
	originalCryptoSetting := *cryptoSetting
	t.Cleanup(func() {
		common.OptionMap = originalOptionMap
		operation_setting.EpayId = originalEpayID
		operation_setting.EpayKey = originalEpayKey
		*cryptoSetting = originalCryptoSetting
	})
	common.OptionMap = map[string]string{}
	operation_setting.EpayId = "2001"
	operation_setting.EpayKey = mainEpayTestKey
	*cryptoSetting = operation_setting.CryptoPaymentSetting{}
	const addressError = "The crypto gateway address must be an https:// URL without query parameters"

	steps := []struct {
		name      string
		key       string
		value     string
		wantError string
	}{
		{"plain HTTP address", operation_setting.CryptoEpayAddressOptionKey, "http://pay.example.com/payments/epay/v1/order/create-transaction", addressError},
		{"address with a query", operation_setting.CryptoEpayAddressOptionKey, "https://pay.example.com/submit?pid=1", addressError},
		{"address without a host", operation_setting.CryptoEpayAddressOptionKey, "pay.example.com", addressError},
		{"save address", operation_setting.CryptoEpayAddressOptionKey, cryptoTestAddress, ""},
		{"merchant ID that is not a number", operation_setting.CryptoEpayPidOptionKey, "pid-1000", "The crypto gateway merchant ID must be a number"},
		{"merchant ID of the main gateway", operation_setting.CryptoEpayPidOptionKey, "2001", "The crypto gateway merchant ID must differ from the Epay merchant ID"},
		{"save merchant ID", operation_setting.CryptoEpayPidOptionKey, cryptoTestPid, ""},
		{"secret of the main gateway", operation_setting.CryptoEpaySecretOptionKey, " " + mainEpayTestKey + " ", "The crypto gateway secret must differ from the Epay secret key"},
		{"save secret", operation_setting.CryptoEpaySecretOptionKey, cryptoTestSecret, ""},
		{"main merchant ID set to the crypto one", "EpayId", cryptoTestPid, "The crypto gateway merchant ID must differ from the Epay merchant ID"},
		{"main secret set to the crypto one", "EpayKey", " " + cryptoTestSecret + " ", "The crypto gateway secret must differ from the Epay secret key"},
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
	assert.Equal(t, operation_setting.CryptoPaymentSetting{
		EpayAddress: cryptoTestAddress, EpayPid: cryptoTestPid, EpaySecret: cryptoTestSecret,
	}, *cryptoSetting)

	// The secret is never sent back to the settings page.
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodGet, "/api/option/", nil)
	GetOptions(ctx)
	var response struct {
		Success bool           `json:"success"`
		Data    []model.Option `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	require.True(t, response.Success)
	returned := make(map[string]string, len(response.Data))
	for _, option := range response.Data {
		returned[option.Key] = option.Value
	}
	assert.Equal(t, cryptoTestAddress, returned[operation_setting.CryptoEpayAddressOptionKey])
	assert.Equal(t, cryptoTestPid, returned[operation_setting.CryptoEpayPidOptionKey])
	assert.NotContains(t, returned, operation_setting.CryptoEpaySecretOptionKey)
}
