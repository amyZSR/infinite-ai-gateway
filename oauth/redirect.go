package oauth

import (
	"net/url"
	"os"
	"strings"

	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
)

// RedirectURI returns the redirect_uri that a token request has to repeat.
// The console builds the authorization request from the address of the page
// the sign-in started on, and the provider sends the browser back to that same
// origin, whose page then calls the callback API. So when the site is served on
// more than one origin, the callback's Host names the origin to repeat.
//
// The Host header comes from the client, so it only counts when it exactly
// matches one of the origins listed in OAUTH_REDIRECT_ORIGINS (comma
// separated, for example "https://example.com,https://api.example.com").
// Any other request uses ServerAddress, as before. The provider still accepts
// only redirect URIs registered with it.
func RedirectURI(c *gin.Context, path string) string {
	if c != nil && c.Request != nil {
		host := strings.ToLower(c.Request.Host)
		for entry := range strings.SplitSeq(os.Getenv("OAUTH_REDIRECT_ORIGINS"), ",") {
			// An entry is an origin as browsers write it: a scheme and a host,
			// with no path, query, fragment or credentials.
			origin, err := url.Parse(strings.TrimSpace(entry))
			if err != nil || origin.User != nil || origin.RawQuery != "" || origin.Fragment != "" ||
				(origin.Path != "" && origin.Path != "/") {
				continue
			}
			scheme, originHost := strings.ToLower(origin.Scheme), strings.ToLower(origin.Host)
			if scheme != "https" && scheme != "http" {
				continue
			}
			// Browsers leave the default port out of an origin.
			if port := origin.Port(); (scheme == "https" && port == "443") || (scheme == "http" && port == "80") {
				originHost = strings.TrimSuffix(originHost, ":"+port)
			}
			if originHost != "" && originHost == host {
				return scheme + "://" + originHost + path
			}
		}
	}
	return strings.TrimSuffix(system_setting.ServerAddress, "/") + path
}
