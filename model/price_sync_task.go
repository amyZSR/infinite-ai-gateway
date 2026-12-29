package model

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"gorm.io/gorm"
)

// One explicit approval per upstream/group/model. The worker's report is
// untrusted and never confers authority to install a plugin or publish a model.
type PriceSyncTaskPolicy struct {
	GrantRevision   int64  `json:"-"`
	Scope           string `gorm:"primaryKey;size:64" json:"scope"`
	UpstreamID      string `gorm:"size:128" json:"upstream_id"`
	AddressHash     string `gorm:"size:64" json:"-"`
	GroupName       string `gorm:"size:191" json:"group"`
	ModelName       string `gorm:"size:191;index" json:"model"`
	Plugin          string `gorm:"size:30" json:"plugin"`
	Branch          string `gorm:"size:128" json:"branch"`
	Protocol        string `gorm:"size:48" json:"protocol"`
	Version         string `gorm:"size:64" json:"plugin_version"`
	Digest          string `gorm:"size:64" json:"sha256"`
	Contract        string `gorm:"size:64" json:"contract"`
	Evidence        string `gorm:"size:128" json:"evidence"`
	Install         bool   `json:"install"`
	Bind            bool   `json:"bind"`
	Enabled         bool   `json:"enabled"`
	Revision        int64  `json:"revision"`
	LastExpr        string `gorm:"type:text" json:"-"`
	OriginalExpr    string `gorm:"type:text" json:"-"`
	BoundChannel    int    `json:"bound_channel"`
	VerifiedChannel int    `json:"-"`
	LeaseUntil      int64  `json:"-"`
	JobState        string `gorm:"size:48" json:"job_state"`
}

// RequiresReview blocks automatic publication and reactivation until reapproval.
func (p PriceSyncTaskPolicy) RequiresReview() bool {
	switch p.JobState {
	case "usage_unverified", "image_submit_404", "upstream_model_unavailable":
		return true
	}
	return false
}

func GetPriceSyncTaskPolicy(scope string) (PriceSyncTaskPolicy, error) {
	var p PriceSyncTaskPolicy
	err := DB.Where("scope = ?", scope).Limit(1).Find(&p).Error
	return p, err
}

// Insert only. A concurrent approval of any one scope rolls back the batch.
func CreatePriceSyncTaskPolicies(policies []PriceSyncTaskPolicy) error {
	return DB.Transaction(func(tx *gorm.DB) error {
		for _, p := range policies {
			if p.Scope == "" || p.Revision != 0 || p.Install || p.Bind || !p.Enabled {
				return ErrModelPricingConflict
			}
			p.Revision = 1
			if err := tx.Create(&p).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

func SavePriceSyncTaskPolicy(p PriceSyncTaskPolicy) error {
	if p.Revision == 0 {
		p.Revision = 1
		return DB.Create(&p).Error
	}
	previous := p.Revision
	p.Revision++
	p.JobState = ""
	p.LeaseUntil = 0
	result := DB.Model(&PriceSyncTaskPolicy{}).Where("scope = ? AND revision = ?", p.Scope, previous).Select("*").Updates(&p)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return ErrModelPricingConflict
	}
	return nil
}

func PriceSyncTaskProtected(names []string) (bool, error) {
	if len(names) == 0 {
		return false, nil
	}
	var n int64
	err := DB.Model(&PriceSyncTaskPolicy{}).Where("model_name IN ?", names).Count(&n).Error
	return n > 0, err
}

func ClaimPriceSyncInstall(p PriceSyncTaskPolicy) (bool, error) {
	now := time.Now().Unix()
	row := DB.Model(&PriceSyncTaskPolicy{}).Where("scope = ? AND revision = ? AND enabled = ? AND lease_until <= ?", p.Scope, p.Revision, true, now).
		Updates(map[string]any{"lease_until": now + 90, "job_state": "downloading"})
	return row.RowsAffected == 1, row.Error
}

func FinishPriceSyncInstall(p PriceSyncTaskPolicy, state string) error {
	retry := time.Now().Unix() + 300
	if state == "installed" {
		retry = 0
	}
	return DB.Model(&PriceSyncTaskPolicy{}).Where("scope = ? AND revision = ?", p.Scope, p.Revision).
		Updates(map[string]any{"job_state": state, "lease_until": retry}).Error
}

// Installation is insert-only. Never let the general upload upsert turn a
// previously disabled plugin back on or overwrite a concurrent manual upload.
func InsertPriceSyncPlugin(p PriceSyncTaskPolicy, plugin *TaskPlugin) error {
	err := DB.Transaction(func(tx *gorm.DB) error {
		if err := lockTaskGrant(tx, p, "install"); err != nil {
			return err
		}
		var policy PriceSyncTaskPolicy
		if err := lockForUpdate(tx).Where("scope = ? AND revision = ? AND enabled = ?", p.Scope, p.Revision, true).First(&policy).Error; err != nil {
			return err
		}
		var existing []TaskPlugin
		if err := lockForUpdate(tx).Omit("source", "icon").Where(&TaskPlugin{Key: p.Plugin}).Find(&existing).Error; err != nil {
			return err
		}
		if len(existing) > 0 || policy.Digest != plugin.SourceHash || policy.Plugin != plugin.Key || policy.Version != plugin.Version || !policy.Install {
			return ErrModelPricingConflict
		}
		plugin.Active = true
		plugin.Enabled = true
		plugin.CreatedAt = time.Now().Unix()
		return tx.Create(plugin).Error
	})
	if err == nil {
		BumpSyncTopic(SyncTopicPlugins)
	}
	return err
}

// Disable only the exact new row if the runtime rejected the installation.
func QuarantinePriceSyncPlugin(plugin *TaskPlugin) error {
	refs, pending, err := GetTaskPluginUsage(plugin.Key)
	if err != nil {
		return err
	}
	if pending > 0 || len(refs) > 0 {
		return ErrModelPricingConflict
	}
	row := DB.Model(&TaskPlugin{}).Where("id = ? AND source_hash = ? AND active = ? AND enabled = ?", plugin.Id, plugin.SourceHash, true, true).Update("enabled", false)
	if row.Error == nil && row.RowsAffected == 1 {
		BumpSyncTopic(SyncTopicPlugins)
	}
	return row.Error
}

func ApplyPriceSyncTaskPrice(p PriceSyncTaskPolicy, change ModelPricingChange, expr string) error {
	return updateModelPricing([]ModelPricingChange{change}, func(tx *gorm.DB) error {
		if err := lockTaskPrice(tx, p, change, expr); err != nil {
			return err
		}
		result := tx.Model(&PriceSyncTaskPolicy{}).Where("scope = ? AND revision = ? AND enabled = ?", p.Scope, p.Revision, true).
			Updates(map[string]any{"last_expr": expr, "revision": p.Revision + 1})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return ErrModelPricingConflict
		}
		return nil
	})
}

// Publish the binding and the model together. Preserve unrelated settings,
// including keys introduced by a newer gateway.
func PublishPriceSyncTask(p PriceSyncTaskPolicy, expected *Channel, version string, validate func(*Channel) error) error {
	lock := GetChannelPollingLock(expected.Id)
	lock.Lock()
	defer lock.Unlock()
	err := DB.Transaction(func(tx *gorm.DB) error {
		if err := lockTaskGrant(tx, p, "publish"); err != nil {
			return err
		}
		values, _, _, err := readModelPricingMaps(lockForUpdate(tx))
		if err != nil {
			return err
		}
		if ModelPricingVersion(modelPricingValues(values, p.ModelName)) != version {
			return ErrModelPricingConflict
		}
		var policy PriceSyncTaskPolicy
		if err := lockForUpdate(tx).Where("scope = ? AND revision = ? AND enabled = ?", p.Scope, p.Revision, true).First(&policy).Error; err != nil {
			return err
		}
		if policy.RequiresReview() || policy.Plugin != p.Plugin || policy.ModelName != p.ModelName ||
			(policy.VerifiedChannel != 0 && policy.VerifiedChannel != expected.Id) ||
			(policy.BoundChannel != 0 && policy.BoundChannel != expected.Id) {
			return ErrModelPricingConflict
		}
		var ch Channel
		if err := lockForUpdate(tx).Omit("key").First(&ch, expected.Id).Error; err != nil {
			return err
		}
		if ch.Type != constant.ChannelTypeNewAPI || ch.Type != expected.Type || ch.Group != expected.Group || ch.GetBaseURL() != expected.GetBaseURL() || ch.Models != expected.Models || ch.Status != expected.Status || ch.GetModelMapping() != expected.GetModelMapping() || !sameTaskSetting(ch.Setting, expected.Setting) {
			return ErrModelPricingConflict
		}
		updates := map[string]any{}
		approval := map[string]any{"verified_channel": ch.Id, "revision": policy.Revision + 1}
		if !ch.GetSetting().BindsTaskPlugin(p.Plugin) {
			if err := lockTaskGrant(tx, p, "bind"); err != nil {
				return err
			}
			if !policy.Bind || policy.BoundChannel != 0 || policy.VerifiedChannel != 0 {
				return errors.New("plugin binding not authorized")
			}
			fields := map[string]json.RawMessage{}
			if ch.Setting != nil && *ch.Setting != "" {
				if err := common.UnmarshalJsonStr(*ch.Setting, &fields); err != nil || fields == nil {
					return errors.New("invalid channel settings")
				}
			}
			keys, err := common.Marshal(append(ch.GetSetting().TaskExtendPluginKeys, p.Plugin))
			if err != nil {
				return err
			}
			fields["task_extend_plugin_keys"] = keys
			raw, err := common.Marshal(fields)
			if err != nil {
				return err
			}
			setting := string(raw)
			ch.Setting = &setting
			updates["setting"] = setting
			approval["bound_channel"] = ch.Id
		}
		if !slices.Contains(ch.GetModels(), p.ModelName) {
			if err := lockTaskGrant(tx, p, "list"); err != nil {
				return err
			}
			ch.Models = strings.Join(append(ch.GetModels(), p.ModelName), ",")
			updates["models"] = ch.Models
		}
		result := tx.Model(&policy).Where("revision = ?", policy.Revision).Updates(approval)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return ErrModelPricingConflict
		}
		if len(updates) == 0 {
			return nil
		}
		if err := validate(&ch); err != nil {
			return err
		}
		if err := tx.Model(&ch).Updates(updates).Error; err != nil {
			return err
		}
		return ch.UpdateAbilities(tx)
	})
	if err == nil {
		BumpSyncTopic(SyncTopicChannels)
		InitChannelCache()
		RefreshPricing()
	}
	return err
}

func sameTaskSetting(a, b *string) bool {
	return a == nil && b == nil || a != nil && b != nil && *a == *b
}
