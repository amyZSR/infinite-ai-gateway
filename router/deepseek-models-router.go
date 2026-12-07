package router

import (
	"net/http"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/controller"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
)

// SetDeepSeekModelsRouter serves /models, which is both the console's Models
// page and the address where DeepSeek's own clients, such as DeepSeek
// Harness, read the model list. While the DeepSeek format is turned on in the
// model list settings, a request with an API key gets the list in that
// format. Any other request gets the console as before: the page itself, or a
// redirect when the console is served from FRONTEND_BASE_URL. Every request
// counts against the web rate limit, as the console's pages do.
func SetDeepSeekModelsRouter(router *gin.Engine, assets WebAssets, frontendBaseUrl string) {
	router.GET("/models",
		middleware.GlobalWebRateLimit(common.EmbedFolder(assets.BuildFS, "web/dist")),
		func(c *gin.Context) {
			authorization := c.GetHeader("Authorization")
			anthropicKey := c.GetHeader("x-api-key")
			if (authorization != "" || anthropicKey != "") && operation_setting.GetModelListSetting().DeepSeekNativeEnabled {
				// TokenAuth reads x-api-key only on /v1/messages and /v1/models.
				if authorization == "" {
					c.Request.Header.Set("Authorization", "Bearer "+anthropicKey)
				}
				c.Set(middleware.RouteTagKey, "relay")
				return
			}
			c.Set(middleware.RouteTagKey, "web")
			if frontendBaseUrl != "" {
				c.Redirect(http.StatusMovedPermanently, frontendBaseUrl+c.Request.RequestURI)
			} else {
				c.Header("Cache-Control", "no-cache")
				c.Data(http.StatusOK, "text/html; charset=utf-8", assets.IndexPage)
			}
			c.Abort()
		},
		middleware.TokenAuth(),
		func(c *gin.Context) {
			controller.ListModels(c, controller.ModelListTypeDeepSeek)
		},
	)
}
