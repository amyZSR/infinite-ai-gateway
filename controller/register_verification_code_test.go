package controller

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// Sign-up codes are six digits, work once, expire, and are cancelled by the
// fifth wrong guess. Wrong tokens never cancel a password reset link.
func TestRegisterEmailVerificationCode(t *testing.T) {
	require.NoError(t, i18n.Init())
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.User{}))

	previousDB, previousRedis, previousValidMinutes := model.DB, common.RedisEnabled, common.VerificationValidMinutes
	previousRegister, previousPasswordRegister, previousEmailVerification := common.RegisterEnabled, common.PasswordRegisterEnabled, common.EmailVerificationEnabled
	previousDomainRule, previousAliasRule := common.EmailDomainRestrictionEnabled, common.EmailAliasRestrictionEnabled
	previousQuota, previousDefaultToken := common.QuotaForNewUser, constant.GenerateDefaultToken
	model.DB, common.RedisEnabled = db, false
	common.RegisterEnabled, common.PasswordRegisterEnabled, common.EmailVerificationEnabled = true, true, true
	common.EmailDomainRestrictionEnabled, common.EmailAliasRestrictionEnabled = false, false
	common.QuotaForNewUser, constant.GenerateDefaultToken = 0, false
	t.Cleanup(func() {
		model.DB, common.RedisEnabled, common.VerificationValidMinutes = previousDB, previousRedis, previousValidMinutes
		common.RegisterEnabled, common.PasswordRegisterEnabled, common.EmailVerificationEnabled = previousRegister, previousPasswordRegister, previousEmailVerification
		common.EmailDomainRestrictionEnabled, common.EmailAliasRestrictionEnabled = previousDomainRule, previousAliasRule
		common.QuotaForNewUser, constant.GenerateDefaultToken = previousQuota, previousDefaultToken
	})

	var mailed []string
	configureEmailDelivery(t, map[string]string{"EmailProvider": "resend", "ResendApiKey": "test-key", "ResendFrom": "sender@example.com"})
	http.DefaultTransport = emailHTTPTransport(func(request *http.Request) (*http.Response, error) {
		var body struct {
			HTML string `json:"html"`
		}
		assert.NoError(t, common.DecodeJson(request.Body, &body))
		mailed = append(mailed, body.HTML)
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"id":"email-1"}`)), Header: make(http.Header)}, nil
	})

	mailedCode := regexp.MustCompile(`<strong>([^<]*)</strong>`)
	sendCode := func(t *testing.T, email string) string {
		t.Helper()
		t.Cleanup(func() { common.DeleteKey(email, common.EmailVerificationPurpose) })
		response := httptest.NewRecorder()
		context, _ := gin.CreateTestContext(response)
		context.Request = httptest.NewRequest(http.MethodGet, "/api/verification?email="+url.QueryEscape(email), nil)
		SendEmailVerification(context)
		require.Contains(t, response.Body.String(), `"success":true`)
		match := mailedCode.FindStringSubmatch(mailed[len(mailed)-1])
		require.Len(t, match, 2)
		return match[1]
	}
	const signedUp = "signed up"
	register := func(t *testing.T, username, email, code string) string {
		t.Helper()
		body, err := common.Marshal(map[string]string{"username": username, "password": "sign-up-test-1", "email": email, "verification_code": code})
		require.NoError(t, err)
		response := httptest.NewRecorder()
		context, _ := gin.CreateTestContext(response)
		context.Request = httptest.NewRequest(http.MethodPost, "/api/user/register", bytes.NewReader(body))
		Register(context)
		var result struct {
			Success    bool   `json:"success"`
			MessageKey string `json:"message_key"`
		}
		require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
		if result.Success {
			return signedUp
		}
		return result.MessageKey
	}
	const refused = "Verification code is incorrect or has expired"

	t.Run("the mailed code is six digits and signs up once", func(t *testing.T) {
		code := sendCode(t, "alice@example.com")
		assert.Regexp(t, `^[0-9]{6}$`, code)
		require.Equal(t, signedUp, register(t, "alice", "alice@example.com", " "+code+" "), "spaces around a pasted code are ignored")
		var user model.User
		require.NoError(t, db.Where("username = ?", "alice").First(&user).Error)
		assert.Equal(t, "alice@example.com", user.Email)
		assert.Equal(t, refused, register(t, "alice2", "alice@example.com", code), "a used code is gone")
	})

	t.Run("a taken username keeps the code", func(t *testing.T) {
		require.NoError(t, db.Create(&model.User{Username: "taken", Password: "unused", AffCode: "tkn1"}).Error)
		code := sendCode(t, "bob@example.com")
		assert.Equal(t, "Username already exists or has been deleted", register(t, "taken", "bob@example.com", code))
		assert.Equal(t, signedUp, register(t, "bob", "bob@example.com", code))
	})

	t.Run("the fifth wrong guess cancels the code until a new one is sent", func(t *testing.T) {
		code := sendCode(t, "carol@example.com")
		wrong := "000000"
		if code == wrong {
			wrong = "111111"
		}
		for range 4 {
			assert.Equal(t, refused, register(t, "carol", "carol@example.com", wrong))
		}
		assert.True(t, common.VerifyCodeWithKey("carol@example.com", code, common.EmailVerificationPurpose), "four wrong guesses leave the code usable")
		assert.Equal(t, refused, register(t, "carol", "carol@example.com", wrong))
		assert.Equal(t, refused, register(t, "carol", "carol@example.com", code), "the right code no longer works")
		assert.Equal(t, signedUp, register(t, "carol", "carol@example.com", sendCode(t, "carol@example.com")))
	})

	t.Run("an expired code is refused", func(t *testing.T) {
		code := sendCode(t, "dave@example.com")
		common.VerificationValidMinutes = 0
		t.Cleanup(func() { common.VerificationValidMinutes = previousValidMinutes })
		assert.Equal(t, refused, register(t, "dave", "dave@example.com", code))
	})

	t.Run("wrong tokens do not cancel a password reset link", func(t *testing.T) {
		token := common.GenerateVerificationCode(0)
		common.RegisterVerificationCodeWithKey("erin@example.com", token, common.PasswordResetPurpose)
		t.Cleanup(func() { common.DeleteKey("erin@example.com", common.PasswordResetPurpose) })
		for range common.EmailVerificationMaxFailures + 1 {
			assert.False(t, common.ConsumeCodeWithKey("erin@example.com", "wrong-token", common.PasswordResetPurpose))
		}
		assert.True(t, common.ConsumeCodeWithKey("erin@example.com", token, common.PasswordResetPurpose))
	})
}
