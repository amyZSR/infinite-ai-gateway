package operation_setting

import (
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/config"
)

const (
	UpstreamPriceSyncEnabledOptionKey  = "upstream_price_sync.enabled"
	UpstreamPriceSyncChannelsOptionKey = "upstream_price_sync.channels"
	UpstreamPriceSyncCommandOptionKey  = "upstream_price_sync.command"
	UpstreamPriceSyncReportOptionKey   = "upstream_price_sync.report"
)

// UpstreamPriceSyncMaxMarkup bounds the markup, so a mistyped one such as 13
// for 1.3 is refused instead of charging users ten times the price.
const UpstreamPriceSyncMaxMarkup = 10

// upstreamPriceSyncMaxReportBytes keeps the report small enough to send with
// every settings page.
const upstreamPriceSyncMaxReportBytes = 512 * 1024

var upstreamPriceSyncActions = []string{"check", "apply", "confirm_removals", "acknowledge_alerts"}

// UpstreamPriceSyncSetting configures the price sync service of the deploy
// kit. The service keeps the group ratio, the model prices and the model list
// of each listed channel in step with the upstream New API instance the
// channel resells, and writes through the admin API. The server stores and
// checks these settings; it syncs nothing itself.
type UpstreamPriceSyncSetting struct {
	// Enabled lets the service make changes. Turned off, it still checks and
	// reports what it would change.
	Enabled  bool                       `json:"enabled"`
	Channels []UpstreamPriceSyncChannel `json:"channels"`
	// Command is the console's latest request to the service, as JSON.
	Command string `json:"command"`
	// Report is the service's latest report, as JSON.
	Report string `json:"report"`
}

// UpstreamPriceSyncChannel is a channel whose key is a token of one group of
// the upstream instance. The channel's own group is the group whose ratio the
// service sets.
type UpstreamPriceSyncChannel struct {
	ChannelID     int    `json:"channel_id"`
	UpstreamGroup string `json:"upstream_group"`
	// Markup multiplies the upstream group ratio into the channel group's
	// ratio. It is at least 1, so no price drops below the upstream cost.
	Markup float64 `json:"markup"`
	// MaxRatio is the group ratio above which the service alerts; 0 means no
	// limit. The ratio still follows the upstream past it.
	MaxRatio float64 `json:"max_ratio"`
	// AutoApply applies the channel's changes without a request from the
	// console.
	AutoApply bool `json:"auto_apply"`
}

// UpstreamPriceSyncCommand is a request from the console. The service runs
// each id once.
type UpstreamPriceSyncCommand struct {
	ID          string `json:"id"`
	Action      string `json:"action"`
	ChannelIDs  []int  `json:"channel_ids,omitempty"`
	RemovalID   string `json:"removal_id,omitempty"`
	RequestedAt int64  `json:"requested_at,omitempty"`
}

var upstreamPriceSyncSetting = UpstreamPriceSyncSetting{Channels: []UpstreamPriceSyncChannel{}}

func init() {
	config.GlobalConfig.Register("upstream_price_sync", &upstreamPriceSyncSetting)
}

// ValidateUpstreamPriceSyncOption checks a change to the price sync settings.
func ValidateUpstreamPriceSyncOption(key, value string) error {
	switch key {
	case UpstreamPriceSyncEnabledOptionKey:
		if _, err := strconv.ParseBool(value); err != nil {
			return common.NewMessage("Invalid price sync setting")
		}
	case UpstreamPriceSyncChannelsOptionKey:
		var channels []UpstreamPriceSyncChannel
		if err := common.UnmarshalJsonStr(value, &channels); err != nil || channels == nil {
			return common.NewMessage("The synced channels must be a JSON list")
		}
		seen := make(map[int]bool, len(channels))
		for _, channel := range channels {
			if channel.ChannelID <= 0 || seen[channel.ChannelID] {
				return common.NewMessage("Each synced channel needs its own channel ID")
			}
			seen[channel.ChannelID] = true
			params := map[string]any{"id": channel.ChannelID}
			group := strings.TrimSpace(channel.UpstreamGroup)
			if group == "" || group != channel.UpstreamGroup || utf8.RuneCountInString(group) > 64 {
				return common.NewMessage("Channel {{id}} needs an upstream group name of up to 64 characters without leading or trailing spaces", params)
			}
			// The markup check also refuses NaN.
			if !(channel.Markup >= 1 && channel.Markup <= UpstreamPriceSyncMaxMarkup) {
				return common.NewMessage("The markup of channel {{id}} must be from 1 to 10", params)
			}
			if !(channel.MaxRatio >= 0) || math.IsInf(channel.MaxRatio, 0) {
				return common.NewMessage("The ratio limit of channel {{id}} must be 0 or more", params)
			}
		}
	case UpstreamPriceSyncCommandOptionKey:
		if value == "" {
			return nil
		}
		var command UpstreamPriceSyncCommand
		if err := common.UnmarshalJsonStr(value, &command); err != nil ||
			command.ID == "" || len(command.ID) > 64 || !slices.Contains(upstreamPriceSyncActions, command.Action) ||
			(command.Action == "confirm_removals" && command.RemovalID == "") ||
			slices.ContainsFunc(command.ChannelIDs, func(id int) bool { return id <= 0 }) {
			return common.NewMessage("Invalid price sync request")
		}
	case UpstreamPriceSyncReportOptionKey:
		if value == "" {
			return nil
		}
		var report map[string]any
		if len(value) > upstreamPriceSyncMaxReportBytes || common.UnmarshalJsonStr(value, &report) != nil || report == nil {
			return common.NewMessage("The price sync report must be a JSON object of at most 512 KB")
		}
	}
	return nil
}
