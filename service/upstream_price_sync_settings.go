package service

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"maps"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"gorm.io/gorm"
)

const priceSyncLegacyUpstreamsMigrated = "upstream_price_sync.legacy_upstreams_migrated"

var ErrPriceSyncUpstreamsChanged = errors.New("price sync upstreams changed")

type PriceSyncUpstreamsUpdate struct {
	Expected  []operation_setting.UpstreamPriceSyncUpstream `json:"expected"`
	Upstreams []operation_setting.UpstreamPriceSyncUpstream `json:"upstreams"`
	Tokens    map[string]string                             `json:"upstream_tokens"`
}

// UpdatePriceSyncUpstreams keeps removed upstreams from being rediscovered
// through legacy address-only channel entries. Tokens remain bound to the
// saved URL even if a settings or file update fails partway through.
func UpdatePriceSyncUpstreams(update PriceSyncUpstreamsUpdate) (PriceSyncCredentialsStatus, error) {
	value, err := common.Marshal(update.Upstreams)
	if err != nil {
		return PriceSyncCredentialsStatus{}, err
	}
	key := operation_setting.UpstreamPriceSyncUpstreamsOptionKey
	if err := operation_setting.ValidateUpstreamPriceSyncOption(key, string(value)); err != nil {
		return PriceSyncCredentialsStatus{}, err
	}
	if err := ValidatePriceSyncCredentialsUpdate(PriceSyncCredentialsUpdate{UpstreamTokens: update.Tokens}); err != nil {
		return PriceSyncCredentialsStatus{}, common.NewMessage("Tokens must be 8 to 512 characters without spaces")
	}
	operation_setting.UpstreamPriceSyncConfigWrites.Lock()
	defer operation_setting.UpstreamPriceSyncConfigWrites.Unlock()
	priceSyncCredentialsMu.Lock()
	defer priceSyncCredentialsMu.Unlock()

	current := operation_setting.UpstreamPriceSyncUpstreams()
	if !samePriceSyncUpstreams(current, update.Expected) && !samePriceSyncUpstreams(current, update.Upstreams) {
		return PriceSyncCredentialsStatus{}, ErrPriceSyncUpstreamsChanged
	}
	newURLs := make(map[string]string, len(update.Upstreams))
	for _, upstream := range update.Upstreams {
		newURLs[upstream.ID] = upstream.BaseURL
	}
	removedIDs := make(map[string]bool)
	removedURLs := make(map[string]bool)
	for _, upstream := range current {
		if _, retained := newURLs[upstream.ID]; !retained {
			removedIDs[upstream.ID] = true
			removedURLs[upstream.BaseURL] = true
		}
	}

	options := map[string]string{key: string(value)}
	if len(removedIDs) > 0 {
		channels := operation_setting.UpstreamPriceSyncChannels()
		addresses, err := legacyPriceSyncChannelAddresses(channels)
		if err != nil {
			return PriceSyncCredentialsStatus{}, err
		}
		channels = slices.DeleteFunc(channels, func(channel operation_setting.UpstreamPriceSyncChannel) bool {
			return removedIDs[channel.UpstreamID] || (channel.UpstreamID == "" && removedURLs[addresses[channel.ChannelID]])
		})
		if channels == nil {
			channels = []operation_setting.UpstreamPriceSyncChannel{}
		}
		channelValue, err := common.Marshal(channels)
		if err != nil {
			return PriceSyncCredentialsStatus{}, err
		}
		options[operation_setting.UpstreamPriceSyncChannelsOptionKey] = string(channelValue)
	}
	dir := PriceSyncCredentialsDir()
	if dir == "" {
		if len(update.Tokens) != 0 {
			return PriceSyncCredentialsStatus{}, ErrPriceSyncCredentialsUnavailable
		}
		if err := model.UpdateOptionsBulk(options); err != nil {
			return PriceSyncCredentialsStatus{}, err
		}
		return GetPriceSyncCredentialsStatus()
	}

	oldCredentials, err := readPriceSyncCredentials(dir)
	if err != nil {
		return PriceSyncCredentialsStatus{}, err
	}
	credentials := oldCredentials
	credentials.UpstreamTokens = maps.Clone(oldCredentials.UpstreamTokens)
	if credentials.UpstreamTokens == nil {
		credentials.UpstreamTokens = make(map[string]PriceSyncUpstreamCredential)
	}
	for id, token := range update.Tokens {
		url, exists := newURLs[id]
		if !exists {
			return PriceSyncCredentialsStatus{}, ErrPriceSyncUpstreamUnsaved
		}
		if token == "" {
			delete(credentials.UpstreamTokens, id)
		} else {
			credentials.UpstreamTokens[id] = PriceSyncUpstreamCredential{Token: token, BaseURL: url}
		}
	}
	if len(update.Tokens) != 0 {
		if err := writePriceSyncCredentials(dir, credentials); err != nil {
			return PriceSyncCredentialsStatus{}, err
		}
	}
	if err := model.UpdateOptionsBulk(options); err != nil {
		if len(update.Tokens) != 0 {
			err = errors.Join(err, writePriceSyncCredentials(dir, oldCredentials))
		}
		return PriceSyncCredentialsStatus{}, err
	}
	// Write the settings first so deleting a credential cannot briefly send an
	// anonymous request to an upstream that is being removed.
	needsCleanup := false
	for id := range credentials.UpstreamTokens {
		if _, listed := newURLs[id]; !listed {
			delete(credentials.UpstreamTokens, id)
			needsCleanup = true
		}
	}
	if needsCleanup {
		if err := writePriceSyncCredentials(dir, credentials); err != nil {
			return PriceSyncCredentialsStatus{}, err
		}
	}
	return priceSyncStatus(credentials), nil
}

func samePriceSyncUpstreams(a, b []operation_setting.UpstreamPriceSyncUpstream) bool {
	return slices.EqualFunc(a, b, func(first, second operation_setting.UpstreamPriceSyncUpstream) bool {
		if !slices.Equal(first.ExcludedGroups, second.ExcludedGroups) {
			return false
		}
		first.ExcludedGroups, second.ExcludedGroups = nil, nil
		return reflect.DeepEqual(first, second)
	})
}

func legacyPriceSyncChannelAddresses(channels []operation_setting.UpstreamPriceSyncChannel) (map[int]string, error) {
	var ids []int
	for _, channel := range channels {
		if channel.UpstreamID == "" {
			ids = append(ids, channel.ChannelID)
		}
	}
	addresses := make(map[int]string, len(ids))
	if len(ids) == 0 {
		return addresses, nil
	}
	var stored []model.Channel
	if err := model.DB.Select("id", "base_url").Where("id IN ?", ids).Find(&stored).Error; err != nil {
		return nil, err
	}
	for _, channel := range stored {
		if channel.BaseURL != nil {
			addresses[channel.Id] = strings.TrimRight(strings.TrimSpace(*channel.BaseURL), "/")
		}
	}
	return addresses, nil
}

// MigratePriceSyncUpstreams registers the addresses of channels already
// enrolled in price sync. It reuses saved upstreams and leaves automatic
// creation off for newly registered addresses.
func MigratePriceSyncUpstreams() error {
	dir := PriceSyncCredentialsDir()
	if dir == "" {
		return nil
	}
	operation_setting.UpstreamPriceSyncConfigWrites.Lock()
	defer operation_setting.UpstreamPriceSyncConfigWrites.Unlock()

	var marker model.Option
	if err := model.DB.Take(&marker, model.Option{Key: priceSyncLegacyUpstreamsMigrated}).Error; err == nil {
		return nil
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}

	channels := operation_setting.UpstreamPriceSyncChannels()
	addresses, err := legacyPriceSyncChannelAddresses(channels)
	if err != nil {
		return err
	}
	upstreams := operation_setting.UpstreamPriceSyncUpstreams()
	idByAddress := make(map[string]string, len(upstreams))
	reservedIDs := make(map[string]bool, len(upstreams))
	for _, upstream := range upstreams {
		idByAddress[upstream.BaseURL] = upstream.ID
		reservedIDs[upstream.ID] = true
	}

	var toRegister []string
	for _, address := range addresses {
		if idByAddress[address] == "" && operation_setting.ValidUpstreamPriceSyncBaseURL(address) {
			toRegister = append(toRegister, address)
		}
	}
	slices.Sort(toRegister)
	toRegister = slices.Compact(toRegister)

	if len(toRegister) > 0 {
		credentials, err := readPriceSyncCredentials(dir)
		if err != nil {
			return err
		}
		tokenIDsByAddress := make(map[string][]string)
		for id, token := range credentials.UpstreamTokens {
			if !reservedIDs[id] && operation_setting.ValidUpstreamPriceSyncID(id) && validPriceSyncSecret(token.Token) {
				tokenIDsByAddress[token.BaseURL] = append(tokenIDsByAddress[token.BaseURL], id)
			}
			reservedIDs[id] = true
		}
		for _, address := range toRegister {
			parsed, err := url.Parse(address)
			if err != nil || parsed.Hostname() == "" {
				continue
			}
			host := []rune(parsed.Hostname())
			name := string(host[:min(len(host), 64)])
			var id string
			if matches := tokenIDsByAddress[address]; len(matches) == 1 {
				id = matches[0]
			} else {
				// Deterministic across retries. Also avoid IDs of tokens bound
				// to a different address, even if those IDs are unlisted.
				for attempt := 0; ; attempt++ {
					sum := sha256.Sum256([]byte(address + "\x00" + strconv.Itoa(attempt)))
					id = "legacy-" + hex.EncodeToString(sum[:10])
					if !reservedIDs[id] {
						break
					}
				}
			}
			reservedIDs[id] = true
			idByAddress[address] = id
			upstreams = append(upstreams, operation_setting.UpstreamPriceSyncUpstream{
				ID: id, Name: name, BaseURL: address, Enabled: true, ExcludedGroups: []string{},
			})
		}
	}
	changed := false
	for i := range channels {
		if id := idByAddress[addresses[channels[i].ChannelID]]; id != "" {
			channels[i].UpstreamID = id
			changed = true
		}
	}
	if !changed {
		return model.UpdateOption(priceSyncLegacyUpstreamsMigrated, "true")
	}
	upstreamValue, err := common.Marshal(upstreams)
	if err != nil {
		return err
	}
	channelValue, err := common.Marshal(channels)
	if err != nil {
		return err
	}
	return model.UpdateOptionsBulk(map[string]string{
		operation_setting.UpstreamPriceSyncUpstreamsOptionKey: string(upstreamValue),
		operation_setting.UpstreamPriceSyncChannelsOptionKey:  string(channelValue),
		priceSyncLegacyUpstreamsMigrated:                      "true",
	})
}
