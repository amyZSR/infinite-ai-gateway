package controller

import (
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"

	"github.com/Calcium-Ion/go-epay/epay"
	"github.com/gin-gonic/gin"
)

// The crypto Epay gateway takes stablecoin top-ups through a second
// Epay-protocol service, such as a self-hosted EPUSDT. RequestEpay sends pay
// methods whose type names a token and a network ("usdt.tron") to it, and
// keeps every other type on the main Epay gateway. Each gateway signs with
// its own secret, calls back on its own path and completes only its own
// orders.

const cryptoEpayNotifyPath = "/api/user/epay/crypto/notify"

const (
	// maxUnpaidCryptoTopUps caps a user's unpaid stablecoin orders. Each one
	// holds a unique amount at the gateway while it waits for payment, so a
	// flood of them could leave no free amount for other buyers.
	maxUnpaidCryptoTopUps = 5
	// cryptoTopUpPayWindow matches the gateway's order lifetime (EPUSDT's
	// order_expiration_time). Unpaid orders older than this no longer count.
	cryptoTopUpPayWindow = 30 * time.Minute
	// cryptoTopUpExpireAfter is when an unpaid stablecoin order is shown as
	// expired: well after its gateway order has lapsed.
	cryptoTopUpExpireAfter    = time.Hour
	cryptoTopUpExpiryInterval = 5 * time.Minute
)

// rejectTooManyUnpaidCryptoTopUps answers a new stablecoin order with an error
// while the user already has maxUnpaidCryptoTopUps unpaid orders that their
// gateway is still waiting for.
func rejectTooManyUnpaidCryptoTopUps(c *gin.Context, userId int) bool {
	count, err := model.CountRecentUnpaidCryptoTopUps(userId, time.Now().Add(-cryptoTopUpPayWindow).Unix())
	if err != nil {
		logger.LogError(c.Request.Context(), common.LogText("failed to count unpaid crypto top-ups user_id=%d error=%q", userId, err.Error()))
		paymentError(c, common.NewMessage("Failed to create order"))
		return true
	}
	if count >= maxUnpaidCryptoTopUps {
		paymentError(c, common.NewMessage("You already have {{max}} unpaid crypto orders. Pay one of them or try again later", map[string]any{"max": maxUnpaidCryptoTopUps}))
		return true
	}
	return false
}

// StartCryptoTopUpExpiry marks unpaid stablecoin top-ups as expired once their
// gateway order has long lapsed, so the billing history stops listing them as
// pending. A late payment still settles: RechargeEpayCrypto and the
// operator's completion accept expired stablecoin orders.
func StartCryptoTopUpExpiry() {
	if !common.IsMasterNode {
		return
	}
	go func() {
		ticker := time.NewTicker(cryptoTopUpExpiryInterval)
		defer ticker.Stop()
		for {
			expired, err := model.ExpireUnpaidCryptoTopUps(time.Now().Add(-cryptoTopUpExpireAfter).Unix())
			if err != nil {
				common.SysError(common.LogText("failed to expire unpaid crypto top-ups: %s", err.Error()))
			} else if expired > 0 {
				common.SysLog(common.LogText("expired %d unpaid crypto top-ups", expired))
			}
			<-ticker.C
		}
	}()
}

// isCryptoEpayEnabled reports whether the crypto gateway may take payments
// and settle their callbacks. It does not need a listed crypto pay method:
// a callback for an order created before the method was removed still settles.
func isCryptoEpayEnabled() bool {
	return isPaymentComplianceConfirmed() && operation_setting.GetCryptoPaymentSetting().IsConfigured()
}

func isCryptoEpayTopUpEnabled() bool {
	return isCryptoEpayEnabled() &&
		slices.ContainsFunc(operation_setting.PayMethods, func(method map[string]string) bool {
			return operation_setting.IsCryptoPayMethod(method["type"])
		})
}

// GetCryptoEpayClient returns the crypto gateway's client, or nil while the
// gateway is off. It always signs with MD5, whatever the main gateway uses.
func GetCryptoEpayClient() *epay.Client {
	if !isCryptoEpayEnabled() {
		return nil
	}
	cryptoSetting := operation_setting.GetCryptoPaymentSetting()
	client, err := epay.NewClient(&epay.Config{
		PartnerID: strings.TrimSpace(cryptoSetting.EpayPid),
		Key:       strings.TrimSpace(cryptoSetting.EpaySecret),
	}, strings.TrimSpace(cryptoSetting.EpayAddress))
	if err != nil {
		return nil
	}
	return client
}

// CryptoEpayNotify settles the crypto gateway's callbacks. Besides the
// signature it requires the configured merchant ID, and it completes only
// orders created for this gateway. The credited quota comes from the stored
// order, never from the callback.
func CryptoEpayNotify(c *gin.Context) {
	ctx := c.Request.Context()
	client := GetCryptoEpayClient()
	if client == nil {
		logger.LogWarn(ctx, common.LogText("Crypto Epay webhook rejected reason=webhook_disabled path=%q client_ip=%s", c.Request.RequestURI, c.ClientIP()))
		_, _ = c.Writer.Write([]byte("fail"))
		return
	}

	values := c.Request.URL.Query()
	if c.Request.Method == http.MethodPost {
		if err := c.Request.ParseForm(); err != nil {
			logger.LogWarn(ctx, common.LogText("Crypto Epay webhook failed to parse POST form path=%q client_ip=%s error=%q", c.Request.RequestURI, c.ClientIP(), err.Error()))
			_, _ = c.Writer.Write([]byte("fail"))
			return
		}
		values = c.Request.PostForm
	}
	params := make(map[string]string, len(values))
	for key := range values {
		params[key] = values.Get(key)
	}
	logger.LogInfo(ctx, common.LogText("Crypto Epay webhook received request path=%q client_ip=%s method=%s params=%q", c.Request.RequestURI, c.ClientIP(), c.Request.Method, common.GetJsonString(params)))

	verifyInfo, err := client.Verify(params)
	if err != nil || !verifyInfo.VerifyStatus {
		logger.LogWarn(ctx, common.LogText("Crypto Epay webhook signature verification failed path=%q client_ip=%s", c.Request.RequestURI, c.ClientIP()))
		_, _ = c.Writer.Write([]byte("fail"))
		return
	}
	if params["pid"] != client.Config.PartnerID {
		logger.LogWarn(ctx, common.LogText("Crypto Epay webhook partner id mismatch path=%q client_ip=%s callback_pid=%q", c.Request.RequestURI, c.ClientIP(), params["pid"]))
		_, _ = c.Writer.Write([]byte("fail"))
		return
	}
	if verifyInfo.TradeStatus != epay.StatusTradeSuccess {
		logger.LogInfo(ctx, common.LogText("Crypto Epay webhook ignored event trade_no=%s trade_status=%s client_ip=%s", verifyInfo.ServiceTradeNo, verifyInfo.TradeStatus, c.ClientIP()))
		_, _ = c.Writer.Write([]byte("success"))
		return
	}

	// The in-process lock is an optimisation; RechargeEpayCrypto's row lock
	// keeps duplicate and concurrent callbacks to a single credit.
	LockOrder(verifyInfo.ServiceTradeNo)
	defer UnlockOrder(verifyInfo.ServiceTradeNo)
	alreadyDone, err := model.RechargeEpayCrypto(verifyInfo.ServiceTradeNo, c.ClientIP())
	if err != nil {
		if errors.Is(err, model.ErrTopUpNotFound) || errors.Is(err, model.ErrPaymentMethodMismatch) || errors.Is(err, model.ErrTopUpStatusInvalid) {
			logger.LogWarn(ctx, common.LogText("Crypto Epay callback rejected trade_no=%s callback_money=%s client_ip=%s reason=%q", verifyInfo.ServiceTradeNo, verifyInfo.Money, c.ClientIP(), err.Error()))
		} else {
			logger.LogError(ctx, common.LogText("Crypto Epay top-up processing failed trade_no=%s client_ip=%s error=%q", verifyInfo.ServiceTradeNo, c.ClientIP(), err.Error()))
		}
		_, _ = c.Writer.Write([]byte("fail"))
		return
	}
	if alreadyDone {
		logger.LogInfo(ctx, common.LogText("Crypto Epay duplicate callback ignored trade_no=%s client_ip=%s", verifyInfo.ServiceTradeNo, c.ClientIP()))
	} else {
		logger.LogInfo(ctx, common.LogText("Crypto Epay top-up succeeded trade_no=%s gateway_trade_no=%s callback_type=%s callback_money=%s client_ip=%s", verifyInfo.ServiceTradeNo, verifyInfo.TradeNo, verifyInfo.Type, verifyInfo.Money, c.ClientIP()))
	}
	_, _ = c.Writer.Write([]byte("success"))
}
