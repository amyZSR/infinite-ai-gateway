package common

import (
	"crypto/subtle"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

type verificationValue struct {
	code     string
	time     time.Time
	failures int
}

const (
	EmailVerificationPurpose = "v"
	PasswordResetPurpose     = "r"
)

// EmailVerificationMaxFailures is how many wrong guesses a sign-up code
// survives: the guess that reaches it deletes the code, so a new one has to be
// sent. Password reset tokens are long random values and have no such limit,
// which would only let anyone who knows an address cancel its reset link.
const EmailVerificationMaxFailures = 5

var verificationMutex sync.Mutex
var verificationMap map[string]verificationValue
var verificationMapMaxSize = 10
var VerificationValidMinutes = 10

func GenerateVerificationCode(length int) string {
	code := uuid.New().String()
	code = strings.Replace(code, "-", "", -1)
	if length == 0 {
		return code
	}
	return code[:length]
}

func RegisterVerificationCodeWithKey(key string, code string, purpose string) {
	verificationMutex.Lock()
	defer verificationMutex.Unlock()
	verificationMap[purpose+key] = verificationValue{
		code: code,
		time: time.Now(),
	}
	if len(verificationMap) > verificationMapMaxSize {
		removeExpiredPairs()
	}
}

func VerifyCodeWithKey(key string, code string, purpose string) bool {
	verificationMutex.Lock()
	defer verificationMutex.Unlock()
	return matchVerificationCode(key, code, purpose)
}

// ConsumeCodeWithKey atomically verifies and removes a single-use code so
// concurrent requests cannot replay the same token.
func ConsumeCodeWithKey(key string, code string, purpose string) bool {
	verificationMutex.Lock()
	defer verificationMutex.Unlock()
	if !matchVerificationCode(key, code, purpose) {
		return false
	}
	delete(verificationMap, purpose+key)
	return true
}

// matchVerificationCode compares code with the live code for key in constant
// time. An expired code is deleted, and a wrong guess at a sign-up code counts
// toward EmailVerificationMaxFailures. The caller must hold verificationMutex.
func matchVerificationCode(key string, code string, purpose string) bool {
	mapKey := purpose + key
	value, okay := verificationMap[mapKey]
	if !okay {
		return false
	}
	if int(time.Since(value.time).Seconds()) >= VerificationValidMinutes*60 {
		delete(verificationMap, mapKey)
		return false
	}
	if subtle.ConstantTimeCompare([]byte(code), []byte(value.code)) == 1 {
		return true
	}
	if purpose != EmailVerificationPurpose {
		return false
	}
	value.failures++
	if value.failures < EmailVerificationMaxFailures {
		verificationMap[mapKey] = value
		return false
	}
	delete(verificationMap, mapKey)
	SysLog(LogText("email verification code for %s cancelled after %d wrong attempts", key, value.failures))
	return false
}

func DeleteKey(key string, purpose string) {
	verificationMutex.Lock()
	defer verificationMutex.Unlock()
	delete(verificationMap, purpose+key)
}

// no lock inside, so the caller must lock the verificationMap before calling!
func removeExpiredPairs() {
	now := time.Now()
	for key := range verificationMap {
		if int(now.Sub(verificationMap[key].time).Seconds()) >= VerificationValidMinutes*60 {
			delete(verificationMap, key)
		}
	}
}

func init() {
	verificationMutex.Lock()
	defer verificationMutex.Unlock()
	verificationMap = make(map[string]verificationValue)
}
