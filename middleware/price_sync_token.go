package middleware

import (
	"encoding/json"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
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
	case "PATCH /api/option/model_pricing", "POST /api/models/", "PUT /api/models/", "POST /api/vendors/":
		return true
	case "PUT /api/option/":
		var body struct {
			Key string `json:"key"`
		}
		return common.UnmarshalBodyReusable(c, &body) == nil && slices.Contains(priceSyncWritableOptions, body.Key)
	case "POST /api/channel/:id/status":
		id, err := strconv.Atoi(c.Param("id"))
		return err == nil && operation_setting.UpstreamPriceSyncChannelListed(id)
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
		return operation_setting.UpstreamPriceSyncChannelListed(id)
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
				return upstream.BaseURL == baseURL
			})
	}
	return c.Request.Method == http.MethodGet
}
