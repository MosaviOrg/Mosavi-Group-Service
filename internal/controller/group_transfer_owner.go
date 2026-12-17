package controller

import (
	"errors"

	"github.com/gin-gonic/gin"
	"go.uber.org/fx"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/req"
	_ "github.com/MosaviOrg/Mosavi-Group-Service/internal/model/res" // used for the Swagger documentation
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/xerror"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/log"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/server/http/middlewares"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/service"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/util/request"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/util/response"
)

// GroupTransferOwner is the controller for group owner transfer
type GroupTransferOwner struct {
	fx.In

	GroupOwnerTransferService *service.GroupOwnerTransferService
	Route                     *gin.RouterGroup `name:"api-v1"`
	Config                    model.Env
}

// RegisterGroupTransferOwner registers the group owner transfer routes
func RegisterGroupTransferOwner(c GroupTransferOwner) {
	// The BusinessValidate middleware is already configured for the route group in router/groups.go
	u := c.Route.Group(constants.RouteGroupRootPathGroup)

	// Group transfer request endpoint
	u.POST(constants.RouteGroupRootSubPathOwnerTransferReq,
		middlewares.ValidatePathParams(constants.ParamGroupID),
		c.RequestOwnerTransfer)

	// Endpoint for the transferee to handle the transfer request
	u.POST(constants.RouteGroupRootSubPathOwnerTransferHandle,
		middlewares.ValidatePathParams(constants.ParamGroupID, constants.ParamApplyID),
		c.HandleOwnerTransfer)
}

// RequestOwnerTransfer godoc
// @Summary Group transfer request
// @Description The current group owner initiates a group transfer request
// @Tags Group Owner Transfer
// @Accept json
// @Produce json
// @Param group_id path string true "Group ID"
// @Param pubkey header string true "Group owner public key"
// @Param data body req.PostOwnerTransferRequestParams true "Group transfer request parameters"
// @Success 0 {object} res.Result[res.PostOwnerTransferRequestResponseData] "success"
// @Failure 6400 {object} map[string]interface{} "invalid request parameters"
// @Failure 6406 {object} map[string]interface{} "invalid path param"
// @Failure 6501 {object} map[string]interface{} "internal server error"
// @Failure 6601 {object} map[string]interface{} "group not found"
// @Router /v1/groups/{group_id}/owner/change [post]
func (c *GroupTransferOwner) RequestOwnerTransfer(ctx *gin.Context) {
	// Create API context
	apiCtx := apicontext.NewApiContext(ctx)
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	logger.Debugf("%s RequestOwnerTransfer - Start processing owner transfer request, Method: %s, Path: %s",
		constants.LogPrefixController, ctx.Request.Method, ctx.Request.URL.Path)

	// Get path parameters
	groupID := ctx.Param(constants.ParamGroupID)
	if groupID == "" {
		logger.Debugf("%s RequestOwnerTransfer - Missing group_id parameter", constants.LogPrefixController)
		response.Error(ctx, nil)
		return
	}

	// Parse request body
	bodyData, err := request.BodyParse[req.PostOwnerTransferRequestParams](ctx)
	if err != nil {
		response.LogError(logger, err, "%s RequestOwnerTransfer - Failed to parse request parameters", constants.LogPrefixController)
		response.Error(ctx, err)
		return
	}

	logger.Debugf("%s RequestOwnerTransfer - GroupID: %s, Params: %s",
		constants.LogPrefixController, groupID, summarizeOwnerTransferRequestParams(bodyData))

	// Call Service layer
	result, err := c.GroupOwnerTransferService.RequestOwnerTransfer(apiCtx, groupID, bodyData)
	if err != nil {
		var versionErr *xerror.VersionMismatchWithDataError
		if errors.As(err, &versionErr) {
			logger.Debugf("%s RequestOwnerTransfer - version mismatch, GroupID: %s, Data: %+v",
				constants.LogPrefixController, groupID, versionErr.Data)
			response.ErrorWithData(ctx, versionErr.Code, versionErr.Msg, response.BuildVersionMismatchResponseData(groupID, versionErr.Data))
			return
		}
		response.LogError(logger, err, "%s RequestOwnerTransfer - Transfer request failed, GroupID: %s", constants.LogPrefixController, groupID)
		response.Error(ctx, err)
		return
	}

	logger.Infof("%s RequestOwnerTransfer - Transfer request successful, %s", constants.LogPrefixController, summarizeOwnerTransferRequestResult(result))
	response.Success(ctx, result)
}

// HandleOwnerTransfer godoc
// @Summary Transferee handles transfer request
// @Description The transferee accepts or rejects the group ownership transfer
// @Tags Group Owner Transfer
// @Accept json
// @Produce json
// @Param group_id path string true "Group ID"
// @Param apply_id path string true "Request ID"
// @Param pubkey header string true "Transferee public key"
// @Param data body req.PostOwnerTransferHandleParams true "Handle transfer request parameters"
// @Success 0 {object} res.Result[res.PostOwnerTransferHandleResponseData] "success"
// @Failure 6400 {object} map[string]interface{} "invalid request parameters"
// @Failure 6406 {object} map[string]interface{} "invalid path param"
// @Failure 6501 {object} map[string]interface{} "internal server error"
// @Failure 6601 {object} map[string]interface{} "group not found"
// @Router /v1/groups/{group_id}/owner/change/{apply_id} [post]
func (c *GroupTransferOwner) HandleOwnerTransfer(ctx *gin.Context) {
	// Create API context
	apiCtx := apicontext.NewApiContext(ctx)
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	logger.Debugf("%s HandleOwnerTransfer - Start processing transfer request, Method: %s, Path: %s",
		constants.LogPrefixController, ctx.Request.Method, ctx.Request.URL.Path)

	// Get path parameters
	groupID := ctx.Param(constants.ParamGroupID)
	if groupID == "" {
		logger.Debugf("%s HandleOwnerTransfer - Missing group_id parameter", constants.LogPrefixController)
		response.Error(ctx, nil)
		return
	}

	applyIDStr := ctx.Param(constants.ParamApplyID)
	if applyIDStr == "" {
		logger.Debugf("%s HandleOwnerTransfer - Missing apply_id parameter", constants.LogPrefixController)
		response.Error(ctx, nil)
		return
	}

	applyID := applyIDStr

	// Parse request body
	bodyData, err := request.BodyParse[req.PostOwnerTransferHandleParams](ctx)
	if err != nil {
		response.LogError(logger, err, "%s HandleOwnerTransfer - Failed to parse request parameters", constants.LogPrefixController)
		response.Error(ctx, err)
		return
	}

	logger.Debugf("%s HandleOwnerTransfer - GroupID: %s, ApplyID: %s, Params: %s",
		constants.LogPrefixController, groupID, applyID, summarizeOwnerTransferHandleParams(bodyData))

	// Call Service layer
	result, err := c.GroupOwnerTransferService.HandleOwnerTransfer(apiCtx, groupID, applyID, bodyData)
	if err != nil {
		var versionErr *xerror.VersionMismatchWithDataError
		if errors.As(err, &versionErr) {
			logger.Debugf("%s HandleOwnerTransfer - version mismatch, GroupID: %s, Data: %+v",
				constants.LogPrefixController, groupID, versionErr.Data)
			response.ErrorWithData(ctx, versionErr.Code, versionErr.Msg, response.BuildVersionMismatchResponseData(groupID, versionErr.Data))
			return
		}
		response.LogError(logger, err, "%s HandleOwnerTransfer - Handle transfer request failed, GroupID: %s", constants.LogPrefixController, groupID)
		response.Error(ctx, err)
		return
	}

	logger.Infof("%s HandleOwnerTransfer - Handle transfer request successful, GroupID: %s, ApplyID: %s", constants.LogPrefixController, groupID, applyID)
	response.Success(ctx, result)
}
