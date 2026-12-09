package controller

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
)

func init() {
	// Registered here rather than in audit.go's table, which stays as upstream
	// has it.
	auditContentTemplates["price_sync.credentials_update"] = "Updated the price sync credentials"
}

// GetUpstreamPriceSyncRevision answers the poll of the price sync service
// (deploy kit). The service polls without a credential, so polling adds no
// access token audit rows, and reads the settings with its token only when
// the revision changes. The revision changes with the service's settings and
// requests, the group ratios and the model prices, not with the report the
// service writes. It is keyed with the session secret, so it tells nothing
// but that something changed.
func GetUpstreamPriceSyncRevision(c *gin.Context) {
	mac := hmac.New(sha256.New, []byte(common.SessionSecret))
	common.OptionMapRWMutex.RLock()
	keys := []string{
		"GroupRatio", "group_ratio_setting.group_ratio",
		"GroupGroupRatio", "group_ratio_setting.group_group_ratio",
	}
	for _, key := range slices.Sorted(maps.Keys(common.OptionMap)) {
		if (strings.HasPrefix(key, operation_setting.UpstreamPriceSyncOptionPrefix) && key != operation_setting.UpstreamPriceSyncReportOptionKey) ||
			model.IsModelPricingOption(key) {
			keys = append(keys, key)
		}
	}
	for _, key := range keys {
		mac.Write([]byte(key))
		mac.Write([]byte{0})
		mac.Write([]byte(common.OptionMap[key]))
		mac.Write([]byte{0})
	}
	common.OptionMapRWMutex.RUnlock()
	common.ApiSuccess(c, gin.H{"revision": hex.EncodeToString(mac.Sum(nil)[:16])})
}

// GetUpstreamPriceSyncCredentials tells the console which credentials the
// price sync service has, by their last characters.
func GetUpstreamPriceSyncCredentials(c *gin.Context) {
	status, err := service.GetPriceSyncCredentialsStatus()
	if err != nil {
		common.SysError(common.LogText("failed to read the price sync credentials: %v", err))
		common.ApiErrorT(c, "The price sync credentials cannot be read on the server")
		return
	}
	common.ApiSuccess(c, status)
}

func writePriceSyncCredentialsError(c *gin.Context, err error) {
	if errors.Is(err, service.ErrPriceSyncCredentialsUnavailable) {
		common.ApiErrorT(c, "This server has no directory for the price sync credentials (PRICE_SYNC_CREDENTIALS_DIR)")
		return
	}
	common.SysError(common.LogText("failed to save the price sync credentials: %v", err))
	common.ApiErrorT(c, "The price sync credentials cannot be saved on the server")
}

// UpdateUpstreamPriceSyncCredentials saves the upstream tokens, the sending
// key and the recipients for the service. The audit records which changed,
// never their values.
func UpdateUpstreamPriceSyncCredentials(c *gin.Context) {
	var update service.PriceSyncCredentialsUpdate
	if err := common.DecodeJson(c.Request.Body, &update); err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid request body."))
		return
	}
	if err := service.ValidatePriceSyncCredentialsUpdate(update); err != nil {
		common.ApiErrorT(c, "Tokens and keys must be 8 to 512 characters without spaces, and up to 20 valid email addresses can receive notices")
		return
	}
	status, changes, err := service.UpdatePriceSyncCredentials(update)
	if errors.Is(err, service.ErrPriceSyncUpstreamUnsaved) {
		common.ApiErrorT(c, "Save the upstream before entering its token")
		return
	}
	if err != nil {
		writePriceSyncCredentialsError(c, err)
		return
	}
	recordManageAudit(c, "price_sync.credentials_update", changes)
	common.ApiSuccess(c, status)
}

// GenerateUpstreamPriceSyncToken replaces the service's access token: a new
// internal-only token with the service's fixed grant and a 30-day life,
// handed to the service in the credentials file and never shown. The
// security proof has a scope of its own, which serves no other token, and
// covers revoking the token replaced.
func GenerateUpstreamPriceSyncToken(c *gin.Context) {
	identity, ok := requireBrowserSession(c)
	if !ok {
		return
	}
	if service.PriceSyncCredentialsDir() == "" {
		writePriceSyncCredentialsError(c, service.ErrPriceSyncCredentialsUnavailable)
		return
	}
	scopes, err := service.NormalizeAccessTokenScopes(identity.UserID, c.GetInt("role"), service.PriceSyncTokenScopes)
	if err != nil {
		writeAccessTokenError(c, http.StatusBadRequest, "ACCESS_TOKEN_SCOPE_FORBIDDEN", "You cannot grant one or more of these permissions.")
		return
	}
	if middleware.RequireSecurityProof(c, service.VerificationOperation{Scope: service.VerificationScopePriceSyncTokenGenerate}) == nil {
		return
	}
	change, err := service.MintPriceSyncToken(identity.UserID)
	if errors.Is(err, model.ErrAccessTokenLimit) {
		writeAccessTokenError(c, http.StatusBadRequest, "ACCESS_TOKEN_LIMIT", "You can create at most {{count}} access tokens", map[string]any{"count": service.AccessTokenMaxPerUser})
		return
	}
	if err != nil {
		writePriceSyncCredentialsError(c, err)
		return
	}
	recordUserSecurityAudit(c, identity.UserID, "access_token.generate", map[string]any{
		"token_id":      change.Token.Id,
		"name":          change.Token.Name,
		"scopes":        scopes,
		"expires_at":    change.Token.ExpiresAt,
		"token_ref":     change.Token.TokenHash,
		"internal_only": true,
	})
	if change.Replaced != nil {
		params := map[string]any{
			"token_id":  change.Replaced.Id,
			"name":      change.Replaced.Name,
			"token_ref": change.Replaced.TokenHash,
		}
		// Recorded for the administrator who replaced it, naming its owner.
		if change.Replaced.UserId != identity.UserID {
			params["target_user_id"] = change.Replaced.UserId
		}
		recordUserSecurityAudit(c, identity.UserID, "access_token.revoke", params)
	}
	status, err := service.GetPriceSyncCredentialsStatus()
	if err != nil {
		writePriceSyncCredentialsError(c, err)
		return
	}
	common.ApiSuccess(c, status)
}
