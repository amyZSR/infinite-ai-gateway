package operation_setting

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"math"
	"net"
	"net/mail"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/config"
)

const (
	UpstreamPriceSyncEnabledOptionKey         = "upstream_price_sync.enabled"
	UpstreamPriceSyncLockedOptionKey          = "upstream_price_sync.locked"
	UpstreamPriceSyncPollSecondsOptionKey     = "upstream_price_sync.poll_seconds"
	UpstreamPriceSyncUpstreamSecondsOptionKey = "upstream_price_sync.upstream_seconds"
	UpstreamPriceSyncFullSecondsOptionKey     = "upstream_price_sync.full_seconds"
	UpstreamPriceSyncDefaultMarkupOptionKey   = "upstream_price_sync.default_markup"
	UpstreamPriceSyncMinMarginOptionKey       = "upstream_price_sync.min_margin"
	UpstreamPriceSyncMaxDropRatioOptionKey    = "upstream_price_sync.max_drop_ratio"
	UpstreamPriceSyncMaxRemovalRatioOptionKey = "upstream_price_sync.max_removal_ratio"
	UpstreamPriceSyncSyncMetadataOptionKey    = "upstream_price_sync.sync_metadata"
	UpstreamPriceSyncUpstreamsOptionKey       = "upstream_price_sync.upstreams"
	UpstreamPriceSyncAutoChannelOptionKey     = "upstream_price_sync.auto_channel"
	UpstreamPriceSyncNotifyOptionKey          = "upstream_price_sync.notify"
	UpstreamPriceSyncChannelsOptionKey        = "upstream_price_sync.channels"
	UpstreamPriceSyncCommandOptionKey         = "upstream_price_sync.command"
	UpstreamPriceSyncReportOptionKey          = "upstream_price_sync.report"

	// UpstreamPriceSyncOptionPrefix starts every key of these settings.
	UpstreamPriceSyncOptionPrefix         = "upstream_price_sync."
	UpstreamPriceSyncConfigRevisionKey    = "PriceSyncConfigRevision"
	UpstreamPriceSyncConfigRevisionHeader = "X-Price-Sync-Config-Revision"
)

// UpstreamPriceSyncConfigWrites serializes console configuration edits with
// the worker's conditional writes in the gateway process.
var UpstreamPriceSyncConfigWrites sync.Mutex

func IsUpstreamPriceSyncConfigOption(key string) bool {
	return strings.HasPrefix(key, UpstreamPriceSyncOptionPrefix) &&
		key != UpstreamPriceSyncReportOptionKey && key != UpstreamPriceSyncCommandOptionKey
}

// UpstreamPriceSyncConfigRevision hashes the settings that a worker plans
// against. The caller holds OptionMapRWMutex so it can return the revision and
// settings from the same snapshot.
func UpstreamPriceSyncConfigRevision() string {
	hash := hmac.New(sha256.New, []byte(common.SessionSecret))
	for _, key := range slices.Sorted(maps.Keys(common.OptionMap)) {
		if IsUpstreamPriceSyncConfigOption(key) {
			hash.Write([]byte(key))
			hash.Write([]byte{0})
			hash.Write([]byte(common.OptionMap[key]))
			hash.Write([]byte{0})
		}
	}
	return hex.EncodeToString(hash.Sum(nil))
}

// UpstreamPriceSyncMaxMarkup bounds the markup, so a mistyped one such as 13
// for 1.3 is refused instead of charging users ten times the price.
const UpstreamPriceSyncMaxMarkup = 10

// UpstreamPriceSyncMaxMinMargin bounds the minimum margin: 10 is 1000%.
const UpstreamPriceSyncMaxMinMargin = 10

// upstreamPriceSyncMaxReportBytes keeps the report small enough to send with
// every settings page.
const upstreamPriceSyncMaxReportBytes = 512 * 1024

// The service's intervals, in seconds: how often it polls the revision, reads
// the upstreams, and reads everything here even when nothing seems to change.
var (
	upstreamPriceSyncPollRange     = [2]int{5, 10 * 60}
	upstreamPriceSyncUpstreamRange = [2]int{60, 24 * 60 * 60}
	upstreamPriceSyncFullRange     = [2]int{10 * 60, 7 * 24 * 60 * 60}
)

// UpstreamPriceSyncNotifyTypes are the kinds of email the service can send.
var UpstreamPriceSyncNotifyTypes = []string{"prices", "models", "channels", "relay_keys", "locks", "alerts"}

// upstreamPriceSyncMaxDigestMinutes is the longest the service gathers
// changes before mailing them: one day.
const upstreamPriceSyncMaxDigestMinutes = 24 * 60

var upstreamPriceSyncActions = []string{"check", "apply", "confirm_removals", "acknowledge_alerts", "accept_drop", "test_notify"}

var upstreamPriceSyncIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)

// UpstreamPriceSyncSetting configures the price sync service of the deploy
// kit. The service keeps the group ratio, the model prices and the model list
// of each listed channel in step with the upstream New API instance the
// channel resells, creates channels for the upstream groups it can resell,
// and writes through the admin API. The server stores and checks these
// settings; it syncs nothing itself. Credentials are not settings: the
// console hands them to the service in a file (see
// service/upstream_price_sync_credentials.go).
type UpstreamPriceSyncSetting struct {
	// Enabled lets the service make changes. Turned off, it still checks and
	// reports what it would change.
	Enabled bool `json:"enabled"`
	// Locked stops the automatic changes: the service still reads the
	// upstreams and reports what it would change, and Apply now still writes.
	Locked          bool    `json:"locked"`
	PollSeconds     int     `json:"poll_seconds"`
	UpstreamSeconds int     `json:"upstream_seconds"`
	FullSeconds     int     `json:"full_seconds"`
	DefaultMarkup   float64 `json:"default_markup"`
	// MinMargin is the smallest markup above the upstream cost that can be
	// saved: every markup must be at least 1 + MinMargin.
	MinMargin float64 `json:"min_margin"`
	// MaxDropRatio pauses an upstream whose group or model count drops by
	// more than this share between two reads; 0 turns the check off.
	MaxDropRatio float64 `json:"max_drop_ratio"`
	// MaxRemovalRatio pauses a channel that would lose more than this share of
	// its models in one round; 0 turns the check off.
	MaxRemovalRatio float64                      `json:"max_removal_ratio"`
	SyncMetadata    bool                         `json:"sync_metadata"`
	Upstreams       []UpstreamPriceSyncUpstream  `json:"upstreams"`
	AutoChannel     UpstreamPriceSyncAutoChannel `json:"auto_channel"`
	Notify          UpstreamPriceSyncNotify      `json:"notify"`
	Channels        []UpstreamPriceSyncChannel   `json:"channels"`
	// Command is the console's latest request to the service, as JSON.
	Command string `json:"command"`
	// Report is the service's latest report, as JSON.
	Report string `json:"report"`
}

// UpstreamPriceSyncUpstream is a New API instance whose groups are resold.
// Its access token is a credential, kept out of the settings.
type UpstreamPriceSyncUpstream struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	BaseURL string `json:"base_url"`
	Enabled bool   `json:"enabled"`
	// UserID is sent as New-Api-User for instances whose access tokens need
	// it; 0 sends nothing.
	UserID int `json:"user_id,omitempty"`
	// AutoCreate creates a channel for each upstream group that can be resold
	// and has none yet.
	AutoCreate     bool     `json:"auto_create"`
	ExcludedGroups []string `json:"excluded_groups"`
	// GroupPrefix starts the names of the groups made for this upstream, so
	// two upstreams with a group of the same name do not share one here.
	GroupPrefix string `json:"group_prefix,omitempty"`
}

// UpstreamPriceSyncAutoChannel is the template of the channels the service
// creates.
type UpstreamPriceSyncAutoChannel struct {
	Type     int   `json:"type"`
	Priority int64 `json:"priority"`
	Weight   int   `json:"weight"`
	// GroupTypes overrides Type for some upstream groups.
	GroupTypes map[string]int `json:"group_types"`
	// RelayKeyDailyUSD is how much each relay key the service creates may
	// spend upstream per day; the service sets the key's quota back to it
	// every day. 0 leaves the keys unlimited.
	RelayKeyDailyUSD float64 `json:"relay_key_daily_usd"`
	TokenPrefix      string  `json:"token_prefix"`
}

// UpstreamPriceSyncNotify configures the service's emails. The recipients
// and the sending key are credentials, kept out of the settings.
type UpstreamPriceSyncNotify struct {
	Enabled bool     `json:"enabled"`
	Types   []string `json:"types"`
	// DigestMinutes gathers changes into one email at most this often; 0
	// mails them after each round. Alerts are mailed right away.
	DigestMinutes int    `json:"digest_minutes"`
	From          string `json:"from"`
}

// UpstreamPriceSyncChannel is a channel whose key is a token of one group of
// the upstream instance. The channel's own group is the group whose ratio the
// service sets.
type UpstreamPriceSyncChannel struct {
	ChannelID int `json:"channel_id"`
	// UpstreamID names the upstream; empty finds it by the channel's API
	// address, as for channels listed before upstreams were.
	UpstreamID    string `json:"upstream_id,omitempty"`
	UpstreamGroup string `json:"upstream_group"`
	// Markup multiplies the upstream group ratio into the channel group's
	// ratio; 0 uses the default markup. It is at least 1 + the minimum
	// margin, so no price drops below the upstream cost.
	Markup float64 `json:"markup"`
	// MaxRatio is the group ratio above which the service alerts; 0 means no
	// limit. The ratio still follows the upstream past it.
	MaxRatio float64 `json:"max_ratio"`
	// AutoApply applies the channel's changes without a request from the
	// console. Turned off, the channel is locked.
	AutoApply bool `json:"auto_apply"`
	// AutoCreated marks the channels the service created.
	AutoCreated bool `json:"auto_created,omitempty"`
}

// UpstreamPriceSyncCommand is a request from the console. The service runs
// each id once.
type UpstreamPriceSyncCommand struct {
	ID          string `json:"id"`
	Action      string `json:"action"`
	ChannelIDs  []int  `json:"channel_ids,omitempty"`
	RemovalID   string `json:"removal_id,omitempty"`
	UpstreamID  string `json:"upstream_id,omitempty"`
	RequestedAt int64  `json:"requested_at,omitempty"`
}

var upstreamPriceSyncSetting = UpstreamPriceSyncSetting{
	PollSeconds:     15,
	UpstreamSeconds: 5 * 60,
	FullSeconds:     60 * 60,
	DefaultMarkup:   1.3,
	MinMargin:       0.05,
	MaxDropRatio:    0.5,
	MaxRemovalRatio: 0.5,
	SyncMetadata:    true,
	Upstreams:       []UpstreamPriceSyncUpstream{},
	AutoChannel: UpstreamPriceSyncAutoChannel{
		Type:             60,
		GroupTypes:       map[string]int{},
		RelayKeyDailyUSD: 50,
		TokenPrefix:      "price-sync-",
	},
	Notify: UpstreamPriceSyncNotify{
		Types:         slices.Clone(UpstreamPriceSyncNotifyTypes),
		DigestMinutes: 60,
	},
	Channels: []UpstreamPriceSyncChannel{},
}

func init() {
	config.GlobalConfig.Register("upstream_price_sync", &upstreamPriceSyncSetting)
}

// upstreamPriceSyncFloat reads a stored number of these settings, or the
// default when it is missing or unreadable.
func upstreamPriceSyncFloat(key string, fallback float64) float64 {
	common.OptionMapRWMutex.RLock()
	value, ok := common.OptionMap[key]
	common.OptionMapRWMutex.RUnlock()
	if !ok {
		return fallback
	}
	parsed, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
	if err != nil || math.IsNaN(parsed) || math.IsInf(parsed, 0) {
		return fallback
	}
	return parsed
}

// UpstreamPriceSyncChannels returns the stored sync bindings.
func UpstreamPriceSyncChannels() []UpstreamPriceSyncChannel {
	common.OptionMapRWMutex.RLock()
	value := common.OptionMap[UpstreamPriceSyncChannelsOptionKey]
	common.OptionMapRWMutex.RUnlock()
	var channels []UpstreamPriceSyncChannel
	if value == "" || common.UnmarshalJsonStr(value, &channels) != nil {
		return nil
	}
	return channels
}

// marginAllows reports whether a markup keeps at least the minimum margin
// over the upstream cost. The tolerance absorbs float noise such as 1 + 0.05.
func marginAllows(markup, minMargin float64) bool {
	return markup >= 1+minMargin-1e-9
}

func parseIntInRange(value string, bounds [2]int) (int, bool) {
	parsed, err := strconv.Atoi(strings.TrimSpace(value))
	return parsed, err == nil && parsed >= bounds[0] && parsed <= bounds[1]
}

// validGroupName accepts an upstream or channel group name: 1 to 64
// characters, no leading or trailing spaces, no commas (channels list their
// groups with commas).
func validGroupName(name string) bool {
	return name != "" && strings.TrimSpace(name) == name && utf8.RuneCountInString(name) <= 64 && !strings.Contains(name, ",")
}

// ValidUpstreamPriceSyncBaseURL accepts an https address with a host, no
// query, fragment or credentials, and no trailing slash. The service sends
// the upstream's access token there, so plain http is accepted only for a
// host on this server's own network: a name without dots (a compose
// service) or a loopback or private address.
func ValidUpstreamPriceSyncBaseURL(raw string) bool {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" ||
		strings.HasSuffix(raw, "/") || strings.TrimSpace(raw) != raw || len(raw) > 256 {
		return false
	}
	if parsed.Scheme == "https" {
		return true
	}
	host := parsed.Hostname()
	ip := net.ParseIP(host)
	return parsed.Scheme == "http" && ((ip != nil && (ip.IsLoopback() || ip.IsPrivate())) || (ip == nil && !strings.Contains(host, ".")))
}

// UpstreamPriceSyncUpstreams returns the stored upstreams.
func UpstreamPriceSyncUpstreams() []UpstreamPriceSyncUpstream {
	common.OptionMapRWMutex.RLock()
	value := common.OptionMap[UpstreamPriceSyncUpstreamsOptionKey]
	common.OptionMapRWMutex.RUnlock()
	var upstreams []UpstreamPriceSyncUpstream
	if value == "" || common.UnmarshalJsonStr(value, &upstreams) != nil {
		return nil
	}
	return upstreams
}

// ValidUpstreamPriceSyncID accepts an upstream id: lowercase letters, digits
// and dashes, up to 32 characters.
func ValidUpstreamPriceSyncID(id string) bool {
	return upstreamPriceSyncIDPattern.MatchString(id)
}

func validateUpstreamPriceSyncUpstreams(value string) error {
	var upstreams []UpstreamPriceSyncUpstream
	if err := common.UnmarshalJsonStr(value, &upstreams); err != nil || upstreams == nil {
		return common.NewMessage("The upstreams must be a JSON list")
	}
	ids := make(map[string]bool, len(upstreams))
	addresses := make(map[string]bool, len(upstreams))
	for _, upstream := range upstreams {
		params := map[string]any{"name": upstream.Name}
		if !ValidUpstreamPriceSyncID(upstream.ID) || ids[upstream.ID] {
			return common.NewMessage("Each upstream needs its own ID of lowercase letters, digits and dashes")
		}
		ids[upstream.ID] = true
		name := strings.TrimSpace(upstream.Name)
		if name == "" || name != upstream.Name || utf8.RuneCountInString(name) > 64 {
			return common.NewMessage("Each upstream needs a name of up to 64 characters without leading or trailing spaces")
		}
		if !ValidUpstreamPriceSyncBaseURL(upstream.BaseURL) {
			return common.NewMessage("The address of upstream {{name}} must be an https address without a trailing slash", params)
		}
		if addresses[upstream.BaseURL] {
			return common.NewMessage("Upstream {{name}} has the address of another upstream", params)
		}
		addresses[upstream.BaseURL] = true
		if upstream.UserID < 0 {
			return common.NewMessage("The user ID of upstream {{name}} must be 0 or more", params)
		}
		if upstream.GroupPrefix != "" && (!validGroupName(upstream.GroupPrefix) || utf8.RuneCountInString(upstream.GroupPrefix) > 32) {
			return common.NewMessage("The group prefix of upstream {{name}} must be up to 32 characters without spaces at either end or commas", params)
		}
		seen := make(map[string]bool, len(upstream.ExcludedGroups))
		for _, group := range upstream.ExcludedGroups {
			if !validGroupName(group) || seen[group] {
				return common.NewMessage("The excluded groups of upstream {{name}} must be distinct group names", params)
			}
			seen[group] = true
		}
	}
	return nil
}

func validateUpstreamPriceSyncAutoChannel(value string) error {
	var template UpstreamPriceSyncAutoChannel
	if err := common.UnmarshalJsonStr(value, &template); err != nil {
		return common.NewMessage("Invalid template for new channels")
	}
	if template.Type <= 0 {
		return common.NewMessage("Choose the channel type of new channels")
	}
	if template.Weight < 0 || template.Weight > 10000 {
		return common.NewMessage("The weight of new channels must be from 0 to 10000")
	}
	for group, channelType := range template.GroupTypes {
		if !validGroupName(group) || channelType <= 0 {
			return common.NewMessage("Each channel type by group needs a group name and a channel type")
		}
	}
	if !(template.RelayKeyDailyUSD >= 0) || math.IsInf(template.RelayKeyDailyUSD, 0) || template.RelayKeyDailyUSD > 1_000_000 {
		return common.NewMessage("The daily limit of each relay key must be from 0 to 1000000 USD")
	}
	prefix := template.TokenPrefix
	if prefix == "" || utf8.RuneCountInString(prefix) > 20 || strings.TrimSpace(prefix) != prefix || strings.ContainsFunc(prefix, unicode.IsControl) {
		return common.NewMessage("The relay key name prefix must be 1 to 20 characters without spaces at either end")
	}
	return nil
}

func validateUpstreamPriceSyncNotify(value string) error {
	var notify UpstreamPriceSyncNotify
	if err := common.UnmarshalJsonStr(value, &notify); err != nil {
		return common.NewMessage("Invalid email notification settings")
	}
	seen := make(map[string]bool, len(notify.Types))
	for _, kind := range notify.Types {
		if !slices.Contains(UpstreamPriceSyncNotifyTypes, kind) || seen[kind] {
			return common.NewMessage("Invalid email notification settings")
		}
		seen[kind] = true
	}
	if notify.DigestMinutes < 0 || notify.DigestMinutes > upstreamPriceSyncMaxDigestMinutes {
		return common.NewMessage("The digest interval must be from 0 to 1440 minutes")
	}
	if notify.From != "" {
		if _, err := mail.ParseAddress(notify.From); err != nil || len(notify.From) > 256 {
			return common.NewMessage("The sender must be an email address, optionally with a name")
		}
	}
	return nil
}

// validateUpstreamPriceSyncChannels checks the synced channels against the
// stored minimum margin.
func validateUpstreamPriceSyncChannels(value string) error {
	var channels []UpstreamPriceSyncChannel
	if err := common.UnmarshalJsonStr(value, &channels); err != nil || channels == nil {
		return common.NewMessage("The synced channels must be a JSON list")
	}
	minMargin := upstreamPriceSyncFloat(UpstreamPriceSyncMinMarginOptionKey, upstreamPriceSyncSetting.MinMargin)
	seen := make(map[int]bool, len(channels))
	for _, channel := range channels {
		if channel.ChannelID <= 0 || seen[channel.ChannelID] {
			return common.NewMessage("Each synced channel needs its own channel ID")
		}
		seen[channel.ChannelID] = true
		params := map[string]any{"id": channel.ChannelID, "min": formatMarkup(1 + minMargin)}
		if !validGroupName(channel.UpstreamGroup) {
			return common.NewMessage("Channel {{id}} needs an upstream group name of up to 64 characters without leading or trailing spaces", params)
		}
		if channel.UpstreamID != "" && !ValidUpstreamPriceSyncID(channel.UpstreamID) {
			return common.NewMessage("Channel {{id}} names an invalid upstream", params)
		}
		// The markup check also refuses NaN. 0 uses the default markup.
		if channel.Markup != 0 && !(channel.Markup >= 1 && channel.Markup <= UpstreamPriceSyncMaxMarkup) {
			return common.NewMessage("The markup of channel {{id}} must be from 1 to 10", params)
		}
		if channel.Markup != 0 && !marginAllows(channel.Markup, minMargin) {
			return common.NewMessage("The markup of channel {{id}} must be at least {{min}} to keep the minimum margin", params)
		}
		if !(channel.MaxRatio >= 0) || math.IsInf(channel.MaxRatio, 0) {
			return common.NewMessage("The ratio limit of channel {{id}} must be 0 or more", params)
		}
	}
	return nil
}

func formatMarkup(value float64) string {
	return strconv.FormatFloat(math.Round(value*1e6)/1e6, 'f', -1, 64)
}

// validateUpstreamPriceSyncMinMargin refuses a minimum margin that the
// default markup or a synced channel's markup would not keep, naming them.
func validateUpstreamPriceSyncMinMargin(value string) error {
	minMargin, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
	if err != nil || !(minMargin >= 0 && minMargin <= UpstreamPriceSyncMaxMinMargin) {
		return common.NewMessage("The minimum margin must be from 0 to 10")
	}
	params := map[string]any{"min": formatMarkup(1 + minMargin)}
	if !marginAllows(upstreamPriceSyncFloat(UpstreamPriceSyncDefaultMarkupOptionKey, upstreamPriceSyncSetting.DefaultMarkup), minMargin) {
		return common.NewMessage("Raise the default markup to at least {{min}} first", params)
	}
	var below []string
	for _, channel := range UpstreamPriceSyncChannels() {
		if channel.Markup != 0 && !marginAllows(channel.Markup, minMargin) {
			below = append(below, fmt.Sprintf("#%d", channel.ChannelID))
		}
	}
	if len(below) > 0 {
		params["channels"] = strings.Join(below, ", ")
		return common.NewMessage("Raise the markup of channels {{channels}} to at least {{min}} first", params)
	}
	return nil
}

// ValidateUpstreamPriceSyncOption checks a change to the price sync settings.
func ValidateUpstreamPriceSyncOption(key, value string) error {
	switch key {
	case UpstreamPriceSyncEnabledOptionKey, UpstreamPriceSyncLockedOptionKey, UpstreamPriceSyncSyncMetadataOptionKey:
		if _, err := strconv.ParseBool(value); err != nil {
			return common.NewMessage("Invalid price sync setting")
		}
	case UpstreamPriceSyncPollSecondsOptionKey:
		if _, ok := parseIntInRange(value, upstreamPriceSyncPollRange); !ok {
			return common.NewMessage("The revision poll interval must be a whole number from 5 to 600 seconds")
		}
	case UpstreamPriceSyncUpstreamSecondsOptionKey:
		if _, ok := parseIntInRange(value, upstreamPriceSyncUpstreamRange); !ok {
			return common.NewMessage("The upstream read interval must be a whole number from 60 to 86400 seconds")
		}
	case UpstreamPriceSyncFullSecondsOptionKey:
		if _, ok := parseIntInRange(value, upstreamPriceSyncFullRange); !ok {
			return common.NewMessage("The full check interval must be a whole number from 600 to 604800 seconds")
		}
	case UpstreamPriceSyncDefaultMarkupOptionKey:
		markup, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
		if err != nil || !(markup >= 1 && markup <= UpstreamPriceSyncMaxMarkup) {
			return common.NewMessage("The default markup must be from 1 to 10")
		}
		minMargin := upstreamPriceSyncFloat(UpstreamPriceSyncMinMarginOptionKey, upstreamPriceSyncSetting.MinMargin)
		if !marginAllows(markup, minMargin) {
			return common.NewMessage("The default markup must be at least {{min}} to keep the minimum margin", map[string]any{"min": formatMarkup(1 + minMargin)})
		}
	case UpstreamPriceSyncMinMarginOptionKey:
		return validateUpstreamPriceSyncMinMargin(value)
	case UpstreamPriceSyncMaxDropRatioOptionKey, UpstreamPriceSyncMaxRemovalRatioOptionKey:
		ratio, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
		if err != nil || !(ratio >= 0 && ratio <= 1) {
			return common.NewMessage("The share must be from 0 to 1")
		}
	case UpstreamPriceSyncUpstreamsOptionKey:
		return validateUpstreamPriceSyncUpstreams(value)
	case UpstreamPriceSyncAutoChannelOptionKey:
		return validateUpstreamPriceSyncAutoChannel(value)
	case UpstreamPriceSyncNotifyOptionKey:
		return validateUpstreamPriceSyncNotify(value)
	case UpstreamPriceSyncChannelsOptionKey:
		return validateUpstreamPriceSyncChannels(value)
	case UpstreamPriceSyncCommandOptionKey:
		if value == "" {
			return nil
		}
		var command UpstreamPriceSyncCommand
		if err := common.UnmarshalJsonStr(value, &command); err != nil ||
			command.ID == "" || len(command.ID) > 64 || !slices.Contains(upstreamPriceSyncActions, command.Action) ||
			(command.Action == "confirm_removals" && command.RemovalID == "") ||
			(command.Action == "accept_drop" && !ValidUpstreamPriceSyncID(command.UpstreamID)) ||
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

// ValidUpstreamPriceSyncEmail accepts a bare email address for the service's
// recipients.
func ValidUpstreamPriceSyncEmail(address string) bool {
	parsed, err := mail.ParseAddress(address)
	return err == nil && parsed.Address == address && parsed.Name == "" && len(address) <= 254
}
