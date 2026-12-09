package service

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"
)

// The price sync service of the deploy kit gets its credentials from new-api
// in a file: its access token here, the access tokens of the upstreams it
// resells, the key it sends email with and the recipients. new-api writes the
// file into PRICE_SYNC_CREDENTIALS_DIR, a directory shared read-only with the
// service's container, owned by PRICE_SYNC_CREDENTIALS_UID when set. No API
// response carries them: the console sends them in and shows their last
// characters only.

const (
	// PriceSyncTokenName names the service's access token in the token list.
	PriceSyncTokenName = "price-sync"
	// The service's token lives 30 days and is replaced after 20, so a failed
	// replacement leaves ten days to notice before the service stops.
	priceSyncTokenLifetime   = 30 * 24 * time.Hour
	priceSyncTokenRotateAge  = 20 * 24 * time.Hour
	priceSyncCredentialsFile = "credentials.json"
	priceSyncMaxSecretLength = 512
	priceSyncMaxRecipients   = 20
)

// PriceSyncTokenScopes is the grant of the service's token: settings, channels
// (creating them with their keys, and turning them on and off) and model
// metadata.
var PriceSyncTokenScopes = []string{
	"channel:operate", "channel:read", "channel:sensitive_write", "channel:write",
	"model:read", "model:write", "option:read", "option:write",
}

var (
	ErrPriceSyncCredentialsUnavailable = errors.New("PRICE_SYNC_CREDENTIALS_DIR is not set")
	errPriceSyncSecretInvalid          = errors.New("invalid price sync credential")
)

// PriceSyncCredentials is the file the service reads.
type PriceSyncCredentials struct {
	Version        int               `json:"version"`
	Token          string            `json:"token,omitempty"`
	TokenID        int               `json:"token_id,omitempty"`
	TokenUserID    int               `json:"token_user_id,omitempty"`
	TokenCreatedAt int64             `json:"token_created_at,omitempty"`
	TokenExpiresAt int64             `json:"token_expires_at,omitempty"`
	UpstreamTokens map[string]string `json:"upstream_tokens,omitempty"`
	ResendKey      string            `json:"resend_key,omitempty"`
	Recipients     []string          `json:"recipients,omitempty"`
	UpdatedAt      int64             `json:"updated_at"`
}

// PriceSyncCredentialsStatus is what the console sees of the credentials.
type PriceSyncCredentialsStatus struct {
	Available      bool                 `json:"available"`
	Token          *PriceSyncTokenState `json:"token"`
	TokenScopes    []string             `json:"token_scopes"`
	UpstreamTokens map[string]string    `json:"upstream_tokens"`
	ResendKey      string               `json:"resend_key"`
	Recipients     []string             `json:"recipients"`
}

type PriceSyncTokenState struct {
	ID        int    `json:"id"`
	Hint      string `json:"hint"`
	CreatedAt int64  `json:"created_at"`
	ExpiresAt int64  `json:"expires_at"`
	// Active reports that the token still exists here and has not expired.
	Active bool `json:"active"`
}

// PriceSyncCredentialsUpdate changes some credentials; an empty value clears
// one, a missing one stays.
type PriceSyncCredentialsUpdate struct {
	UpstreamTokens map[string]string `json:"upstream_tokens"`
	ResendKey      *string           `json:"resend_key"`
	Recipients     *[]string         `json:"recipients"`
}

// priceSyncCredentialsMu serializes the writers of the file in this process.
var priceSyncCredentialsMu sync.Mutex

func PriceSyncCredentialsDir() string {
	return strings.TrimSpace(os.Getenv("PRICE_SYNC_CREDENTIALS_DIR"))
}

func readPriceSyncCredentials(dir string) (PriceSyncCredentials, error) {
	data, err := os.ReadFile(filepath.Join(dir, priceSyncCredentialsFile))
	if errors.Is(err, os.ErrNotExist) {
		return PriceSyncCredentials{Version: 1}, nil
	}
	if err != nil {
		return PriceSyncCredentials{}, err
	}
	var credentials PriceSyncCredentials
	if err := common.Unmarshal(data, &credentials); err != nil {
		return PriceSyncCredentials{}, fmt.Errorf("unreadable %s: %w", priceSyncCredentialsFile, err)
	}
	credentials.Version = 1
	return credentials, nil
}

// writePriceSyncCredentials replaces the file in one rename, readable by its
// owner only: new-api's user, or the service's user when
// PRICE_SYNC_CREDENTIALS_UID names it.
func writePriceSyncCredentials(dir string, credentials PriceSyncCredentials) error {
	uid := -1
	if raw := strings.TrimSpace(os.Getenv("PRICE_SYNC_CREDENTIALS_UID")); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 0 {
			return errors.New("PRICE_SYNC_CREDENTIALS_UID must be a user id")
		}
		uid = parsed
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if uid >= 0 {
		if err := os.Chown(dir, uid, -1); err != nil {
			return err
		}
	}
	credentials.Version = 1
	credentials.UpdatedAt = common.GetTimestamp()
	data, err := common.Marshal(credentials)
	if err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, ".credentials-*.tmp")
	if err != nil {
		return err
	}
	temp := file.Name()
	defer os.Remove(temp)
	if err := file.Chmod(0o600); err != nil {
		file.Close()
		return err
	}
	if uid >= 0 {
		if err := file.Chown(uid, -1); err != nil {
			file.Close()
			return err
		}
	}
	if _, err := file.Write(data); err != nil {
		file.Close()
		return err
	}
	if err := file.Sync(); err != nil {
		file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return os.Rename(temp, filepath.Join(dir, priceSyncCredentialsFile))
}

// secretHint shows the last four characters of a secret long enough to keep
// most of it hidden, and nothing of a shorter one.
func secretHint(secret string) string {
	if secret == "" {
		return ""
	}
	if len(secret) < 12 {
		return "****"
	}
	return "…" + secret[len(secret)-4:]
}

// maskEmail keeps the first character and the domain of an address.
func maskEmail(address string) string {
	local, domain, ok := strings.Cut(address, "@")
	if !ok || local == "" {
		return "***"
	}
	return string([]rune(local)[0]) + "***@" + domain
}

func validPriceSyncSecret(secret string) bool {
	return len(secret) >= 8 && len(secret) <= priceSyncMaxSecretLength &&
		!strings.ContainsFunc(secret, func(r rune) bool { return r > unicode.MaxASCII || unicode.IsSpace(r) || unicode.IsControl(r) })
}

func priceSyncStatus(credentials PriceSyncCredentials) PriceSyncCredentialsStatus {
	status := PriceSyncCredentialsStatus{
		Available:      true,
		TokenScopes:    slices.Clone(PriceSyncTokenScopes),
		UpstreamTokens: make(map[string]string, len(credentials.UpstreamTokens)),
		ResendKey:      secretHint(credentials.ResendKey),
		Recipients:     make([]string, 0, len(credentials.Recipients)),
	}
	for id, token := range credentials.UpstreamTokens {
		status.UpstreamTokens[id] = secretHint(token)
	}
	for _, recipient := range credentials.Recipients {
		status.Recipients = append(status.Recipients, maskEmail(recipient))
	}
	if credentials.TokenID > 0 {
		state := &PriceSyncTokenState{
			ID:        credentials.TokenID,
			Hint:      secretHint(credentials.Token),
			CreatedAt: credentials.TokenCreatedAt,
			ExpiresAt: credentials.TokenExpiresAt,
		}
		token, err := model.GetUserAccessToken(credentials.TokenUserID, credentials.TokenID)
		state.Active = err == nil && token.TokenHash == model.AccessTokenFingerprint(credentials.Token) && !token.Expired(common.GetTimestamp())
		status.Token = state
	}
	return status
}

// GetPriceSyncCredentialsStatus describes the credentials without them.
func GetPriceSyncCredentialsStatus() (PriceSyncCredentialsStatus, error) {
	dir := PriceSyncCredentialsDir()
	if dir == "" {
		return PriceSyncCredentialsStatus{TokenScopes: slices.Clone(PriceSyncTokenScopes), UpstreamTokens: map[string]string{}, Recipients: []string{}}, nil
	}
	credentials, err := readPriceSyncCredentials(dir)
	if err != nil {
		return PriceSyncCredentialsStatus{}, err
	}
	return priceSyncStatus(credentials), nil
}

// ValidatePriceSyncCredentialsUpdate checks an update before anything is
// written.
func ValidatePriceSyncCredentialsUpdate(update PriceSyncCredentialsUpdate) error {
	for id, token := range update.UpstreamTokens {
		if !operation_setting.ValidUpstreamPriceSyncID(id) || (token != "" && !validPriceSyncSecret(token)) {
			return errPriceSyncSecretInvalid
		}
	}
	if update.ResendKey != nil && *update.ResendKey != "" && !validPriceSyncSecret(*update.ResendKey) {
		return errPriceSyncSecretInvalid
	}
	if update.Recipients != nil {
		if len(*update.Recipients) > priceSyncMaxRecipients {
			return errPriceSyncSecretInvalid
		}
		for _, recipient := range *update.Recipients {
			if !operation_setting.ValidUpstreamPriceSyncEmail(recipient) {
				return errPriceSyncSecretInvalid
			}
		}
	}
	return nil
}

// UpdatePriceSyncCredentials applies a validated update and returns what the
// console sees, with the ids of the upstream tokens set and cleared.
func UpdatePriceSyncCredentials(update PriceSyncCredentialsUpdate) (PriceSyncCredentialsStatus, map[string]any, error) {
	dir := PriceSyncCredentialsDir()
	if dir == "" {
		return PriceSyncCredentialsStatus{}, nil, ErrPriceSyncCredentialsUnavailable
	}
	priceSyncCredentialsMu.Lock()
	defer priceSyncCredentialsMu.Unlock()
	credentials, err := readPriceSyncCredentials(dir)
	if err != nil {
		return PriceSyncCredentialsStatus{}, nil, err
	}
	changes := map[string]any{}
	set, cleared := []string{}, []string{}
	for id, token := range update.UpstreamTokens {
		if credentials.UpstreamTokens == nil {
			credentials.UpstreamTokens = map[string]string{}
		}
		if token == "" {
			delete(credentials.UpstreamTokens, id)
			cleared = append(cleared, id)
			continue
		}
		credentials.UpstreamTokens[id] = token
		set = append(set, id)
	}
	slices.Sort(set)
	slices.Sort(cleared)
	if len(set) > 0 {
		changes["upstream_tokens_set"] = set
	}
	if len(cleared) > 0 {
		changes["upstream_tokens_cleared"] = cleared
	}
	if update.ResendKey != nil {
		credentials.ResendKey = *update.ResendKey
		changes["resend_key"] = "set"
		if *update.ResendKey == "" {
			changes["resend_key"] = "cleared"
		}
	}
	if update.Recipients != nil {
		recipients := make([]string, 0, len(*update.Recipients))
		for _, recipient := range *update.Recipients {
			if !slices.Contains(recipients, recipient) {
				recipients = append(recipients, recipient)
			}
		}
		credentials.Recipients = recipients
		changes["recipients"] = len(recipients)
	}
	if err := writePriceSyncCredentials(dir, credentials); err != nil {
		return PriceSyncCredentialsStatus{}, nil, err
	}
	return priceSyncStatus(credentials), changes, nil
}

// PriceSyncTokenChange describes a new service token and the one it
// replaced, for the audit log.
type PriceSyncTokenChange struct {
	Token    *model.UserAccessToken
	Replaced *model.UserAccessToken
}

// MintPriceSyncToken creates a new internal-only access token for the
// service, owned by userID, hands it over in the file, and only then deletes
// the token it replaces: the service picks the new one up at its next poll,
// and a request it makes with the old one in between is retried.
func MintPriceSyncToken(userID int) (PriceSyncTokenChange, error) {
	dir := PriceSyncCredentialsDir()
	if dir == "" {
		return PriceSyncTokenChange{}, ErrPriceSyncCredentialsUnavailable
	}
	priceSyncCredentialsMu.Lock()
	defer priceSyncCredentialsMu.Unlock()
	credentials, err := readPriceSyncCredentials(dir)
	if err != nil {
		return PriceSyncTokenChange{}, err
	}
	suffix, err := common.GenerateRandomCharsKey(43)
	if err != nil {
		return PriceSyncTokenChange{}, err
	}
	raw := model.AccessTokenPrefix + suffix
	now := time.Now()
	token := &model.UserAccessToken{
		Name:         PriceSyncTokenName,
		TokenHash:    model.AccessTokenFingerprint(raw),
		TokenHint:    model.AccessTokenHint(raw),
		ExpiresAt:    now.Add(priceSyncTokenLifetime).Unix(),
		CreatedAt:    now.Unix(),
		InternalOnly: true,
	}
	if err := token.SetScopes(PriceSyncTokenScopes); err != nil {
		return PriceSyncTokenChange{}, err
	}
	if err := model.CreateUserAccessToken(userID, token, AccessTokenMaxPerUser); err != nil {
		return PriceSyncTokenChange{}, err
	}
	previous := credentials
	credentials.Token = raw
	credentials.TokenID = token.Id
	credentials.TokenUserID = userID
	credentials.TokenCreatedAt = token.CreatedAt
	credentials.TokenExpiresAt = token.ExpiresAt
	if err := writePriceSyncCredentials(dir, credentials); err != nil {
		if _, deleteErr := model.DeleteUserAccessToken(userID, token.Id); deleteErr != nil {
			common.SysError(common.LogText("failed to delete the undelivered price sync token %d: %v", token.Id, deleteErr))
		}
		return PriceSyncTokenChange{}, err
	}
	change := PriceSyncTokenChange{Token: token}
	if previous.TokenID > 0 && previous.Token != "" {
		// Only the token the file held: a restored database may give its id to
		// another token.
		old, err := model.GetUserAccessToken(previous.TokenUserID, previous.TokenID)
		if err == nil && old.TokenHash == model.AccessTokenFingerprint(previous.Token) {
			if deleted, err := model.DeleteUserAccessToken(previous.TokenUserID, previous.TokenID); err == nil {
				change.Replaced = deleted
			} else {
				common.SysError(common.LogText("failed to delete the replaced price sync token %d: %v", previous.TokenID, err))
			}
		}
	}
	return change, nil
}

// RotatePriceSyncTokenIfDue replaces the service's token once it is 20 days
// old. A token deleted here stays deleted: an administrator revoked it.
func RotatePriceSyncTokenIfDue(now time.Time) (PriceSyncTokenChange, error) {
	dir := PriceSyncCredentialsDir()
	if dir == "" {
		return PriceSyncTokenChange{}, nil
	}
	credentials, err := readPriceSyncCredentials(dir)
	if err != nil || credentials.TokenID == 0 {
		return PriceSyncTokenChange{}, err
	}
	if now.Unix() < credentials.TokenCreatedAt+int64(priceSyncTokenRotateAge/time.Second) {
		return PriceSyncTokenChange{}, nil
	}
	token, err := model.GetUserAccessToken(credentials.TokenUserID, credentials.TokenID)
	if errors.Is(err, model.ErrAccessTokenNotFound) || (err == nil && token.TokenHash != model.AccessTokenFingerprint(credentials.Token)) {
		return PriceSyncTokenChange{}, nil
	}
	if err != nil {
		return PriceSyncTokenChange{}, err
	}
	owner, err := model.GetUserById(credentials.TokenUserID, false)
	if err != nil {
		return PriceSyncTokenChange{}, err
	}
	if owner.Status != common.UserStatusEnabled || owner.Role < common.RoleRootUser {
		return PriceSyncTokenChange{}, fmt.Errorf("the owner of the price sync token (user %d) is no longer an enabled root user; generate a new token in the console", owner.Id)
	}
	return MintPriceSyncToken(owner.Id)
}

// RunPriceSyncTokenRotation checks every hour whether the service's token is
// due for replacement. It runs on the master node only.
func RunPriceSyncTokenRotation() {
	if PriceSyncCredentialsDir() == "" {
		return
	}
	for {
		change, err := RotatePriceSyncTokenIfDue(time.Now())
		if err != nil {
			common.SysError(common.LogText("price sync token rotation failed: %v", err))
		} else if change.Token != nil {
			recordPriceSyncTokenRotation(change)
		}
		time.Sleep(time.Hour)
	}
}

func recordPriceSyncTokenRotation(change PriceSyncTokenChange) {
	userID := change.Token.UserId
	model.RecordOperationAuditLog(userID, common.RoleRootUser, "Generated an access token", "", "access_token.generate", map[string]any{
		"token_id":      change.Token.Id,
		"name":          change.Token.Name,
		"scopes":        PriceSyncTokenScopes,
		"expires_at":    change.Token.ExpiresAt,
		"token_ref":     change.Token.TokenHash,
		"internal_only": true,
		"rotation":      "automatic",
	}, nil, nil)
	if change.Replaced != nil {
		model.RecordOperationAuditLog(userID, common.RoleRootUser, "Revoked an access token", "", "access_token.revoke", map[string]any{
			"token_id":  change.Replaced.Id,
			"name":      change.Replaced.Name,
			"token_ref": change.Replaced.TokenHash,
			"rotation":  "automatic",
		}, nil, nil)
	}
}
