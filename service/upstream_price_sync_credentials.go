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
// resells, and the notification recipients. new-api writes the
// file into PRICE_SYNC_CREDENTIALS_DIR, a directory of its own shared
// read-only with the service's container, owned by PRICE_SYNC_CREDENTIALS_UID
// when set. No API response carries them: the console sends them in and shows
// their last characters only. An upstream's token is bound to the address
// saved for that upstream when the token was entered; the service sends it
// nowhere else, so changing the address through the settings API cannot
// redirect it.

const (
	// PriceSyncTokenName names the service's access token in the token list.
	PriceSyncTokenName = "price-sync"
	// The service's token lives 30 days and is replaced after 20, so a failed
	// replacement leaves ten days to notice before the service stops.
	priceSyncTokenLifetime      = 30 * 24 * time.Hour
	priceSyncTokenRotateAge     = 20 * 24 * time.Hour
	priceSyncCredentialsFile    = "credentials.json"
	priceSyncCredentialsTemp    = ".credentials-*.tmp"
	priceSyncCredentialsVersion = 2
	priceSyncMaxSecretLength    = 512
	priceSyncMaxRecipients      = 20
)

// VerificationScopePriceSyncTokenGenerate replaces the price sync service's
// token: its grant and lifetime are fixed on the server, so the proof binds no
// context and serves no other token.
const VerificationScopePriceSyncTokenGenerate = "price_sync.token.generate"
const VerificationScopePriceSyncGrant = "price_sync.task.grant"
const VerificationScopePriceSyncTask = "price_sync.task.approve"

func init() {
	// No access token obtains this proof: the token is replaced from a browser
	// session only. Registered here rather than in the table, which stays as
	// upstream has it.
	accessTokenVerificationScopes[VerificationScopePriceSyncTokenGenerate] = ""
	accessTokenVerificationScopes[VerificationScopePriceSyncTask] = ""
	accessTokenVerificationScopes[VerificationScopePriceSyncGrant] = ""
}

// PriceSyncTokenScopes is the grant of the service's token: settings, channels
// (creating them with their keys, and turning them on and off) and model
// metadata. The middleware narrows an internal-only token further, to the
// changes the service makes.
var PriceSyncTokenScopes = []string{
	"channel:operate", "channel:read", "channel:sensitive_write", "channel:write",
	"model:read", "model:write", "option:read", "option:write",
}

var (
	ErrPriceSyncCredentialsUnavailable = errors.New("PRICE_SYNC_CREDENTIALS_DIR is not set")
	// ErrPriceSyncUpstreamUnsaved refuses a token for an upstream the saved
	// settings do not list: the token is bound to the saved address.
	ErrPriceSyncUpstreamUnsaved = errors.New("the upstream is not saved")
	errPriceSyncSecretInvalid   = errors.New("invalid price sync credential")
)

// PriceSyncUpstreamCredential is an upstream's access token and the address
// saved for that upstream when the token was entered.
type PriceSyncUpstreamCredential struct {
	Token   string `json:"token"`
	BaseURL string `json:"base_url"`
}

// PriceSyncCredentials is the file the service reads.
type PriceSyncCredentials struct {
	Version        int                                    `json:"version"`
	Token          string                                 `json:"token,omitempty"`
	TokenID        int                                    `json:"token_id,omitempty"`
	TokenUserID    int                                    `json:"token_user_id,omitempty"`
	TokenCreatedAt int64                                  `json:"token_created_at,omitempty"`
	TokenExpiresAt int64                                  `json:"token_expires_at,omitempty"`
	UpstreamTokens map[string]PriceSyncUpstreamCredential `json:"upstream_tokens,omitempty"`
	ResendKey      string                                 `json:"resend_key,omitempty"` // retained for older workers during rollback
	MailEnabled    *bool                                  `json:"mail_notifications_enabled,omitempty"`
	Recipients     []string                               `json:"recipients,omitempty"`
	UpdatedAt      int64                                  `json:"updated_at"`
}

// PriceSyncCredentialsStatus is what the console sees of the credentials.
type PriceSyncCredentialsStatus struct {
	Available      bool                                   `json:"available"`
	Token          *PriceSyncTokenState                   `json:"token"`
	TokenScopes    []string                               `json:"token_scopes"`
	UpstreamTokens map[string]PriceSyncUpstreamTokenState `json:"upstream_tokens"`
	Recipients     []string                               `json:"recipients"`
}

type PriceSyncTokenState struct {
	ID        int    `json:"id"`
	Hint      string `json:"hint"`
	CreatedAt int64  `json:"created_at"`
	ExpiresAt int64  `json:"expires_at"`
	// Active reports that the token still exists here and has not expired.
	Active bool `json:"active"`
}

// PriceSyncUpstreamTokenState is what the console sees of an upstream's
// token: its last characters and the address it is bound to.
type PriceSyncUpstreamTokenState struct {
	Hint    string `json:"hint"`
	BaseURL string `json:"base_url"`
}

// PriceSyncCredentialsUpdate changes some credentials; an empty value clears
// one, a missing one stays.
type PriceSyncCredentialsUpdate struct {
	UpstreamTokens map[string]string `json:"upstream_tokens"`
	Recipients     *[]string         `json:"recipients"`
}

// priceSyncCredentialsMu serializes the writers of the file in this process.
var priceSyncCredentialsMu sync.Mutex

func PriceSyncCredentialsDir() string {
	return strings.TrimSpace(os.Getenv("PRICE_SYNC_CREDENTIALS_DIR"))
}

func readPriceSyncCredentials(dir string) (PriceSyncCredentials, error) {
	path := filepath.Join(dir, priceSyncCredentialsFile)
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return PriceSyncCredentials{Version: priceSyncCredentialsVersion}, nil
	}
	if err != nil {
		return PriceSyncCredentials{}, err
	}
	if !info.Mode().IsRegular() {
		return PriceSyncCredentials{}, fmt.Errorf("%s is not a regular file", path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return PriceSyncCredentials{}, err
	}
	var credentials PriceSyncCredentials
	if err := common.Unmarshal(data, &credentials); err != nil {
		return PriceSyncCredentials{}, fmt.Errorf("unreadable %s: %w", priceSyncCredentialsFile, err)
	}
	credentials.Version = priceSyncCredentialsVersion
	return credentials, nil
}

// writePriceSyncCredentials replaces the file in one rename, readable by its
// owner only: new-api's user, or the service's user when
// PRICE_SYNC_CREDENTIALS_UID names it. The directory must hold nothing else:
// the service gets all of it.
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
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%s is not a directory", dir)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		if matched, _ := filepath.Match(priceSyncCredentialsTemp, name); matched {
			// Left by a write that stopped halfway.
			if err := os.Remove(filepath.Join(dir, name)); err != nil {
				return err
			}
			continue
		}
		if name != priceSyncCredentialsFile {
			return fmt.Errorf("%s holds %s: PRICE_SYNC_CREDENTIALS_DIR must be a directory of its own", dir, name)
		}
	}
	if uid >= 0 {
		if err := os.Chown(dir, uid, -1); err != nil {
			return err
		}
	}
	credentials.Version = priceSyncCredentialsVersion
	credentials.UpdatedAt = common.GetTimestamp()
	data, err := common.Marshal(credentials)
	if err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, priceSyncCredentialsTemp)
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
	if err := os.Rename(temp, filepath.Join(dir, priceSyncCredentialsFile)); err != nil {
		return err
	}
	// Keep the rename across a power loss, or the file could come back with a
	// token already deleted here. Not every platform syncs a directory.
	if handle, err := os.Open(dir); err == nil {
		_ = handle.Sync()
		handle.Close()
	}
	return nil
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

// heldPriceSyncToken returns the service's token the file holds, while it
// still exists here: a restored database may give its id to another token.
func heldPriceSyncToken(credentials PriceSyncCredentials) *model.UserAccessToken {
	if credentials.TokenID <= 0 || credentials.Token == "" {
		return nil
	}
	token, err := model.GetUserAccessToken(credentials.TokenUserID, credentials.TokenID)
	if err != nil || token.TokenHash != model.AccessTokenFingerprint(credentials.Token) {
		return nil
	}
	return token
}

func priceSyncStatus(credentials PriceSyncCredentials) PriceSyncCredentialsStatus {
	status := PriceSyncCredentialsStatus{
		Available:      true,
		TokenScopes:    slices.Clone(PriceSyncTokenScopes),
		UpstreamTokens: make(map[string]PriceSyncUpstreamTokenState, len(credentials.UpstreamTokens)),
		Recipients:     make([]string, 0, len(credentials.Recipients)),
	}
	for id, upstream := range credentials.UpstreamTokens {
		status.UpstreamTokens[id] = PriceSyncUpstreamTokenState{Hint: secretHint(upstream.Token), BaseURL: upstream.BaseURL}
	}
	for _, recipient := range credentials.Recipients {
		status.Recipients = append(status.Recipients, maskEmail(recipient))
	}
	if credentials.TokenID > 0 {
		held := heldPriceSyncToken(credentials)
		status.Token = &PriceSyncTokenState{
			ID:        credentials.TokenID,
			Hint:      secretHint(credentials.Token),
			CreatedAt: credentials.TokenCreatedAt,
			ExpiresAt: credentials.TokenExpiresAt,
			Active:    held != nil && !held.Expired(common.GetTimestamp()),
		}
	}
	return status
}

// GetPriceSyncCredentialsStatus describes the credentials without them.
func GetPriceSyncCredentialsStatus() (PriceSyncCredentialsStatus, error) {
	dir := PriceSyncCredentialsDir()
	if dir == "" {
		return PriceSyncCredentialsStatus{TokenScopes: slices.Clone(PriceSyncTokenScopes), UpstreamTokens: map[string]PriceSyncUpstreamTokenState{}, Recipients: []string{}}, nil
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
// console sees, with the ids of the upstream tokens set and cleared. A token
// set is bound to its upstream's saved address.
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
	upstreams := operation_setting.UpstreamPriceSyncUpstreams()
	changes := map[string]any{}
	set, cleared := []string{}, []string{}
	addresses := map[string]string{}
	for id, token := range update.UpstreamTokens {
		if credentials.UpstreamTokens == nil {
			credentials.UpstreamTokens = map[string]PriceSyncUpstreamCredential{}
		}
		if token == "" {
			delete(credentials.UpstreamTokens, id)
			cleared = append(cleared, id)
			continue
		}
		index := slices.IndexFunc(upstreams, func(upstream operation_setting.UpstreamPriceSyncUpstream) bool { return upstream.ID == id })
		if index < 0 {
			return PriceSyncCredentialsStatus{}, nil, ErrPriceSyncUpstreamUnsaved
		}
		credentials.UpstreamTokens[id] = PriceSyncUpstreamCredential{Token: token, BaseURL: upstreams[index].BaseURL}
		addresses[id] = upstreams[index].BaseURL
		set = append(set, id)
	}
	slices.Sort(set)
	slices.Sort(cleared)
	if len(set) > 0 {
		changes["upstream_tokens_set"] = set
		changes["upstream_token_addresses"] = addresses
	}
	if len(cleared) > 0 {
		changes["upstream_tokens_cleared"] = cleared
	}
	if update.Recipients != nil {
		recipients := make([]string, 0, len(*update.Recipients))
		for _, recipient := range *update.Recipients {
			if !slices.Contains(recipients, recipient) {
				recipients = append(recipients, recipient)
			}
		}
		credentials.Recipients = recipients
		enabled := len(recipients) > 0
		credentials.MailEnabled = &enabled
		changes["recipients"] = len(recipients)
	}
	if err := writePriceSyncCredentials(dir, credentials); err != nil {
		return PriceSyncCredentialsStatus{}, nil, err
	}
	return priceSyncStatus(credentials), changes, nil
}

// PriceSyncMailRecipients authorizes delivery only with the current service
// token. The caller cannot choose recipients in the send request.
func PriceSyncMailRecipients(tokenID int) ([]string, bool, error) {
	dir := PriceSyncCredentialsDir()
	if dir == "" || tokenID <= 0 {
		return nil, false, nil
	}
	credentials, err := readPriceSyncCredentials(dir)
	if err != nil {
		return nil, false, err
	}
	if credentials.TokenID != tokenID {
		return nil, false, nil
	}
	return credentials.Recipients, true, nil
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
	return replacePriceSyncToken(dir, credentials, userID)
}

// replacePriceSyncToken does MintPriceSyncToken's work; the caller holds
// priceSyncCredentialsMu.
func replacePriceSyncToken(dir string, credentials PriceSyncCredentials, userID int) (PriceSyncTokenChange, error) {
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
	// The token replaced is deleted right after: it does not count against
	// its owner's limit, or an owner at the limit could never replace it.
	previous := heldPriceSyncToken(credentials)
	limit := AccessTokenMaxPerUser
	if previous != nil && previous.UserId == userID {
		limit++
	}
	if err := model.CreateUserAccessToken(userID, token, limit); err != nil {
		return PriceSyncTokenChange{}, err
	}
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
	if previous != nil {
		if deleted, err := model.DeleteUserAccessToken(previous.UserId, previous.Id); err == nil {
			change.Replaced = deleted
		} else {
			common.SysError(common.LogText("failed to delete the replaced price sync token %d: %v", previous.Id, err))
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
	// Decided and done under the lock, so a token revoked or replaced in
	// between is not replaced again.
	priceSyncCredentialsMu.Lock()
	defer priceSyncCredentialsMu.Unlock()
	credentials, err := readPriceSyncCredentials(dir)
	if err != nil {
		return PriceSyncTokenChange{}, err
	}
	if credentials.TokenID == 0 {
		// A configured upstream and a dedicated credentials mount opt this
		// installation in. A subsequently revoked token retains its file ID.
		if len(operation_setting.UpstreamPriceSyncUpstreams()) == 0 {
			return PriceSyncTokenChange{}, nil
		}
		var owner model.User
		err := model.DB.Select("id").Where("role = ? AND status = ?", common.RoleRootUser, common.UserStatusEnabled).First(&owner).Error
		if err != nil {
			return PriceSyncTokenChange{}, err
		}
		if _, err := NormalizeAccessTokenScopes(owner.Id, common.RoleRootUser, PriceSyncTokenScopes); err != nil {
			return PriceSyncTokenChange{}, err
		}
		return replacePriceSyncToken(dir, credentials, owner.Id)
	}
	if now.Unix() < credentials.TokenCreatedAt+int64(priceSyncTokenRotateAge/time.Second) {
		return PriceSyncTokenChange{}, nil
	}
	if heldPriceSyncToken(credentials) == nil {
		return PriceSyncTokenChange{}, nil
	}
	owner, err := model.GetUserById(credentials.TokenUserID, false)
	if err != nil {
		return PriceSyncTokenChange{}, err
	}
	if owner.Status != common.UserStatusEnabled || owner.Role < common.RoleRootUser {
		return PriceSyncTokenChange{}, fmt.Errorf("the owner of the price sync token (user %d) is no longer an enabled root user", owner.Id)
	}
	return replacePriceSyncToken(dir, credentials, owner.Id)
}

// RunPriceSyncTokenRotation checks every minute whether the service's token is
// due for replacement. It runs on the master node only; the credentials
// directory belongs to that node.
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
		time.Sleep(time.Minute)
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
