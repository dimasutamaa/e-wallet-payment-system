package gateway

import (
	"api-gateway/internal/utils"
	"net/http"
	"net/http/httputil"
	"net/url"

	"github.com/gin-gonic/gin"
)

func NewProxy(target string) gin.HandlerFunc {
	targetURL, err := url.Parse(target)
	if err != nil {
		panic(err)
	}

	proxy := httputil.NewSingleHostReverseProxy(targetURL)

	proxy.ErrorHandler = func(w http.ResponseWriter, r *http.Request, err error) {
		w.WriteHeader(http.StatusBadGateway)
		w.Write([]byte("Backend service unavailable"))
	}

	stripPrefix := http.StripPrefix("/api/v1", proxy)

	return func(c *gin.Context) {
		if value, exists := c.Get("claims"); exists {
			claims := value.(*utils.Claims)

			c.Request.Header.Set("X-User-ID", claims.UserID)

			if forwardTokenID, _ := c.Get("forwardTokenID"); forwardTokenID == true {
				c.Request.Header.Set("X-Token-ID", claims.TokenID)
			}
		}

		stripPrefix.ServeHTTP(c.Writer, c.Request)
	}
}
