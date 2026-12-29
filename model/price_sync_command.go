package model

import (
	"encoding/json"
	"errors"
	"strconv"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var ErrPriceSyncCommandBusy = errors.New("another price sync request is pending")

// Keep cache publication in commit order on this node. The database arbitrates
// between nodes, including the first request when the option does not exist yet.
var priceSyncCommandMu sync.Mutex

// Match the worker's COMMAND_MAX_AGE_SECONDS. A browser polling timeout is
// not an acknowledgement and must not free the slot.
const priceSyncCommandLifetime = 15 * 60

func savePriceSyncCommand(value string) error {
	const key = operation_setting.UpstreamPriceSyncCommandOptionKey
	priceSyncCommandMu.Lock()
	defer priceSyncCommandMu.Unlock()

	var next operation_setting.UpstreamPriceSyncCommand
	if value != "" {
		if err := common.UnmarshalJsonStr(value, &next); err != nil || next.ID == "" {
			return common.NewMessage("Invalid price sync request")
		}
		now := time.Now().Unix()
		if next.RequestedAt != 0 && next.RequestedAt < now-priceSyncCommandLifetime {
			// A delayed browser request must not revive an expired apply.
			return common.NewMessage("Invalid price sync request")
		}
		// Preserve optional fields (including preview) that the worker owns.
		var fields map[string]json.RawMessage
		if err := common.UnmarshalJsonStr(value, &fields); err != nil {
			return err
		}
		fields["requested_at"] = json.RawMessage(strconv.FormatInt(now, 10))
		raw, err := common.Marshal(fields)
		if err != nil {
			return err
		}
		value = string(raw)
	}
	err := DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&Option{Key: key}).Error; err != nil {
			return err
		}
		var slot Option
		if err := lockForUpdate(tx).Where(&Option{Key: key}).First(&slot).Error; err != nil {
			return err
		}
		if slot.Value != "" {
			var pending operation_setting.UpstreamPriceSyncCommand
			if err := common.UnmarshalJsonStr(slot.Value, &pending); err != nil {
				return err
			}
			if pending.ID == next.ID && next.ID != "" {
				return ErrPriceSyncCommandBusy
			}
			if pending.ID != "" && (pending.RequestedAt == 0 || pending.RequestedAt >= time.Now().Unix()-priceSyncCommandLifetime) {
				var report Option
				if err := tx.Where(&Option{Key: operation_setting.UpstreamPriceSyncReportOptionKey}).Limit(1).Find(&report).Error; err != nil {
					return err
				}
				var ack struct {
					Last struct {
						ID string `json:"id"`
					} `json:"last_command"`
				}
				if common.UnmarshalJsonStr(report.Value, &ack) != nil || ack.Last.ID != pending.ID {
					return ErrPriceSyncCommandBusy
				}
			}
		}
		return tx.Model(&slot).Update("value", value).Error
	})
	if err != nil {
		return err
	}
	BumpSyncTopic(SyncTopicOptions)
	return updateOptionMap(key, value)
}
