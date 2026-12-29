package controller

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"html"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"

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

// Include newly approved work in the existing poll, even for daily upstream
// checks. A gateway restart already forces a new worker read.
var taskGrantReady atomic.Uint64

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
		"EmailProvider", "SMTPServer", "SMTPAccount", "ResendFrom", "ResendApiKey",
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
	mac.Write([]byte("task-grants\x00" + strconv.FormatUint(taskGrantReady.Load(), 10)))
	configRevision := operation_setting.UpstreamPriceSyncConfigRevision()
	common.OptionMapRWMutex.RUnlock()
	common.ApiSuccess(c, gin.H{"revision": hex.EncodeToString(mac.Sum(nil)[:16]), "config_revision": configRevision})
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

// UpdateUpstreamPriceSyncCredentials saves the upstream tokens and recipients for the service. The audit records which changed,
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

func UpdateUpstreamPriceSyncUpstreams(c *gin.Context) {
	var update service.PriceSyncUpstreamsUpdate
	if err := common.DecodeJson(c.Request.Body, &update); err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid request body."))
		return
	}
	status, err := service.UpdatePriceSyncUpstreams(update)
	switch {
	case errors.Is(err, service.ErrPriceSyncUpstreamsChanged):
		common.ApiErrorStatus(c, http.StatusConflict, common.NewMessage("The upstream list has changed. Refresh and try again."))
	case errors.Is(err, service.ErrPriceSyncCredentialsUnavailable):
		writePriceSyncCredentialsError(c, err)
	case err != nil:
		common.ApiError(c, err)
	default:
		recordManageAudit(c, "price_sync.credentials_update", map[string]any{"upstreams": len(update.Upstreams), "upstream_tokens": len(update.Tokens)})
		common.ApiSuccess(c, status)
	}
}

// SendUpstreamPriceSyncEmail uses the gateway's configured mail provider.
func SendUpstreamPriceSyncEmail(c *gin.Context) {
	recipients, allowed, err := service.PriceSyncMailRecipients(c.GetInt("access_token_id"))
	if err != nil {
		writePriceSyncCredentialsError(c, err)
		return
	}
	if !allowed {
		common.ApiErrorStatus(c, http.StatusForbidden, common.NewMessage("This access token cannot make this change"))
		return
	}
	if len(recipients) == 0 {
		common.ApiErrorT(c, "Recipients")
		return
	}
	var notice struct {
		Subject string `json:"subject"`
		Text    string `json:"text"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 512<<10)
	if err := common.DecodeJson(c.Request.Body, &notice); err != nil ||
		len(notice.Subject) == 0 || len(notice.Subject) > 512 || strings.ContainsAny(notice.Subject, "\r\n") ||
		len(notice.Text) == 0 || len(notice.Text) > 256<<10 {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid request body."))
		return
	}
	content := "<pre style=\"white-space:pre-wrap;font-family:inherit\">" + html.EscapeString(notice.Text) + "</pre>"
	if err := common.SendEmail(notice.Subject, strings.Join(recipients, ";"), content); err != nil {
		var message *common.Message
		if errors.As(err, &message) {
			common.ApiError(c, message)
		} else {
			common.ApiErrorT(c, "Email delivery failed")
		}
		return
	}
	common.ApiSuccess(c, nil)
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
