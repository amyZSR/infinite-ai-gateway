package controller

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"maps"
	"slices"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
)

// GetUpstreamPriceSyncRevision answers the poll of the price sync service
// (deploy kit). The service polls without a credential, so polling adds no
// access token audit rows, and reads the settings with its token only when
// the revision changes. The revision changes with the service's settings and
// requests, the group ratios and the model prices, not with the report the
// service writes. It is keyed with the session secret, so it tells nothing
// but that something changed.
func GetUpstreamPriceSyncRevision(c *gin.Context) {
	mac := hmac.New(sha256.New, []byte(common.SessionSecret))
	common.OptionMapRWMutex.RLock()
	keys := []string{
		operation_setting.UpstreamPriceSyncEnabledOptionKey,
		operation_setting.UpstreamPriceSyncChannelsOptionKey,
		operation_setting.UpstreamPriceSyncCommandOptionKey,
		"GroupRatio", "group_ratio_setting.group_ratio",
		"GroupGroupRatio", "group_ratio_setting.group_group_ratio",
	}
	for _, key := range slices.Sorted(maps.Keys(common.OptionMap)) {
		if model.IsModelPricingOption(key) {
			keys = append(keys, key)
		}
	}
	for _, key := range keys {
		mac.Write([]byte(key))
		mac.Write([]byte{0})
		mac.Write([]byte(common.OptionMap[key]))
		mac.Write([]byte{0})
	}
	common.OptionMapRWMutex.RUnlock()
	common.ApiSuccess(c, gin.H{"revision": hex.EncodeToString(mac.Sum(nil)[:16])})
}
