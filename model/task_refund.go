package model

import (
	"errors"
	"fmt"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

// A task's outstanding quota is also its refund marker. Claim the exact
// persisted amount and reverse all balances in the same primary DB transaction.
// Queued batch writes and Redis must never run ahead of a failed transaction.
type taskRefund struct {
	userID, channelID, tokenID, subscriptionID, quota int
}

// RefundToQuota returns whether this caller committed the refund. A completed
// task may still owe a partial return of its initial reservation.
func (t *Task) RefundToQuota(remaining int) (bool, error) {
	if remaining < 0 || remaining >= t.Quota {
		return false, errors.New("invalid final task quota")
	}
	r := taskRefund{userID: t.UserId, channelID: t.ChannelId, tokenID: t.PrivateData.TokenId, quota: t.Quota - remaining}
	if t.PrivateData.BillingSource == "subscription" {
		if t.PrivateData.SubscriptionId <= 0 {
			return false, errors.New("missing task subscription")
		}
		r.subscriptionID = t.PrivateData.SubscriptionId
	}
	return r.apply(remaining, func(tx *gorm.DB) *gorm.DB {
		return tx.Model(&Task{}).Where("id = ? AND user_id = ? AND channel_id = ? AND status = ?",
			t.ID, t.UserId, t.ChannelId, t.Status)
	})
}

func (t *Midjourney) RefundAccounting() (bool, error) {
	r := taskRefund{userID: t.UserId, channelID: t.GetBillingChannelId(), tokenID: t.TokenId, quota: t.Quota}
	return r.apply(0, func(tx *gorm.DB) *gorm.DB {
		return tx.Model(&Midjourney{}).Where("id = ? AND user_id = ? AND channel_id = ? AND status = ? AND status <> ?",
			t.Id, t.UserId, t.ChannelId, t.Status, TaskStatusSuccess)
	})
}

func (r taskRefund) apply(remaining int, target func(*gorm.DB) *gorm.DB) (bool, error) {
	if r.quota <= 0 || r.quota > common.MaxQuota || r.userID <= 0 {
		return false, errors.New("invalid task refund")
	}
	var applied bool
	var token Token
	err := DB.Transaction(func(tx *gorm.DB) error {
		claim := target(tx).Where("quota = ?", remaining+r.quota).Update("quota", remaining)
		if claim.Error != nil {
			return claim.Error
		}
		if claim.RowsAffected != 1 {
			// A concurrent winner may already have committed this refund.
			var cleared int64
			if err := target(tx).Where("quota = ?", remaining).Count(&cleared).Error; err != nil {
				return err
			}
			if cleared == 1 {
				return nil
			}
			return errors.New("task no longer matches the requested refund")
		}

		user := tx.Model(&User{}).Where("id = ?", r.userID)
		updates := map[string]any{"used_quota": gorm.Expr("used_quota - ?", r.quota)}
		if r.subscriptionID > 0 {
			if err := postConsumeUserSubscriptionDeltaTx(tx, r.subscriptionID, -int64(r.quota)); err != nil {
				return err
			}
		} else {
			user = user.Where("quota <= ?", common.MaxWalletQuota-r.quota)
			updates["quota"] = gorm.Expr("quota + ?", r.quota)
		}
		result := user.Updates(updates)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return errors.New("cannot credit task owner")
		}
		if r.tokenID > 0 {
			// A removed token may still own a reservation. Restore its ledger
			// without reactivating it or creating a replacement.
			if err := lockForUpdate(tx.Unscoped()).Select("id", "key", "deleted_at").
				Where("id = ? AND user_id = ?", r.tokenID, r.userID).First(&token).Error; err != nil {
				return fmt.Errorf("load reserved token: %w", err)
			}
			credit := increaseTokenQuotaTx(tx.Unscoped(), r.tokenID, r.quota)
			if credit.Error != nil {
				return credit.Error
			}
			if credit.RowsAffected != 1 {
				return errors.New("cannot restore task token quota")
			}
		}
		// A retired channel may no longer have a statistics row.
		if r.channelID > 0 {
			if err := tx.Model(&Channel{}).Where("id = ?", r.channelID).
				Update("used_quota", gorm.Expr("used_quota - ?", r.quota)).Error; err != nil {
				return err
			}
		}
		applied = true
		return nil
	})
	if err != nil || !applied {
		return false, err
	}
	if r.subscriptionID == 0 {
		syncCreditUserQuotaCache(r.userID, r.quota, "task refund")
	}
	if common.RedisEnabled && r.tokenID > 0 && !token.DeletedAt.Valid {
		if _, err := cacheApplyTokenQuotaDelta(r.tokenID, token.Key, int64(r.quota)); err != nil {
			common.SysLog(common.LogText("failed to increase token quota: %s", err.Error()))
		}
	}
	return true, nil
}
