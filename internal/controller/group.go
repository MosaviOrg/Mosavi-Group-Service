package controller

import (
	"errors"

	"github.com/gin-gonic/gin"
	"go.uber.org/fx"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/req"
	_ "github.com/MosaviOrg/Mosavi-Group-Service/internal/model/res"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/xerror"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/log"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/repo"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/server/http/middlewares"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/service"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/util/request"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/util/response"
)

type Group struct {
	fx.In

	GroupService  *service.GroupService
	GroupRepo     *repo.GroupRepo
	Route         *gin.RouterGroup `name:"api-v1"`
	InternalRoute *gin.RouterGroup `name:"internal-api-v1"`
	Config        model.Env
}

func RegisterGroup(c Group) {
	// The BusinessValidate middleware is already configured for the route group in router/groups.go
	u := c.Route.Group(constants.RouteGroupRootPathGroup)

	u.POST(constants.RouteGroupRootSubPathCreate, c.CreateGroup)
	u.POST(constants.RouteGroupRootSubPathUpgrade, c.UpgradeGroups)
	u.POST(constants.RouteGroupRootSubPathUpdateMetadata,
		middlewares.ValidatePathParams(constants.ParamGroupID),
		c.UpdateMetadata)
}

// CreateGroup godoc
// The annotation values are kept in line with the constants.Swagger* constants; update both together
// @Summary Create group
// @Description Create a new group
// @Tags Group
// @Accept json
// @Produce json
// @Param data body req.PostCreateGroupParams true "Create group parameters"
// @Success 0 {object} res.Result[res.PostCreateGroupResponseData] "success"
// @Failure 6400 {object} map[string]interface{} "invalid request parameters"
// @Failure 6501 {object} map[string]interface{} "internal server error"
// @Router /v1/groups/create [post]
func (c *Group) CreateGroup(ctx *gin.Context) {
	// Create the API context (parses User-Agent and Headers automatically)
	apiCtx := apicontext.NewApiContext(ctx)
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	logger.Debugf("%s CreateGroup - start handling create group request, Method: %s, Path: %s",
		constants.LogPrefixController, ctx.Request.Method, ctx.Request.URL.Path)

	// Parse the request parameters
	bodyData, err := request.BodyParse[req.PostCreateGroupParams](ctx)
	if err != nil {
		response.LogError(logger, err, "%s CreateGroup - failed to parse request parameters", constants.LogPrefixController)
		response.Error(ctx, err)
		return
	}

	logger.Debugf("%s CreateGroup - request parameters: %s", constants.LogPrefixController, summarizeCreateGroupParams(bodyData))

	// Call the Service layer (apiCtx carries all required information)
	result, err := c.GroupService.CreateGroup(apiCtx, bodyData)
	if err != nil {
		response.LogError(logger, err, "%s CreateGroup - failed to create group", constants.LogPrefixController)
		response.Error(ctx, err)
		return
	}

	logger.Infof("%s CreateGroup - group created, %s", constants.LogPrefixController, summarizeCreateGroupResult(result))
	response.Success(ctx, result)
}

// UpdateMetadata godoc
// @Summary Update group metadata
// @Description Update the group's metadata
// @Tags Group
// @Accept json
// @Produce json
// @Param groupId path string true "Group ID"
// @Param pubkey header string true "Operator public key"
// @Param data body req.PostUpdateMetadataParams true "Update metadata parameters"
// @Success 0 {object} res.Result[res.PostUpdateMetadataResponseData] "success"
// @Failure 6400 {object} map[string]interface{} "invalid request parameters"
// @Failure 6501 {object} map[string]interface{} "internal server error"
// @Failure 6601 {object} map[string]interface{} "group not found"
// @Router /v1/groups/{groupId}/metadata/update [post]
func (c *Group) UpdateMetadata(ctx *gin.Context) {
	// Create the API context
	apiCtx := apicontext.NewApiContext(ctx)

	// Create a logger with trace ID
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())
	logger.Debugf("%s UpdateMetadata - start handling update group metadata request, Method: %s, Path: %s",
		constants.LogPrefixController, ctx.Request.Method, ctx.Request.URL.Path)

	// Get the path parameters (already validated as non-empty by the ValidatePathParams middleware)
	groupID := ctx.Param(constants.ParamGroupID)

	// Parse the request body
	bodyData, err := request.BodyParse[req.PostUpdateMetadataParams](ctx)
	if err != nil {
		response.LogError(logger, err, "%s UpdateMetadata - failed to parse request parameters", constants.LogPrefixController)
		response.Error(ctx, err)
		return
	}
	pubkey := apiCtx.GetPubkey()

	logger.Debugf("%s UpdateMetadata - GroupID: %s, request parameters: %s", constants.LogPrefixController, groupID, summarizeUpdateMetadataParams(bodyData))

	// Call the Service layer
	result, err := c.GroupService.UpdateMetadata(apiCtx, groupID, bodyData, pubkey)
	if err != nil {
		var versionErr *xerror.VersionMismatchWithDataError
		if errors.As(err, &versionErr) {
			logger.Debugf("%s UpdateMetadata - version mismatch, GroupID: %s, Data: %+v",
				constants.LogPrefixController, groupID, versionErr.Data)
			response.ErrorWithData(ctx, versionErr.Code, versionErr.Msg, response.BuildVersionMismatchResponseData(groupID, versionErr.Data))
			return
		}
		response.LogError(logger, err, "%s UpdateMetadata - failed to update group metadata, GroupID: %s", constants.LogPrefixController, groupID)
		response.Error(ctx, err)
		return
	}

	logger.Infof("%s UpdateMetadata - group metadata updated, %s", constants.LogPrefixController, summarizeUpdateMetadataResult(result))
	response.Success(ctx, result)
}

// UpgradeGroups godoc
// @Summary Group upgrade
// @Description Upload group metadata in batch and fill in the seed
// @Tags Group
// @Accept json
// @Produce json
// @Param data body req.PostGroupUpgradeParams true "Group upgrade parameters"
// @Success 0 {object} res.Result[res.PostGroupUpgradeResponseData] "success"
// @Failure 6400 {object} map[string]interface{} "invalid request parameters"
// @Failure 6501 {object} map[string]interface{} "internal server error"
// @Router /v1/groups/upgrade [post]
func (c *Group) UpgradeGroups(ctx *gin.Context) {
	apiCtx := apicontext.NewApiContext(ctx)
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	logger.Debugf("%s UpgradeGroups - start handling group upgrade request, Method: %s, Path: %s",
		constants.LogPrefixController, ctx.Request.Method, ctx.Request.URL.Path)

	bodyData, err := request.BodyParse[req.PostGroupUpgradeParams](ctx)
	if err != nil {
		response.LogError(logger, err, "%s UpgradeGroups - failed to parse request parameters", constants.LogPrefixController)
		response.Error(ctx, err)
		return
	}

	result, err := c.GroupService.UpgradeGroups(apiCtx, bodyData)
	if err != nil {
		response.LogError(logger, err, "%s UpgradeGroups - upgrade failed", constants.LogPrefixController)
		response.Error(ctx, err)
		return
	}

	logger.Infof("%s UpgradeGroups - groups upgraded, %s", constants.LogPrefixController, summarizeUpgradeGroupsResult(result))
	response.Success(ctx, result)
}
