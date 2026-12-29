package model

import (
	"crypto/sha256"
	"fmt"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/billing_setting"

	"gorm.io/gorm"
)

// One explicit grant per upstream/group/model. The revision is also the
// cancellation token for work that has already left the database.
type PriceSyncTaskGrant struct {
	UntilRevoked    bool   `json:"until_revoked"`
	FollowRatio     bool   `json:"follow_ratio"`
	InitiallyListed bool   `json:"initially_listed"`
	InitiallyBound  bool   `json:"initially_bound"`
	Source          string `gorm:"size:16" json:"source"`
	ApprovedRoute   string `gorm:"size:64" json:"-"`

	Scope           string `gorm:"primaryKey;size:64" json:"scope"`
	Revision        int64  `json:"revision"`
	Actor           int    `json:"actor"`
	UpstreamID      string `gorm:"size:128" json:"upstream_id"`
	GroupName       string `gorm:"size:191" json:"group"`
	ChannelID       int    `json:"channel_id"`
	ModelName       string `gorm:"size:191" json:"model"`
	Pin             string `gorm:"size:64" json:"-"`
	Plugin          string `gorm:"size:30" json:"plugin"`
	Version         string `gorm:"size:64" json:"plugin_version"`
	Digest          string `gorm:"size:64" json:"sha256"`
	Protocol        string `gorm:"size:48" json:"protocol"`
	Branch          string `gorm:"size:128" json:"branch"`
	Contract        string `gorm:"size:64" json:"-"`
	BaseExpr        string `gorm:"type:text" json:"-"`
	BaseVersion     string `gorm:"size:64" json:"-"`
	MaxChange       int    `json:"max_change"`
	Install         bool   `json:"install"`
	Bind            bool   `json:"bind"`
	FirstSale       bool   `json:"first_sale"`
	Restore         bool   `json:"restore"`
	Expires         int64  `json:"expires"`
	Status          string `gorm:"size:16;index" json:"status"`
	Decision        string `gorm:"size:48" json:"decision"`
	EvidenceID      string `gorm:"size:64" json:"evidence_id,omitempty"`
	CheckedAt       int64  `json:"checked_at"`
	ApprovedPrice   string `gorm:"size:64" json:"-"`
	ApprovedVersion string `gorm:"size:64" json:"-"`
	ApprovedConfig  string `gorm:"size:64" json:"-"`
}

type PriceSyncTaskDecision struct {
	ID          int64  `gorm:"primaryKey" json:"id"`
	Scope       string `gorm:"size:64;index" json:"scope"`
	Revision    int64  `json:"revision"`
	Actor       int    `json:"actor"`
	At          int64  `json:"at"`
	Result      string `gorm:"size:48" json:"result"`
	EvidenceID  string `gorm:"size:64" json:"evidence_id,omitempty"`
	Fingerprint string `gorm:"size:64" json:"-"`
}

func (g PriceSyncTaskGrant) Active(now int64) bool {
	return g.Status == "active" && g.ValidTerm(now) && g.Revision > 0
}

// A perpetual or ratio-following grant is price-only on an existing route.
// A zero expiry on its own never extends a legacy grant.
func (g PriceSyncTaskGrant) ValidTerm(now int64) bool {
	if (g.UntilRevoked || g.FollowRatio) && (!g.InitiallyListed || !g.InitiallyBound || g.Install || g.Bind || g.Restore || g.FirstSale) {
		return false
	}
	return g.UntilRevoked && g.Expires == 0 || !g.UntilRevoked && g.Expires > now
}

func (g PriceSyncTaskGrant) record(tx *gorm.DB, result string) error {
	return tx.Create(&PriceSyncTaskDecision{Scope: g.Scope, Revision: g.Revision, Actor: g.Actor, At: time.Now().Unix(), Result: result, EvidenceID: g.EvidenceID, Fingerprint: g.Pin}).Error
}

func TaskGrant(scope string) (PriceSyncTaskGrant, error) {
	var g PriceSyncTaskGrant
	err := DB.Where("scope = ?", scope).Limit(1).Find(&g).Error
	return g, err
}

// A paused grant must be explicitly simulated and authorized again.
// Never take ownership of an existing manual policy.
func SaveTaskGrant(g PriceSyncTaskGrant, previous int64) error {
	return DB.Transaction(func(tx *gorm.DB) error {
		var old PriceSyncTaskGrant
		if err := lockForUpdate(tx).Where("scope = ?", g.Scope).Limit(1).Find(&old).Error; err != nil {
			return err
		}
		if old.Revision != previous || g.Scope == "" || g.Actor <= 0 {
			return ErrModelPricingConflict
		}
		var p PriceSyncTaskPolicy
		if err := lockForUpdate(tx).Where("scope = ?", g.Scope).Limit(1).Find(&p).Error; err != nil {
			return err
		}
		if g.Status == "active" {
			if !g.ValidTerm(time.Now().Unix()) {
				return ErrModelPricingConflict
			}
			if p.Scope != "" && (p.GrantRevision == 0 || p.RequiresReview() || p.Plugin != g.Plugin || p.Digest != g.Digest || p.Contract != g.Contract || p.Protocol != g.Protocol || p.Version != g.Version || p.Branch != g.Branch) {
				return ErrModelPricingConflict
			}
		} else {
			if old.Scope == "" || old.Status == "revoked" || (g.Status != "paused" && g.Status != "revoked") {
				return ErrModelPricingConflict
			}
			status, actor := g.Status, g.Actor
			g = old
			g.Status, g.Actor = status, actor
		}
		g.Revision = previous + 1
		g.ApprovedPrice, g.ApprovedConfig, g.ApprovedVersion, g.ApprovedRoute = "", "", "", ""
		g.CheckedAt = 0
		g.Decision = g.Status
		if previous == 0 {
			if err := tx.Create(&g).Error; err != nil {
				return err
			}
		} else {
			update := tx.Model(&PriceSyncTaskGrant{}).Where("scope = ? AND revision = ?", g.Scope, previous).Select("*").Updates(&g)
			if update.Error != nil {
				return update.Error
			}
			if update.RowsAffected != 1 {
				return ErrModelPricingConflict
			}
		}
		if p.GrantRevision > 0 {
			if err := tx.Model(&p).Updates(map[string]any{"enabled": false, "revision": p.Revision + 1, "lease_until": 0}).Error; err != nil {
				return err
			}
		}
		return g.record(tx, g.Status)
	})
}

// Persist a decision and its derived policy atomically. The worker never
// supplies a policy, scope, price, or evidence to this operation.
func DecideTaskGrant(g PriceSyncTaskGrant, p *PriceSyncTaskPolicy) error {
	return DB.Transaction(func(tx *gorm.DB) error {
		var old PriceSyncTaskGrant
		if err := lockForUpdate(tx).Where("scope = ? AND revision = ?", g.Scope, g.Revision).First(&old).Error; err != nil {
			return err
		}
		if old.Status != "active" || old.CheckedAt >= g.CheckedAt || old.Pin != g.Pin {
			return ErrModelPricingConflict
		}
		if p != nil {
			if !old.Active(time.Now().Unix()) || g.ApprovedPrice == "" || g.ApprovedConfig == "" || g.ApprovedVersion == "" || g.ApprovedRoute == "" || p.Scope != g.Scope || g.EvidenceID == "" || g.Decision != "approved" || !p.Enabled || p.Evidence != g.EvidenceID || p.ModelName != g.ModelName || p.GroupName != g.GroupName || p.UpstreamID != g.UpstreamID || p.Branch != g.Branch || p.Version != g.Version || p.Protocol != g.Protocol || p.Plugin != g.Plugin || p.Digest != g.Digest || p.Contract != g.Contract || p.Bind != g.Bind || p.Install != g.Install {
				return ErrModelPricingConflict
			}
			var saved PriceSyncTaskPolicy
			if err := lockForUpdate(tx).Where("scope = ?", p.Scope).Limit(1).Find(&saved).Error; err != nil {
				return err
			}
			if saved.Revision != p.Revision || saved.Scope != "" && (saved.GrantRevision == 0 || saved.RequiresReview() || saved.GrantRevision == g.Revision && !saved.Enabled) {
				return ErrModelPricingConflict
			}
			p.GrantRevision = g.Revision
			if saved.Scope == "" {
				p.Revision = 1
				if err := tx.Create(p).Error; err != nil {
					return err
				}
			} else if saved.GrantRevision != g.Revision || saved.Evidence != g.EvidenceID {
				p.Revision++
				if err := tx.Select("*").Updates(p).Error; err != nil {
					return err
				}
			}
		} else {
			g.ApprovedPrice, g.ApprovedConfig, g.ApprovedVersion, g.ApprovedRoute = "", "", "", ""
		}
		result := tx.Model(&PriceSyncTaskGrant{}).Where("scope = ? AND revision = ? AND checked_at = ?", old.Scope, old.Revision, old.CheckedAt).
			Updates(map[string]any{"checked_at": g.CheckedAt, "evidence_id": g.EvidenceID, "decision": g.Decision, "approved_route": g.ApprovedRoute, "approved_price": g.ApprovedPrice, "approved_version": g.ApprovedVersion, "approved_config": g.ApprovedConfig})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return ErrModelPricingConflict
		}
		return g.record(tx, g.Decision)
	})
}

// A failed live check invalidates only the decision it observed. A newer
// grant, decision or cancellation always wins, including on another node.
func InvalidateTaskGrantDecision(g PriceSyncTaskGrant, reason string) error {
	if reason == "" || reason == "approved" || g.Decision != "approved" {
		return ErrModelPricingConflict
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		result := tx.Model(&PriceSyncTaskGrant{}).Where("scope = ? AND revision = ? AND status = ? AND checked_at = ? AND decision = ? AND approved_price = ? AND evidence_id = ?", g.Scope, g.Revision, "active", g.CheckedAt, "approved", g.ApprovedPrice, g.EvidenceID).
			Updates(map[string]any{"decision": reason, "approved_price": "", "approved_config": "", "approved_route": "", "approved_version": "", "evidence_id": ""})
		if result.Error != nil || result.RowsAffected != 1 {
			return result.Error
		}
		g.EvidenceID = ""
		return g.record(tx, reason)
	})
}

// Final gate inside the same transaction as the write. A cancellation
// invalidates a pending download as well as a price or channel write.
func lockTaskGrant(tx *gorm.DB, p PriceSyncTaskPolicy, action string) error {
	return readLockedTaskGrant(tx, p, action, &PriceSyncTaskGrant{})
}

// TaskPriceHash is shared by planning and the final transaction.
func TaskPriceHash(expr string) string {
	data, _ := common.Marshal(expr)
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

// A newer approval may reuse the same receipt and policy revision.
func lockTaskPrice(tx *gorm.DB, p PriceSyncTaskPolicy, change ModelPricingChange, expr string) error {
	if p.GrantRevision == 0 {
		return nil
	}
	var g PriceSyncTaskGrant
	if err := readLockedTaskGrant(tx, p, "price", &g); err != nil {
		return err
	}
	overrides, _ := change.Pricing[billing_setting.PluginBillingExprOption].(map[string]any)
	price, _ := overrides[p.Plugin].(string)
	if expr == "" || price != expr || change.ModelName != p.ModelName || g.ModelName != p.ModelName ||
		g.ApprovedPrice != TaskPriceHash(expr) || g.ApprovedVersion == "" || g.ApprovedVersion != change.ExpectedVersion {
		return ErrModelPricingConflict
	}
	return nil
}

func readLockedTaskGrant(tx *gorm.DB, p PriceSyncTaskPolicy, action string, g *PriceSyncTaskGrant) error {
	if p.GrantRevision == 0 {
		return nil
	}
	if err := lockForUpdate(tx).Where("scope = ? AND revision = ?", p.Scope, p.GrantRevision).First(g).Error; err != nil {
		return err
	}
	now := time.Now().Unix()
	if !g.Active(now) || g.Decision != "approved" || g.EvidenceID != p.Evidence || g.CheckedAt > now+60 || now-g.CheckedAt > 3600 || g.ChannelID <= 0 || g.ApprovedPrice == "" || g.ApprovedRoute == "" ||
		g.Plugin != p.Plugin || g.Version != p.Version || g.Protocol != p.Protocol || g.Digest != p.Digest || g.Contract != p.Contract || g.Branch != p.Branch ||
		action == "install" && !g.Install || action == "bind" && !g.Bind || action == "list" && (g.InitiallyListed || g.FirstSale == g.Restore || p.VerifiedChannel != 0) {
		return ErrModelPricingConflict
	}
	return nil
}
