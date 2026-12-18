package model

import (
	"encoding/json"
	"errors"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"gorm.io/gorm"
)

var ErrPriceSyncGroupChanged = errors.New("price sync group changed")
var ErrPriceSyncPendingTasks = errors.New("channel still has pending tasks")

// Do not remove a user's own group privileges or billing history. Only
// remove this routing destination from global and per-user-group settings.
func priceSyncGroupOptions(values map[string]string, group string) (map[string]string, error) {
	out := map[string]string{}
	for _, key := range []string{"GroupRatio", "GroupGroupRatio", "UserUsableGroups", "group_ratio_setting.group_special_usable_group", "AutoGroups"} {
		raw := values[key]
		pair := groupRatioOptionPairs[key]
		if pair != "" && values[pair] != "" {
			// Both names feed one runtime map. Never overwrite unrelated
			// groups from a divergent alias during destructive cleanup.
			if raw != "" && raw != values[pair] {
				var primary, alias any
				if common.UnmarshalJsonStr(raw, &primary) != nil || common.UnmarshalJsonStr(values[pair], &alias) != nil || !reflect.DeepEqual(primary, alias) {
					return nil, ErrPriceSyncGroupChanged
				}
			}
			raw = values[pair]
		}
		if raw == "" {
			continue
		}
		var next any
		switch key {
		case "AutoGroups":
			var groups []string
			if common.UnmarshalJsonStr(raw, &groups) != nil || groups == nil {
				return nil, ErrPriceSyncGroupChanged
			}
			if !slices.Contains(groups, group) {
				continue
			}
			next = slices.DeleteFunc(groups, func(g string) bool { return g == group })
		case "GroupGroupRatio", "group_ratio_setting.group_special_usable_group":
			var groups map[string]map[string]json.RawMessage
			if common.UnmarshalJsonStr(raw, &groups) != nil || groups == nil {
				return nil, ErrPriceSyncGroupChanged
			}
			changed := false
			for _, targets := range groups {
				before := len(targets)
				delete(targets, group)
				if key == "group_ratio_setting.group_special_usable_group" {
					delete(targets, "+:"+group)
					delete(targets, "-:"+group)
				}
				changed = changed || before != len(targets)
			}
			if !changed {
				continue
			}
			next = groups
		default:
			var groups map[string]json.RawMessage
			if common.UnmarshalJsonStr(raw, &groups) != nil || groups == nil {
				return nil, ErrPriceSyncGroupChanged
			}
			if _, ok := groups[group]; !ok {
				continue
			}
			delete(groups, group)
			next = groups
		}
		encoded, err := common.Marshal(next)
		if err != nil {
			return nil, err
		}
		out[key] = string(encoded)
		if pair != "" {
			out[pair] = string(encoded)
		}
	}
	return out, nil
}

// The caller holds UpstreamPriceSyncConfigWrites. Recheck persisted settings
// and the live channel under transaction locks before any destructive change.
func RemovePriceSyncGroup(binding operation_setting.UpstreamPriceSyncChannel, up operation_setting.UpstreamPriceSyncUpstream, group string) (*Channel, bool, error) {
	key := operation_setting.UpstreamPriceSyncChannelsOptionKey
	id := binding.ChannelID
	if id <= 0 || !binding.AutoApply || !up.Enabled || (binding.UpstreamID != "" && binding.UpstreamID != up.ID) ||
		group == "" || group == "default" || group == "all" || group == "auto" || binding.UpstreamGroup == "" || binding.UpstreamGroup == "auto" || binding.UpstreamGroup == "all" {
		return nil, false, ErrPriceSyncGroupChanged
	}
	lock := GetChannelPollingLock(id)
	lock.Lock()
	defer lock.Unlock()
	var channel Channel
	shared := false
	var changes map[string]string
	err := DB.Transaction(func(tx *gorm.DB) error {
		keys := []string{key, operation_setting.UpstreamPriceSyncUpstreamsOptionKey, operation_setting.UpstreamPriceSyncEnabledOptionKey, operation_setting.UpstreamPriceSyncLockedOptionKey,
			"GroupRatio", "group_ratio_setting.group_ratio", "GroupGroupRatio", "group_ratio_setting.group_group_ratio", "UserUsableGroups", "group_ratio_setting.group_special_usable_group", "AutoGroups"}
		var opts []Option
		if err := lockForUpdate(tx).Where(map[string]any{"key": keys}).Find(&opts).Error; err != nil {
			return err
		}
		values := map[string]string{}
		common.OptionMapRWMutex.RLock()
		for _, k := range keys {
			values[k] = common.OptionMap[k]
		}
		common.OptionMapRWMutex.RUnlock()
		persisted := make(map[string]string, len(opts))
		for _, opt := range opts {
			if values[opt.Key] != opt.Value {
				return ErrPriceSyncGroupChanged
			}
			persisted[opt.Key] = opt.Value
		}
		for _, k := range []string{key, operation_setting.UpstreamPriceSyncUpstreamsOptionKey, operation_setting.UpstreamPriceSyncEnabledOptionKey} {
			if _, ok := persisted[k]; !ok {
				return ErrPriceSyncGroupChanged
			}
		}
		// In older installs only one key may exist in the database. Its
		// missing counterpart in OptionMap is then a startup default.
		for k, alias := range groupRatioOptionPairs {
			if _, exists := persisted[k]; !exists && persisted[alias] != "" {
				values[k] = persisted[alias]
			}
		}
		if values[operation_setting.UpstreamPriceSyncEnabledOptionKey] != "true" || values[operation_setting.UpstreamPriceSyncLockedOptionKey] != "false" {
			return ErrPriceSyncGroupChanged
		}
		var bindings []operation_setting.UpstreamPriceSyncChannel
		if common.UnmarshalJsonStr(values[key], &bindings) != nil {
			return ErrPriceSyncGroupChanged
		}
		pos := slices.Index(bindings, binding)
		if pos < 0 {
			return ErrPriceSyncGroupChanged
		}
		next, err := common.Marshal(slices.Delete(bindings, pos, pos+1))
		if err != nil {
			return err
		}
		var others []Channel
		if err := lockForUpdate(tx).Select("id", "group").Order("id").Find(&others).Error; err != nil {
			return err
		}
		for _, other := range others {
			if other.Id != id && slices.Contains(other.GetGroups(), group) {
				shared = true
				break
			}
		}
		if err := lockForUpdate(tx).First(&channel, id).Error; err != nil {
			return err
		}
		if !slices.Equal(channel.GetGroups(), []string{group}) || channel.BaseURL == nil || strings.TrimRight(strings.TrimSpace(*channel.BaseURL), "/") != up.BaseURL ||
			(channel.GetModelMapping() != "" && channel.GetModelMapping() != "{}") {
			return ErrPriceSyncGroupChanged
		}
		var active int64
		if err := tx.Model(&Task{}).Where("channel_id = ? AND (status IS NULL OR status NOT IN ?)", id, []TaskStatus{TaskStatusSuccess, TaskStatusFailure}).Count(&active).Error; err != nil {
			return err
		}
		if active > 0 {
			return ErrPriceSyncPendingTasks
		}
		changes = map[string]string{}
		if !shared {
			changes, err = priceSyncGroupOptions(values, group)
			if err != nil {
				return err
			}
		}
		changes[key] = string(next)
		for _, k := range slices.Sorted(maps.Keys(changes)) {
			value := changes[k]
			if err := validateOptionValue(k, value); err != nil {
				return err
			}
			opt := Option{Key: k}
			if err := tx.FirstOrCreate(&opt, Option{Key: k}).Error; err != nil {
				return err
			}
			opt.Value = value
			if err := tx.Save(&opt).Error; err != nil {
				return err
			}
		}
		if err := tx.Model(&PriceSyncTaskPolicy{}).Where("upstream_id = ? AND group_name = ? AND enabled = ?", up.ID, binding.UpstreamGroup, true).
			Updates(map[string]any{"enabled": false, "revision": gorm.Expr("revision + 1"), "lease_until": 0}).Error; err != nil {
			return err
		}
		if err := tx.Where("channel_id = ?", id).Delete(&Ability{}).Error; err != nil {
			return err
		}
		res := tx.Delete(&Channel{}, id)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != 1 {
			return ErrPriceSyncGroupChanged
		}
		return nil
	})
	if err != nil {
		return nil, false, err
	}
	for _, k := range slices.Sorted(maps.Keys(changes)) {
		if err := updateOptionMap(k, changes[k]); err != nil {
			common.SysError(common.LogText("failed to refresh price sync group option: %s", k))
		}
	}
	BumpSyncTopic(SyncTopicOptions)
	BumpSyncTopic(SyncTopicChannels)
	InvalidatePricingCache()
	return &channel, shared, nil
}
