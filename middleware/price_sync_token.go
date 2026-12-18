package middleware

import (
	"encoding/json"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
)

// forwardingHeaders are set by a proxy on the requests it forwards. Every
// request from outside reaches new-api through the reverse proxy, which sets
// X-Forwarded-For; the price sync service connects directly and sends none.
var forwardingHeaders = []string{"Forwarded", "X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto", "X-Real-IP", "CF-Connecting-IP", "True-Client-IP"}

// requestFromInsideServer reports whether a request came straight from this
// server's own network: the peer of the connection is a loopback or private
// address and no proxy forwarded it. It depends neither on the trusted proxy
// list nor on the address the proxy saw, which is the Docker bridge for the
// connections docker-proxy relays (IPv6 ones, for example).
func requestFromInsideServer(c *gin.Context) bool {
	for _, header := range forwardingHeaders {
		if len(c.Request.Header.Values(header)) > 0 {
			return false
		}
	}
	ip := net.ParseIP(c.RemoteIP())
	return ip != nil && (ip.IsLoopback() || ip.IsPrivate())
}

// priceSyncWritableOptions are the settings the price sync service writes.
var priceSyncWritableOptions = []string{
	"GroupRatio", "UserUsableGroups",
	operation_setting.UpstreamPriceSyncChannelsOptionKey, operation_setting.UpstreamPriceSyncReportOptionKey,
}

// priceSyncChannelFields are the fields of the channels the service creates.
var priceSyncChannelFields = []string{"type", "name", "key", "base_url", "group", "models", "priority", "weight", "status", "auto_ban", "remark", "test_model"}

const priceSyncWriteLockKey = "price_sync_write_locked"

func PriceSyncWriteLocked(c *gin.Context) bool {
	return c.GetBool(priceSyncWriteLockKey)
}

func priceSyncWriteUsesConfig(c *gin.Context) bool {
	switch c.Request.Method + " " + c.FullPath() {
	case "POST /api/option/price_sync/send_email", "POST /api/option/price_sync/task_check":
		return false
	case "PUT /api/option/":
		var body struct {
			Key string `json:"key"`
		}
		return common.UnmarshalBodyReusable(c, &body) != nil || body.Key != operation_setting.UpstreamPriceSyncReportOptionKey
	default:
		return c.Request.Method != http.MethodGet
	}
}

func lockPriceSyncWrite(c *gin.Context) (func(), bool) {
	operation_setting.UpstreamPriceSyncConfigWrites.Lock()
	release := operation_setting.UpstreamPriceSyncConfigWrites.Unlock
	common.OptionMapRWMutex.RLock()
	current := operation_setting.UpstreamPriceSyncConfigRevision()
	enabled := common.OptionMap[operation_setting.UpstreamPriceSyncEnabledOptionKey] == "true"
	common.OptionMapRWMutex.RUnlock()
	if c.GetHeader(operation_setting.UpstreamPriceSyncConfigRevisionHeader) != current {
		release()
		abortWithWebMessage(c, http.StatusConflict, "PRICE_SYNC_SETTINGS_CHANGED", common.NewMessage("The upstream list has changed. Refresh and try again."))
		return nil, false
	}
	// The route grant was first read before taking the lock.
	if !enabled || !priceSyncTokenMayCall(c) {
		release()
		abortWithWebMessage(c, http.StatusForbidden, "ACCESS_TOKEN_INTERNAL_ONLY", common.NewMessage("This access token cannot make this change"))
		return nil, false
	}
	c.Set(priceSyncWriteLockKey, true)
	return release, true
}

func priceSyncChannelWritable(id int) bool {
	for _, config := range operation_setting.UpstreamPriceSyncChannels() {
		if config.ChannelID != id {
			continue
		}
		upstreams := operation_setting.UpstreamPriceSyncUpstreams()
		if config.UpstreamID != "" {
			return slices.ContainsFunc(upstreams, func(upstream operation_setting.UpstreamPriceSyncUpstream) bool {
				return upstream.ID == config.UpstreamID && upstream.Enabled
			})
		}
		channel, err := model.GetChannelById(id, false)
		if err != nil {
			return false
		}
		address := strings.TrimRight(strings.TrimSpace(channel.GetBaseURL()), "/")
		return !slices.ContainsFunc(upstreams, func(upstream operation_setting.UpstreamPriceSyncUpstream) bool {
			return upstream.BaseURL == address && !upstream.Enabled
		})
	}
	return false
}

// priceSyncTokenMayCall narrows an internal-only token, the price sync
// service's, to the changes the service makes. Its scopes cover every setting
// and channel; with it the service may only set the group ratios, the usable
// groups and its own report and channel list, change model prices and model
// metadata, change the models and the status of the synced channels, and
// create channels for the upstreams the console lists. So the token reaches
// neither payment settings nor a channel's key or address. It reads what its
// scopes allow.
func priceSyncTokenMayCall(c *gin.Context) bool {
	switch c.Request.Method + " " + c.FullPath() {
	case "GET /api/option/price_sync/task_policy", "PUT /api/option/price_sync/task_policy":
		return false
	case "POST /api/option/price_sync/send_email", "POST /api/option/price_sync/task_check",
		"POST /api/option/price_sync/task_prepare", "POST /api/option/price_sync/task_apply", "POST /api/option/price_sync/remove_group":
		return true
	case "PATCH /api/option/model_pricing", "POST /api/models/", "PUT /api/models/", "POST /api/vendors/":
		return true
	case "PUT /api/option/":
		var body struct {
			Key string `json:"key"`
		}
		return common.UnmarshalBodyReusable(c, &body) == nil && slices.Contains(priceSyncWritableOptions, body.Key)
	case "POST /api/channel/:id/status":
		id, err := strconv.Atoi(c.Param("id"))
		return err == nil && priceSyncChannelWritable(id)
	case "PUT /api/channel/":
		var body map[string]json.RawMessage
		var id int
		if common.UnmarshalBodyReusable(c, &body) != nil || common.Unmarshal(body["id"], &id) != nil {
			return false
		}
		for field := range body {
			if field != "id" && field != "models" {
				return false
			}
		}
		return priceSyncChannelWritable(id)
	case "POST /api/channel/":
		var body map[string]json.RawMessage
		var mode string
		var channel map[string]json.RawMessage
		var baseURL, remark string
		if common.UnmarshalBodyReusable(c, &body) != nil || len(body) != 2 ||
			common.Unmarshal(body["mode"], &mode) != nil || mode != "single" ||
			common.Unmarshal(body["channel"], &channel) != nil ||
			common.Unmarshal(channel["base_url"], &baseURL) != nil || common.Unmarshal(channel["remark"], &remark) != nil {
			return false
		}
		for field := range channel {
			if !slices.Contains(priceSyncChannelFields, field) {
				return false
			}
		}
		return strings.HasPrefix(remark, "price-sync:") &&
			slices.ContainsFunc(operation_setting.UpstreamPriceSyncUpstreams(), func(upstream operation_setting.UpstreamPriceSyncUpstream) bool {
				return upstream.Enabled && upstream.BaseURL == baseURL
			})
	}
	return c.Request.Method == http.MethodGet
}
