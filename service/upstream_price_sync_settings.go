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
	Expected         []operation_setting.UpstreamPriceSyncUpstream `json:"expected"`
	Upstreams        []operation_setting.UpstreamPriceSyncUpstream `json:"upstreams"`
	Tokens           map[string]string                             `json:"upstream_tokens"`
	ExpectedChannels *[]operation_setting.UpstreamPriceSyncChannel `json:"expected_channels"`
	Channels         *[]operation_setting.UpstreamPriceSyncChannel `json:"channels"`
	DefaultMarkup    *float64                                      `json:"default_markup"`
	MaxRatio         *float64                                      `json:"max_ratio"`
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
	before := current
	if update.Channels != nil && samePriceSyncUpstreams(current, update.Upstreams) {
		// A retry may report the pre-save state after a response was lost.
		before = update.Expected
	}
	for _, upstream := range before {
		if _, retained := newURLs[upstream.ID]; !retained {
			removedIDs[upstream.ID] = true
			removedURLs[upstream.BaseURL] = true
		}
	}

	options := map[string]string{key: string(value)}
	if update.DefaultMarkup != nil {
		options[operation_setting.UpstreamPriceSyncDefaultMarkupOptionKey] = strconv.FormatFloat(*update.DefaultMarkup, 'g', -1, 64)
	}
	if update.MaxRatio != nil {
		options[operation_setting.UpstreamPriceSyncMaxRatioOptionKey] = strconv.FormatFloat(*update.MaxRatio, 'g', -1, 64)
	}
	if len(removedIDs) > 0 || update.Channels != nil {
		currentChannels := operation_setting.UpstreamPriceSyncChannels()
		channels := slices.Clone(currentChannels)
		if update.Channels != nil {
			channels = slices.Clone(*update.Channels)
		}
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
		if update.Channels != nil && (update.ExpectedChannels == nil ||
			(!slices.Equal(currentChannels, *update.ExpectedChannels) && !slices.Equal(currentChannels, channels))) {
			return PriceSyncCredentialsStatus{}, ErrPriceSyncUpstreamsChanged
		}
		channelValue, err := common.Marshal(channels)
		if err != nil {
			return PriceSyncCredentialsStatus{}, err
		}
		if update.Channels != nil {
			if err := ValidatePriceSyncBindings(update.Upstreams, string(channelValue)); err != nil {
				return PriceSyncCredentialsStatus{}, err
			}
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

// ValidatePriceSyncBindings checks the channel's actual downstream group
// and address, including legacy address-based bindings.
func ValidatePriceSyncBindings(upstreams []operation_setting.UpstreamPriceSyncUpstream, value string) error {
	if err := operation_setting.ValidateUpstreamPriceSyncOption(operation_setting.UpstreamPriceSyncChannelsOptionKey, value); err != nil {
		return err
	}
	var bindings []operation_setting.UpstreamPriceSyncChannel
	if err := common.UnmarshalJsonStr(value, &bindings); err != nil || len(bindings) == 0 {
		return err
	}
	ids := make([]int, 0, len(bindings))
	for _, binding := range bindings {
		ids = append(ids, binding.ChannelID)
	}
	var channels []model.Channel
	if err := model.DB.Select("id", "base_url", "group").Find(&channels, ids).Error; err != nil {
		return err
	}
	channelsByID := make(map[int]model.Channel, len(channels))
	for _, channel := range channels {
		channelsByID[channel.Id] = channel
	}
	addressesByID := make(map[string]string, len(upstreams))
	for _, upstream := range upstreams {
		addressesByID[upstream.ID] = upstream.BaseURL
	}
	type upstreamGroup struct{ address, group string }
	sources := make(map[upstreamGroup]bool, len(bindings))
	targets := make(map[string]bool, len(bindings))
	for _, binding := range bindings {
		channel := channelsByID[binding.ChannelID]
		groups := channel.GetGroups()
		params := map[string]any{"id": binding.ChannelID}
		if len(groups) != 1 || groups[0] == "" {
			return common.NewMessage("Channel {{id}} must belong to exactly one downstream group", params)
		}
		if channel.BaseURL == nil {
			return common.NewMessage("Channel {{id}} must use the address of its upstream", params)
		}
		address := strings.TrimRight(strings.TrimSpace(*channel.BaseURL), "/")
		if address == "" || (binding.UpstreamID != "" && addressesByID[binding.UpstreamID] != address) {
			return common.NewMessage("Channel {{id}} must use the address of its upstream", params)
		}
		source := upstreamGroup{address, binding.UpstreamGroup}
		if sources[source] || targets[groups[0]] {
			return common.NewMessage("Each upstream group and downstream group can have only one synced channel")
		}
		sources[source], targets[groups[0]] = true, true
	}
	return nil
}

func samePriceSyncUpstreams(a, b []operation_setting.UpstreamPriceSyncUpstream) bool {
	return slices.EqualFunc(a, b, func(first, second operation_setting.UpstreamPriceSyncUpstream) bool {
		if !slices.Equal(first.ExcludedGroups, second.ExcludedGroups) {
			return false
		}
		first.ExcludedGroups, second.ExcludedGroups = nil, nil
		if first.AutoChannel != nil && second.AutoChannel != nil {
			if !maps.Equal(first.AutoChannel.GroupTypes, second.AutoChannel.GroupTypes) {
				return false
			}
			firstTemplate, secondTemplate := *first.AutoChannel, *second.AutoChannel
			firstTemplate.GroupTypes, secondTemplate.GroupTypes = nil, nil
			first.AutoChannel, second.AutoChannel = &firstTemplate, &secondTemplate
		}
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
