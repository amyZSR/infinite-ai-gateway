package service

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
)

// Confirm against the saved origin, independent of the worker's report.
// An account losing visibility while the price list still has the group is
// inconclusive. Do not fall back to anonymous data on authentication errors.
func ConfirmMissingPriceSyncGroup(ctx context.Context, source operation_setting.UpstreamPriceSyncUpstream, group string, accountRequired bool) bool {
	return confirmMissingPriceSyncGroup(ctx, source, group, accountRequired, readPriceSyncURL)
}

func confirmMissingPriceSyncGroup(ctx context.Context, source operation_setting.UpstreamPriceSyncUpstream, group string, accountRequired bool, read func(context.Context, string, int64, http.Header) ([]byte, error)) bool {
	if group == "" {
		return false
	}
	catalog, account, ok := readPriceSyncCatalog(ctx, source, accountRequired, read)
	return ok && priceSyncGroupAbsent(group, catalog, account)
}

type priceSyncReader func(context.Context, string, int64, http.Header) ([]byte, error)

// Use only the saved origin and its bound credentials. Never fall back to a
// public catalog when the account lookup fails.
func readPriceSyncCatalog(ctx context.Context, source operation_setting.UpstreamPriceSyncUpstream, accountRequired bool, read priceSyncReader) ([]byte, []byte, bool) {
	if !source.Enabled || !operation_setting.ValidUpstreamPriceSyncBaseURL(source.BaseURL) || PriceSyncCredentialsDir() == "" {
		return nil, nil, false
	}
	priceSyncCredentialsMu.Lock()
	credentials, err := readPriceSyncCredentials(PriceSyncCredentialsDir())
	priceSyncCredentialsMu.Unlock()
	if err != nil || credentials.Token == "" {
		return nil, nil, false
	}
	entry, saved := credentials.UpstreamTokens[source.ID]
	if !saved && (accountRequired || source.UserID > 0) {
		return nil, nil, false
	}
	if saved && (entry.BaseURL != source.BaseURL || strings.TrimSpace(entry.Token) == "") {
		return nil, nil, false
	}
	headers := make(http.Header)
	headers.Set("Accept", "application/json")
	headers.Set("User-Agent", "price-sync")
	if saved {
		headers.Set("Authorization", "Bearer "+entry.Token)
		if source.UserID > 0 {
			headers.Set("New-Api-User", strconv.Itoa(source.UserID))
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	catalog, err := read(ctx, source.BaseURL+"/api/pricing", 16<<20, headers)
	if err != nil {
		return nil, nil, false
	}
	var account []byte
	if saved {
		account, err = read(ctx, source.BaseURL+"/api/user/self/groups", 2<<20, headers)
		if err != nil || len(account) == 0 {
			return nil, nil, false
		}
	}
	return catalog, account, true
}

func priceSyncGroupAbsent(group string, catalog, account []byte) bool {
	var prices struct {
		Success bool                `json:"success"`
		Ratios  map[string]*float64 `json:"group_ratio"`
		Usable  json.RawMessage     `json:"usable_group"`
		Data    []struct {
			Model  string   `json:"model_name"`
			Groups []string `json:"enable_groups"`
		} `json:"data"`
	}
	if common.Unmarshal(catalog, &prices) != nil || !prices.Success || prices.Ratios == nil || prices.Data == nil {
		return false
	}
	if prices.Usable != nil {
		var usable map[string]json.RawMessage
		if common.Unmarshal(prices.Usable, &usable) != nil || usable == nil || usable[group] != nil {
			return false
		}
	}
	for key, ratio := range prices.Ratios {
		if key == group || strings.TrimSpace(key) == "" || ratio == nil || *ratio < 0 {
			return false
		}
	}
	for _, item := range prices.Data {
		if strings.TrimSpace(item.Model) == "" || len(item.Groups) == 0 {
			return false
		}
		for _, name := range item.Groups {
			if name == group || (name != "all" && prices.Ratios[name] == nil) {
				return false
			}
		}
	}
	if account != nil {
		var groups struct {
			Success bool                       `json:"success"`
			Data    map[string]json.RawMessage `json:"data"`
		}
		if common.Unmarshal(account, &groups) != nil || !groups.Success || groups.Data == nil {
			return false
		}
		for name, raw := range groups.Data {
			if name == group || strings.TrimSpace(name) == "" {
				return false
			}
			// GetUserGroups publishes a synthetic entry with ratio "auto".
			if name == "auto" {
				continue
			}
			var info struct {
				Ratio *float64 `json:"ratio"`
			}
			if common.Unmarshal(raw, &info) != nil || info.Ratio == nil || *info.Ratio < 0 {
				return false
			}
		}
	}
	return true
}
