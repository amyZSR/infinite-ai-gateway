package model

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestTaskGrantLifecycle(t *testing.T) {
	old := DB
	db, e := gorm.Open(sqlite.Open("file:grant_lifecycle?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, e)
	sql, e := db.DB()
	require.NoError(t, e)
	sql.SetMaxOpenConns(1)
	DB = db
	t.Cleanup(func() { DB = old; sql.Close() })
	exerciseGrantLifecycle(t)
}

func exerciseGrantLifecycle(t *testing.T) {
	require.NoError(t, DB.AutoMigrate(&PriceSyncTaskPolicy{}, &PriceSyncTaskGrant{}, &PriceSyncTaskDecision{}))
	now := time.Now().Unix()
	continuous := PriceSyncTaskGrant{Scope: "follow-only", Actor: 3, InitiallyBound: true, InitiallyListed: true, UntilRevoked: true, FollowRatio: true, Status: "active"}
	for _, edit := range []func(*PriceSyncTaskGrant){
		func(g *PriceSyncTaskGrant) { g.FirstSale = true }, func(g *PriceSyncTaskGrant) { g.Restore = true }, func(g *PriceSyncTaskGrant) { g.Install = true },
		func(g *PriceSyncTaskGrant) { g.Bind = true }, func(g *PriceSyncTaskGrant) { g.InitiallyListed = false }, func(g *PriceSyncTaskGrant) { g.InitiallyBound = false },
		func(g *PriceSyncTaskGrant) { g.UntilRevoked = false }, func(g *PriceSyncTaskGrant) { g.Expires = now + 3600 },
	} {
		bad := continuous
		edit(&bad)
		require.Error(t, SaveTaskGrant(bad, 0))
	}
	require.NoError(t, SaveTaskGrant(continuous, 0))
	stored, err := TaskGrant(continuous.Scope)
	require.NoError(t, err)
	require.True(t, stored.FollowRatio && stored.Active(now+365*86400))
	stored.Status = "revoked"
	require.NoError(t, SaveTaskGrant(stored, stored.Revision))
	stored, err = TaskGrant(continuous.Scope)
	require.NoError(t, err)
	require.False(t, stored.Active(now))
	g := PriceSyncTaskGrant{Scope: "demo-grant", Actor: 3, UpstreamID: "sample", ChannelID: 9, ModelName: "example", GroupName: "group", Plugin: "demo", Version: "1.0.0", Digest: "hash", Protocol: "openai_video", Contract: "contract", Pin: "pin", InitiallyListed: true, Status: "active", Expires: now + 3600}
	require.NoError(t, SaveTaskGrant(g, 0))
	require.Error(t, SaveTaskGrant(g, 0))
	g, e := TaskGrant(g.Scope)
	require.NoError(t, e)
	require.EqualValues(t, 1, g.Revision)
	g.Decision = "no_evidence"
	g.CheckedAt = now - 3
	require.NoError(t, DecideTaskGrant(g, nil))
	p, e := GetPriceSyncTaskPolicy(g.Scope)
	require.NoError(t, e)
	require.Empty(t, p.Scope)
	g.CheckedAt = now
	g.Decision = "approved"
	g.EvidenceID = "receipt"
	g.ApprovedPrice = TaskPriceHash("current")
	g.ApprovedVersion = "version"
	g.ApprovedRoute = "route"
	g.ApprovedConfig = "config"
	p = PriceSyncTaskPolicy{Scope: g.Scope, UpstreamID: g.UpstreamID, GroupName: g.GroupName, ModelName: g.ModelName, Enabled: true, Evidence: g.EvidenceID, Plugin: g.Plugin, Protocol: g.Protocol, Version: g.Version, Digest: g.Digest, Contract: g.Contract, VerifiedChannel: g.ChannelID}
	var ok atomic.Int32
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			copy := p
			if DecideTaskGrant(g, &copy) == nil {
				ok.Add(1)
			}
		}()
	}
	wg.Wait()
	require.EqualValues(t, 1, ok.Load())
	require.NoError(t, DB.AutoMigrate(&PriceSyncTaskPolicy{}, &PriceSyncTaskGrant{}, &PriceSyncTaskDecision{}))
	p, e = GetPriceSyncTaskPolicy(g.Scope)
	require.NoError(t, e)
	require.Equal(t, g.Revision, p.GrantRevision)
	require.True(t, p.Enabled)
	change := ModelPricingChange{ModelName: p.ModelName, ExpectedVersion: "version", Pricing: PricingValues{billing_setting.PluginBillingExprOption: map[string]any{p.Plugin: "current"}}}
	require.NoError(t, lockTaskPrice(DB, p, change, "current"))
	require.ErrorIs(t, lockTaskPrice(DB, p, change, "obsolete"), ErrModelPricingConflict)
	change.ExpectedVersion = "older"
	require.ErrorIs(t, lockTaskPrice(DB, p, change, "current"), ErrModelPricingConflict)
	change.ExpectedVersion = "version"
	change.Pricing[billing_setting.PluginBillingExprOption] = map[string]any{p.Plugin: "obsolete"}
	require.ErrorIs(t, lockTaskPrice(DB, p, change, "current"), ErrModelPricingConflict)
	// A delayed rejection must not cancel a newer decision.
	older := g
	older.CheckedAt--
	require.NoError(t, InvalidateTaskGrantDecision(older, "no_evidence"))
	require.NoError(t, lockTaskGrant(DB, p, "price"))
	for _, action := range []string{"install", "bind", "list"} {
		require.Error(t, lockTaskGrant(DB, p, action))
	}
	expired := g
	expired.Expires = now
	require.False(t, expired.Active(now))
	before := p
	pause := g
	pause.Status = "paused"
	require.NoError(t, SaveTaskGrant(pause, g.Revision))
	require.Error(t, lockTaskGrant(DB, before, "price"))
	g.CheckedAt++
	require.Error(t, DecideTaskGrant(g, &before))
	p, e = GetPriceSyncTaskPolicy(g.Scope)
	require.NoError(t, e)
	require.False(t, p.Enabled)
	require.NoError(t, SaveTaskGrant(g, 2))
	g, e = TaskGrant(g.Scope)
	require.NoError(t, e)
	g.CheckedAt = now + 1
	g.Decision = "approved"
	g.ApprovedPrice = "price"
	g.ApprovedVersion = "version"
	g.ApprovedConfig = "config"
	g.ApprovedRoute = "route"
	p.Enabled = true
	require.Error(t, DecideTaskGrant(g, &p), "an approval cannot use a policy read before reauthorization")
	p, e = GetPriceSyncTaskPolicy(g.Scope)
	require.NoError(t, e)
	p.Enabled = true
	require.NoError(t, DecideTaskGrant(g, &p))
	require.Error(t, lockTaskGrant(DB, before, "price"))
	require.NoError(t, lockTaskGrant(DB, p, "price"))
	g.Status = "revoked"
	require.NoError(t, SaveTaskGrant(g, g.Revision))
	require.Error(t, lockTaskGrant(DB, p, "price"))
	var events int64
	require.NoError(t, DB.Model(&PriceSyncTaskDecision{}).Where("scope = ?", g.Scope).Count(&events).Error)
	require.EqualValues(t, 7, events)
	manual := PriceSyncTaskPolicy{Scope: "manual-grant", Enabled: true}
	require.NoError(t, SavePriceSyncTaskPolicy(manual))
	g.Scope = manual.Scope
	g.Status = "active"
	require.Error(t, SaveTaskGrant(g, 0))
}
