package oauth

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// callbackContext is the callback API request the console's page sends after
// the provider redirected the browser back to host.
func callbackContext(host string) *gin.Context {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodGet, "/api/oauth/google?code=abc&state=xyz", nil)
	c.Request.Host = host
	return c
}

func useServerAddress(t *testing.T, address string) {
	previous := system_setting.ServerAddress
	t.Cleanup(func() { system_setting.ServerAddress = previous })
	system_setting.ServerAddress = address
}

func TestRedirectURI(t *testing.T) {
	useServerAddress(t, "https://api.example.com/")
	cases := []struct {
		name    string
		origins string
		host    string
		want    string
	}{
		{"without a list the server address is used", "", "example.com", "https://api.example.com/oauth/google"},
		{"a listed origin is repeated", "https://example.com, https://api.example.com", "example.com", "https://example.com/oauth/google"},
		{"the server address host is matched too", "https://example.com,https://api.example.com", "api.example.com", "https://api.example.com/oauth/google"},
		{"hosts match regardless of case", "https://Example.com", "EXAMPLE.COM", "https://example.com/oauth/google"},
		{"a default port in the list is left out", "https://example.com:443", "example.com", "https://example.com/oauth/google"},
		{"another port has to match", "http://localhost:3001", "localhost:3001", "http://localhost:3001/oauth/google"},
		{"an unlisted host gets the server address", "https://example.com", "attacker.test", "https://api.example.com/oauth/google"},
		{"a host that only ends with a listed one gets the server address", "https://example.com", "evil-example.com", "https://api.example.com/oauth/google"},
		{"an entry with a path is ignored", "https://example.com/console", "example.com", "https://api.example.com/oauth/google"},
		{"an entry without a scheme is ignored", "example.com", "example.com", "https://api.example.com/oauth/google"},
		{"an entry with another scheme is ignored", "ftp://example.com", "example.com", "https://api.example.com/oauth/google"},
		{"an entry with credentials is ignored", "https://user@example.com", "example.com", "https://api.example.com/oauth/google"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("OAUTH_REDIRECT_ORIGINS", tc.origins)
			assert.Equal(t, tc.want, RedirectURI(callbackContext(tc.host), "/oauth/google"))
		})
	}
	t.Run("without a request the server address is used", func(t *testing.T) {
		t.Setenv("OAUTH_REDIRECT_ORIGINS", "https://example.com")
		assert.Equal(t, "https://api.example.com/oauth/oidc", RedirectURI(nil, "/oauth/oidc"))
	})
}

// A sign-in started on a listed origin other than the server address exchanges
// its code with the redirect_uri the browser was sent back to.
func TestGenericProviderExchangesTheCodeForTheCallbackOrigin(t *testing.T) {
	useServerAddress(t, "https://api.example.com")
	t.Setenv("OAUTH_REDIRECT_ORIGINS", "https://example.com,https://api.example.com")
	forms := make(chan url.Values, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err == nil {
			forms <- r.PostForm
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"provider-token","token_type":"Bearer"}`))
	}))
	defer server.Close()
	provider := NewGenericOAuthProvider(&model.CustomOAuthProvider{
		Name:          "Google",
		Slug:          "google",
		ClientId:      "client-id",
		ClientSecret:  "client-secret",
		TokenEndpoint: server.URL,
		AuthStyle:     AuthStyleInParams,
	})

	token, err := provider.ExchangeToken(context.Background(), "abc", callbackContext("example.com"))

	require.NoError(t, err)
	assert.Equal(t, "provider-token", token.AccessToken)
	require.Len(t, forms, 1)
	form := <-forms
	assert.Equal(t, "https://example.com/oauth/google", form.Get("redirect_uri"))
	assert.Equal(t, "abc", form.Get("code"))
}
