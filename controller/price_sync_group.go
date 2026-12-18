package controller

import (
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
)

// There is deliberately no generic channel deletion grant for worker tokens.
func RemoveMissingPriceSyncGroup(c *gin.Context) {
	if !middleware.PriceSyncWriteLocked(c) {
		taskFailure(c, http.StatusForbidden, "PRICE_SYNC_WORKER_REQUIRED")
		return
	}
	var req struct {
		ChannelID     int    `json:"channel_id"`
		UpstreamID    string `json:"upstream_id"`
		UpstreamGroup string `json:"upstream_group"`
		Group         string `json:"group"`
		HasToken      bool   `json:"has_token"`
	}
	if common.DecodeJson(http.MaxBytesReader(c.Writer, c.Request.Body, 4096), &req) != nil || req.ChannelID <= 0 || req.UpstreamID == "" || req.UpstreamGroup == "" || req.Group == "" {
		taskFailure(c, 400, "INVALID_GROUP_REMOVAL")
		return
	}
	up, found := service.TaskSource(req.UpstreamID)
	bindings := operation_setting.UpstreamPriceSyncChannels()
	pos := slices.IndexFunc(bindings, func(b operation_setting.UpstreamPriceSyncChannel) bool {
		return b.ChannelID == req.ChannelID && b.AutoApply && (b.UpstreamID == up.ID || b.UpstreamID == "") && b.UpstreamGroup == req.UpstreamGroup
	})
	common.OptionMapRWMutex.RLock()
	unlocked := common.OptionMap[operation_setting.UpstreamPriceSyncLockedOptionKey] == "false"
	common.OptionMapRWMutex.RUnlock()
	if !found || !unlocked || pos < 0 {
		taskFailure(c, 409, "PRICE_SYNC_SETTINGS_CHANGED")
		return
	}
	channel, err := model.GetChannelById(req.ChannelID, false)
	if err != nil || channel.BaseURL == nil || strings.TrimRight(strings.TrimSpace(*channel.BaseURL), "/") != up.BaseURL ||
		!slices.Equal(channel.GetGroups(), []string{req.Group}) {
		taskFailure(c, 409, "PRICE_SYNC_SETTINGS_CHANGED")
		return
	}
	if !service.ConfirmMissingPriceSyncGroup(c.Request.Context(), up, req.UpstreamGroup, req.HasToken || bindings[pos].AutoCreated) {
		taskFailure(c, 409, "UPSTREAM_GROUP_REMOVAL_UNCONFIRMED")
		return
	}
	removed, shared, err := model.RemovePriceSyncGroup(bindings[pos], up, req.Group)
	if errors.Is(err, model.ErrPriceSyncPendingTasks) {
		taskFailure(c, 409, "PRICE_SYNC_CHANNEL_HAS_PENDING_TASKS")
		return
	}
	if err != nil {
		taskFailure(c, 409, "PRICE_SYNC_GROUP_REMOVAL_FAILED")
		return
	}
	service.RevokeDeletedChannelCredentials([]*model.Channel{removed})
	model.InitChannelCache()
	service.InvalidateProxyClient(removed.GetSetting().Proxy)
	recordManageAudit(c, "channel.delete", map[string]any{"channel_id": removed.Id, "name": removed.Name, "group": req.Group, "shared": shared, "reason": "upstream_group_missing"})
	common.OptionMapRWMutex.RLock()
	revision := operation_setting.UpstreamPriceSyncConfigRevision()
	common.OptionMapRWMutex.RUnlock()
	common.ApiSuccess(c, gin.H{"removed": true, "shared": shared, "config_revision": revision})
}
