package http

// Main Swagger API configuration
// Note: these comment values are kept in line with the constants.SwaggerXxx constants
// When changing them, update internal/constants/swagger_constants.go as well

// @title Mosavi Group Service API
// @version 1.0
// @description Mosavi group service API documentation
// @termsOfService http://swagger.io/terms/

// @contact.name API Support
// @contact.email dev@example.com

// @license.name AGPL-3.0
// @license.url https://www.gnu.org/licenses/agpl-3.0.html

// @BasePath /
// @schemes http https

import (
	"fmt"
	"net/http"

	"github.com/gin-contrib/cors"
	"github.com/gin-contrib/gzip"
	"github.com/gin-contrib/requestid"
	"github.com/gin-gonic/gin"
	swaggerFiles "github.com/swaggo/files"
	ginSwagger "github.com/swaggo/gin-swagger"

	"github.com/MosaviOrg/Mosavi-Group-Service/docs"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/log"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/server/http/middlewares"
)

func Create(config model.Env) *gin.Engine {
	corsConfig := cors.New(cors.Config{
		AllowOrigins: []string{constants.CORSAllowAllOrigins},
		AllowMethods: []string{
			constants.MethodGET,
			constants.MethodPost,
			constants.MethodPut,
			constants.MethodPatch,
			constants.MethodDelete,
			constants.MethodOptions,
		},
		AllowHeaders: []string{
			constants.HeaderAuthorization,
			constants.HeaderOrigin,
			constants.HeaderContentType,
			constants.HeaderAccept,
			constants.HeaderPubkey,
			constants.HeaderCustom,
			constants.HeaderContentEK,
		},
		ExposeHeaders:    []string{constants.HeaderContentLength, constants.HeaderContentEK},
		AllowCredentials: true,
		MaxAge:           constants.CORSMaxAge,
	})
	gin.SetMode(getGinMode(config.Basic.Env))
	// gin.Default() installs gin.Logger() (prints client IP and query string) and gin.Recovery() (dumps request headers),
	// so use gin.New() with a recovery handler that logs only the panic value and the stack; requests are logged by RequestLogger.
	engine := gin.New()
	engine.Use(gin.CustomRecoveryWithWriter(nil, recoverHandler))

	// Global middlewares (executed in order)
	engine.Use(middlewares.RequestLogger())        // 1. request logging
	engine.Use(corsConfig)                         // 2. CORS
	engine.Use(requestid.New())                    // 3. Request ID
	engine.Use(middlewares.SkipGzipForEncrypt())   // 4a. encrypted requests skip Gzip (must come before Gzip)
	engine.Use(gzip.Gzip(gzip.DefaultCompression)) // 4b. Gzip compression

	// 5. request body size limit (Basic.MaxRequestBodyBytes), before any middleware or handler reads the body
	engine.Use(middlewares.BodyLimit(config.Basic.GetMaxRequestBodyBytes()))
	// Note: BusinessValidate should not be used globally; add it to the route groups that need it

	// Configure Swagger
	docs.SwaggerInfo.Title = constants.SwaggerTitle
	docs.SwaggerInfo.Description = constants.SwaggerDescription
	docs.SwaggerInfo.Version = constants.SwaggerVersion
	docs.SwaggerInfo.Host = config.Basic.HttpAddress
	docs.SwaggerInfo.BasePath = constants.SwaggerBasePath
	docs.SwaggerInfo.Schemes = constants.SwaggerSchemes

	// Swagger UI path
	engine.GET(constants.SwaggerUIPath, ginSwagger.WrapHandler(swaggerFiles.Handler))

	// Health checks are not logged (one line per probe would be noise)
	engine.GET(constants.HealthCheckPath, func(c *gin.Context) {
		c.String(http.StatusOK, constants.HealthCheckOK)
	})
	return engine
}

// recoverHandler logs a panic of a request handler at ERROR with its stack and answers 500; the process keeps running.
// Only the route template is logged (no ids, query string or body).
func recoverHandler(c *gin.Context, recovered interface{}) {
	apiCtx := apicontext.NewApiContext(c)
	log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId()).
		Recovered("http handler "+c.Request.Method+" "+c.FullPath(), recovered)
	c.AbortWithStatus(http.StatusInternalServerError)
}

func getGinMode(env string) string {
	switch env {
	case gin.ReleaseMode, fmt.Sprintf("%s%s", gin.ReleaseMode, constants.TaskSuffix):
		return gin.ReleaseMode
	case gin.TestMode, fmt.Sprintf("%s%s", gin.TestMode, constants.TaskSuffix):
		return gin.TestMode
	default:
		return gin.DebugMode
	}
}
