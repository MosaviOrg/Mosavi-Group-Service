package router

import (
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/server/http/middlewares"
	"github.com/gin-gonic/gin"
	"go.uber.org/fx"
)

type RouteGroups struct {
	fx.Out

	APIV1 *gin.RouterGroup `name:"api-v1"`
	APIV2 *gin.RouterGroup `name:"api-v2"`

	InternalAPIV1 *gin.RouterGroup `name:"internal-api-v1"`
}

func CreateGroups(engine *gin.Engine, config model.Env) RouteGroups {
	// Create the V1 route group and add the business validation middleware
	apiV1 := engine.Group(constants.APIV1Prefix)
	apiV1.Use(middlewares.BusinessValidate())                                // V1 endpoints need Pubkey validation
	apiV1.Use(middlewares.EncryptMiddleware(config.Basic.MosaviServiceNesc)) // encrypted transport

	// Create the V2 route group and add the business validation middleware
	apiV2 := engine.Group(constants.APIV2Prefix)
	apiV2.Use(middlewares.BusinessValidate()) // V2 endpoints need Pubkey validation

	// Create the internal API route group (whether validation is needed depends on requirements)
	internalAPIV1 := engine.Group(constants.InternalAPIV1Prefix)
	// internalAPIV1.Use(middlewares.BusinessValidate()) // internal endpoints may not need Pubkey validation

	return RouteGroups{
		APIV1:         apiV1,
		APIV2:         apiV2,
		InternalAPIV1: internalAPIV1,
	}
}
