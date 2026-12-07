package operation_setting

import (
	"net/url"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/config"
)

// CryptoPaymentSetting configures a second Epay-protocol gateway for
// stablecoin top-ups, such as a self-hosted EPUSDT. It has its own merchant
// ID and MD5 secret, apart from the main Epay gateway, so callbacks signed
// for one gateway can never complete the other gateway's orders.
type CryptoPaymentSetting struct {
	// EpayAddress is the gateway's Epay base address; orders are submitted
	// to EpayAddress + "/submit.php".
	EpayAddress string `json:"epay_address"`
	EpayPid     string `json:"epay_pid"`
	EpaySecret  string `json:"epay_secret"`
}

const (
	CryptoEpayAddressOptionKey = "crypto_payment_setting.epay_address"
	CryptoEpayPidOptionKey     = "crypto_payment_setting.epay_pid"
	CryptoEpaySecretOptionKey  = "crypto_payment_setting.epay_secret"
)

var cryptoPaymentSetting = CryptoPaymentSetting{}

func init() {
	config.GlobalConfig.Register("crypto_payment_setting", &cryptoPaymentSetting)
}

func GetCryptoPaymentSetting() *CryptoPaymentSetting {
	return &cryptoPaymentSetting
}

// IsConfigured reports whether the address, merchant ID and secret are all set.
func (s *CryptoPaymentSetting) IsConfigured() bool {
	return strings.TrimSpace(s.EpayAddress) != "" &&
		strings.TrimSpace(s.EpayPid) != "" &&
		strings.TrimSpace(s.EpaySecret) != ""
}

// IsCryptoPayMethod reports whether a pay method belongs to the crypto
// gateway. Its types name a token and a network, such as "usdt.tron"; the
// main Epay gateway's types (alipay, wxpay, ...) contain no dot.
func IsCryptoPayMethod(payMethodType string) bool {
	return strings.Contains(payMethodType, ".")
}

// ValidateCryptoPaymentOption checks a change to the crypto gateway settings.
// An empty value is allowed: it turns the gateway off.
func ValidateCryptoPaymentOption(key, value string) error {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil
	}
	switch key {
	case CryptoEpayAddressOptionKey:
		// The buyer's browser is sent here to see the receiving address, so
		// the page must not be served over plain HTTP.
		address, err := url.Parse(value)
		if err != nil || address.Scheme != "https" || address.Host == "" || address.RawQuery != "" || address.Fragment != "" {
			return common.NewMessage("The crypto gateway address must be an https:// URL without query parameters")
		}
	case CryptoEpayPidOptionKey:
		if _, err := strconv.ParseUint(value, 10, 64); err != nil {
			return common.NewMessage("The crypto gateway merchant ID must be a number")
		}
		// Saved values are written under OptionMapRWMutex by the option update path.
		common.OptionMapRWMutex.RLock()
		epayId := strings.TrimSpace(EpayId)
		common.OptionMapRWMutex.RUnlock()
		if value == epayId {
			return common.NewMessage("The crypto gateway merchant ID must differ from the Epay merchant ID")
		}
	case CryptoEpaySecretOptionKey:
		// A shared secret would let the main gateway's key sign crypto callbacks.
		common.OptionMapRWMutex.RLock()
		epayKey := strings.TrimSpace(EpayKey)
		common.OptionMapRWMutex.RUnlock()
		if value == epayKey {
			return common.NewMessage("The crypto gateway secret must differ from the Epay secret key")
		}
	// The same rules hold when the main gateway's values change later.
	case "EpayId":
		common.OptionMapRWMutex.RLock()
		cryptoPid := strings.TrimSpace(cryptoPaymentSetting.EpayPid)
		common.OptionMapRWMutex.RUnlock()
		if value == cryptoPid {
			return common.NewMessage("The crypto gateway merchant ID must differ from the Epay merchant ID")
		}
	case "EpayKey":
		common.OptionMapRWMutex.RLock()
		cryptoSecret := strings.TrimSpace(cryptoPaymentSetting.EpaySecret)
		common.OptionMapRWMutex.RUnlock()
		if value == cryptoSecret {
			return common.NewMessage("The crypto gateway secret must differ from the Epay secret key")
		}
	}
	return nil
}
