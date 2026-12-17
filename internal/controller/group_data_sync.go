package controller

import (
	"errors"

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
	"github.com/gin-gonic/gin"
	"go.uber.org/fx"
)

// GroupDataSync is the controller for group data synchronization
type GroupDataSync struct {
	fx.In

	GroupSyncGenkeyService      *service.GroupSyncGenkeyService
	GroupSyncMetadataService    *service.GroupSyncMetadataService
	GroupSyncMemberService      *service.GroupSyncMemberService
	GroupService                *service.GroupService
	GroupDecryptionErrorService *service.GroupDecryptionErrorService
	Route                       *gin.RouterGroup `name:"api-v1"`
	Config                      model.Env
}

// RegisterGroupDataSync registers the group data synchronization routes
func RegisterGroupDataSync(c GroupDataSync) {
	// Group data synchronization endpoints
	u := c.Route.Group(constants.RouteGroupRootPathGroup)

	// Group data synchronization endpoints
	u.POST(constants.RouteGroupRootSubPathGenkeyList, c.GetGenkeyList)
	u.POST(constants.RouteGroupRootSubPathMetadataList, c.GetMetadataList)
	u.POST(constants.RouteGroupRootSubPathGroupMemberList, c.GetGroupMemberList)
	u.POST(constants.RouteGroupRootSubPathGroupSync,
		middlewares.ValidatePathParams(constants.ParamGroupID),
		c.SyncGroupByVersion)

	// Latest GenKey of the user's non-upgraded groups
	u.GET(constants.RouteGroupRootSubPathLatestGenkeyList, c.GetLatestGenkeyList)

	// Genkey update (POST request)
	u.POST(constants.RouteGroupRootSubPathGenkeyUpdate,
		middlewares.ValidatePathParams(constants.ParamGroupID),
		c.PostGenkeyUpdate)

	// Decryption error report
	u.POST(constants.RouteGroupRootSubPathDecryptionErrorReport, c.PostDecryptionErrorReport)
}

// GetGenkeyList godoc
// @Summary Get group key list
// @Description Get the user's group key list page by page, with differential update and cache support
// @Tags GroupDataSync
// @Accept json
// @Produce json
// @Param requestId query string true "Request ID" example("xxx-aaa-yyy")
// @Param index query string false "Pagination index (used for subsequent pages)" example("")
// @Param data body req.GenkeyListBodyParams false "Group list (required on the first request, may be empty when paging)"
// @Success 0 {object} res.Result[res.GenkeyListResponse] "success"
// @Failure 6400 {object} map[string]interface{} "invalid request parameters"
// @Failure 6501 {object} map[string]interface{} "internal server error"
// @Router /v1/groups/genkey/list [post]
func (c GroupDataSync) GetGenkeyList(ctx *gin.Context) {
	apiCtx := apicontext.NewApiContext(ctx)
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	logger.Debugf("%s GetGenkeyList - start handling group key list request, Method: %s, Path: %s",
		constants.LogPrefixController, ctx.Request.Method, ctx.Request.URL.Path)

	// Parse the queryString parameters
	queryParams, err := request.QueryParse[req.GenkeyListQueryParams](ctx)
	if err != nil {
		response.LogError(logger, err, "%s GetGenkeyList - failed to parse query parameters", constants.LogPrefixController)
		response.Error(ctx, err)
		return
	}

	bodyParams, err := request.BodyParse[req.GenkeyListBodyParams](ctx)
	if err != nil {
		response.LogError(logger, err, "%s GetGenkeyList - failed to parse request body parameters", constants.LogPrefixController)
		response.Error(ctx, err)
		return
	}

	// Combine into the full parameter struct (compatible with the existing Service interface)
	params := req.PostGenkeyListParams{
		RequestID: queryParams.RequestID,
		Index:     queryParams.Index,
		GroupList: bodyParams.GroupList,
	}

	logger.Debugf("%s GetGenkeyList - request parameters: RequestID=%s, Index=%v, GroupListCount=%d",
		constants.LogPrefixController, params.RequestID, params.Index, len(params.GroupList))

	// Call the Service layer
	result, err := c.GroupSyncGenkeyService.GetGenkeyList(apiCtx, params)
	if err != nil {
		response.LogError(logger, err, "%s GetGenkeyList - failed to get group key list", constants.LogPrefixController)
		response.Error(ctx, err)
		return
	}

	logger.Debugf("%s GetGenkeyList - got group key list, GenkeyCount=%d, HasMore=%t",
		constants.LogPrefixController, len(result.GenkeyList), result.Index != nil)
	response.Success(ctx, result)
}

// GetMetadataList godoc
// @Summary Get group metadata list
// @Description Get the user's group metadata list page by page, with differential update and cache support
// @Tags GroupDataSync
// @Accept json
// @Produce json
// @Param requestId query string true "Request ID" example("xxx-aaa-yyy")
// @Param index query string false "Pagination index (used for subsequent pages)" example("")
// @Param data body req.MetadataListBodyParams false "Group list (required on the first request, may be empty when paging)"
// @Success 0 {object} res.Result[res.MetadataListResponse] "success"
// @Failure 6400 {object} map[string]interface{} "invalid request parameters"
// @Failure 6501 {object} map[string]interface{} "internal server error"
// @Router /v1/groups/metadata/list [post]
func (c GroupDataSync) GetMetadataList(ctx *gin.Context) {
	apiCtx := apicontext.NewApiContext(ctx)
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	logger.Debugf("%s GetMetadataList - start handling group metadata list request, Method: %s, Path: %s",
		constants.LogPrefixController, ctx.Request.Method, ctx.Request.URL.Path)

	queryParams, err := request.QueryParse[req.MetadataListQueryParams](ctx)
	if err != nil {
		response.LogError(logger, err, "%s GetMetadataList - failed to parse query parameters", constants.LogPrefixController)
		response.Error(ctx, err)
		return
	}

	bodyParams, err := request.BodyParse[req.MetadataListBodyParams](ctx)
	if err != nil {
		response.LogError(logger, err, "%s GetMetadataList - failed to parse request body parameters", constants.LogPrefixController)
		response.Error(ctx, err)
		return
	}

	// Combine into the full parameter struct (compatible with the existing Service interface)
	params := req.PostMetadataListParams{
		RequestID: queryParams.RequestID,
		Index:     queryParams.Index,
		GroupList: bodyParams.GroupList,
	}

	logger.Debugf("%s GetMetadataList - request parameters: RequestID=%s, Index=%v, GroupListCount=%d",
		constants.LogPrefixController, params.RequestID, params.Index, len(params.GroupList))

	// Call the Service layer
	result, err := c.GroupSyncMetadataService.GetMetadataList(apiCtx, params)
	if err != nil {
		response.LogError(logger, err, "%s GetMetadataList - failed to get group metadata list", constants.LogPrefixController)
		response.Error(ctx, err)
		return
	}

	logger.Debugf("%s GetMetadataList - got group metadata list, MetadataCount=%d, HasMore=%t",
		constants.LogPrefixController, len(result.MetadataList), result.Index != nil)
	response.Success(ctx, result)
}

// GetGroupMemberList godoc
// @Summary Get group member list
// @Description Get the user's group member list page by page, with differential update and cache support
// @Tags GroupDataSync
// @Accept json
// @Produce json
// @Param requestId query string true "Request ID" example("xxx-aaa-yyy")
// @Param index query string false "Pagination index (used for subsequent pages)" example("")
// @Param data body req.GroupMemberListBodyParams false "Group list (required on the first request, may be empty when paging)"
// @Success 0 {object} res.Result[res.GroupMemberListResponse] "success"
// @Failure 6400 {object} map[string]interface{} "invalid request parameters"
// @Failure 6501 {object} map[string]interface{} "internal server error"
// @Router /v1/groups/member/list [post]
func (c GroupDataSync) GetGroupMemberList(ctx *gin.Context) {
	apiCtx := apicontext.NewApiContext(ctx)
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	logger.Debugf("%s GetGroupMemberList - start handling group member list request, Method: %s, Path: %s",
		constants.LogPrefixController, ctx.Request.Method, ctx.Request.URL.Path)

	queryParams, err := request.QueryParse[req.GroupMemberListQueryParams](ctx)
	if err != nil {
		response.LogError(logger, err, "%s GetGroupMemberList - failed to parse query parameters", constants.LogPrefixController)
		response.Error(ctx, err)
		return
	}

	bodyParams, err := request.BodyParse[req.GroupMemberListBodyParams](ctx)
	if err != nil {
		response.LogError(logger, err, "%s GetGroupMemberList - failed to parse request body parameters", constants.LogPrefixController)
		response.Error(ctx, err)
		return
	}

	// Combine into the full parameter struct
	params := req.PostGroupMemberListParams{
		RequestID: queryParams.RequestID,
		Index:     queryParams.Index,
		GroupList: bodyParams.GroupList,
	}

	logger.Debugf("%s GetGroupMemberList - request parameters: RequestID=%s, Index=%v, GroupListCount=%d",
		constants.LogPrefixController, params.RequestID, params.Index, len(params.GroupList))

	// Call the Service layer
	result, err := c.GroupSyncMemberService.GetGroupMemberList(apiCtx, params)
	if err != nil {
		response.LogError(logger, err, "%s GetGroupMemberList - failed to get group member list", constants.LogPrefixController)
		response.Error(ctx, err)
		return
	}

	logger.Debugf("%s GetGroupMemberList - got group member list, MemberChangeCount=%d, HasMore=%t",
		constants.LogPrefixController, len(result.MemberList), result.Index != nil)
	response.Success(ctx, result)
}

// SyncGroupByVersion godoc
// @Summary Sync single-group data when versions do not match
// @Description Return the genkey, metadata and member difference data of a single group on demand, based on the client version numbers
// @Tags GroupDataSync
// @Accept json
// @Produce json
// @Param group_id path string true "Group ID"
// @Param body body req.PostGroupSyncParams true "Client version numbers"
// @Success 0 {object} res.Result[res.GroupSyncResponseData] "success"
// @Failure 6400 {object} map[string]interface{} "invalid request parameters"
// @Failure 6601 {object} map[string]interface{} "group not found"
// @Failure 6604 {object} map[string]interface{} "permission denied"
// @Failure 6501 {object} map[string]interface{} "internal server error"
// @Router /v1/groups/{group_id}/sync [post]
func (c GroupDataSync) SyncGroupByVersion(ctx *gin.Context) {
	apiCtx := apicontext.NewApiContext(ctx)
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	logger.Debugf("%s SyncGroupByVersion - start handling single-group sync request, Method: %s, Path: %s",
		constants.LogPrefixController, ctx.Request.Method, ctx.Request.URL.Path)

	groupID := ctx.Param(constants.ParamGroupID)

	params, err := request.BodyParse[req.PostGroupSyncParams](ctx)
	if err != nil {
		response.LogError(logger, err, "%s SyncGroupByVersion - failed to parse request body parameters", constants.LogPrefixController)
		response.Error(ctx, err)
		return
	}

	result, err := c.GroupSyncGenkeyService.SyncGroupByVersion(apiCtx, groupID, params)
	if err != nil {
		response.LogError(logger, err, "%s SyncGroupByVersion - single-group sync failed, GroupID: %s", constants.LogPrefixController, groupID)
		response.Error(ctx, err)
		return
	}

	logger.Debugf("%s SyncGroupByVersion - single-group sync succeeded, GroupID=%s", constants.LogPrefixController, groupID)
	response.Success(ctx, result)
}

// GetLatestGenkeyList godoc
// @Summary Get the latest GenKey of the user's non-upgraded groups
// @Description Get all groups the user belongs to from the pubkey in the header, and return the encrypted_key data of the highest generation (ver) from group_gen_keys
// @Tags GroupDataSync
// @Accept json
// @Produce json
// @Param requestId query string true "Request ID" example("xxx-aaa-yyy")
// @Param index query string false "Pagination index (used for subsequent pages)" example("")
// @Success 0 {object} res.Result[res.LatestGenkeyListResponse] "success"
// @Failure 6400 {object} map[string]interface{} "invalid request parameters"
// @Failure 6501 {object} map[string]interface{} "internal server error"
// @Router /v1/groups/latestGenkey/list [get]
func (c GroupDataSync) GetLatestGenkeyList(ctx *gin.Context) {
	apiCtx := apicontext.NewApiContext(ctx)
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	logger.Debugf("%s GetLatestGenkeyList - start handling the user's latest GenKey request, Method: %s, Path: %s",
		constants.LogPrefixController, ctx.Request.Method, ctx.Request.URL.Path)

	// Call the Service layer
	result, err := c.GroupSyncGenkeyService.GetLatestGenkeyList(apiCtx)
	if err != nil {
		response.LogError(logger, err, "%s GetLatestGenkeyList - failed to get the user's latest GenKey", constants.LogPrefixController)
		response.Error(ctx, err)
		return
	}

	logger.Debugf("%s GetLatestGenkeyList - got the user's latest GenKey, GenkeyCount=%d",
		constants.LogPrefixController, len(result.GenkeyList))
	response.Success(ctx, result)
}

// PostGenkeyUpdate godoc
// @Summary Genkey update
// @Description Update the group's genkey; similar to AddMember but without adding or removing members, only the genkey of all members is updated
// @Tags GroupDataSync
// @Accept json
// @Produce json
// @Param group_id path string true "Group ID"
// @Param body body req.PostGenkeyUpdateParams true "Genkey update parameters"
// @Success 0 {object} res.Result[res.PostGenkeyUpdateResponseData] "success"
// @Failure 6400 {object} map[string]interface{} "invalid request parameters"
// @Failure 6401 {object} map[string]interface{} "missing pubkey"
// @Failure 6403 {object} map[string]interface{} "permission denied"
// @Failure 6404 {object} map[string]interface{} "group not found"
// @Failure 6501 {object} map[string]interface{} "internal server error"
// @Router /v1/groups/{group_id}/genkey/update [post]
func (c GroupDataSync) PostGenkeyUpdate(ctx *gin.Context) {
	apiCtx := apicontext.NewApiContext(ctx)
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	logger.Debugf("%s PostGenkeyUpdate - start handling Genkey update request, Method: %s, Path: %s",
		constants.LogPrefixController, ctx.Request.Method, ctx.Request.URL.Path)

	groupId := ctx.Param(constants.ParamGroupID)
	params, err := request.BodyParse[req.PostGenkeyUpdateParams](ctx)
	if err != nil {
		response.LogError(logger, err, "%s PostGenkeyUpdate - failed to parse request body", constants.LogPrefixController)
		response.Error(ctx, err)
		return
	}

	logger.Debugf("%s PostGenkeyUpdate - request parameters: GroupID=%s, MemberGenkeyCount=%d",
		constants.LogPrefixController, groupId, len(params.MemberGenkeyList))

	// Call the Service layer (using GroupSyncGenkeyService)
	result, err := c.GroupSyncGenkeyService.GenkeyUpdate(apiCtx, groupId, params)
	if err != nil {
		var versionErr *xerror.VersionMismatchWithDataError
		if errors.As(err, &versionErr) {
			logger.Debugf("%s PostGenkeyUpdate - version mismatch, GroupID: %s, Data: %+v",
				constants.LogPrefixController, groupId, versionErr.Data)
			response.ErrorWithData(ctx, versionErr.Code, versionErr.Msg, response.BuildVersionMismatchResponseData(groupId, versionErr.Data))
			return
		}
		response.LogError(logger, err, "%s PostGenkeyUpdate - Genkey update failed, GroupID: %s", constants.LogPrefixController, groupId)
		response.Error(ctx, err)
		return
	}

	logger.Infof("%s PostGenkeyUpdate - Genkey updated, GroupID=%s", constants.LogPrefixController, groupId)
	response.Success(ctx, result)
}

// PostDecryptionErrorReport godoc
// @Summary Decryption error report
// @Description When the client fails to decrypt metadata or a genkey, it reports the error information for analysis and resolution
// @Tags GroupDataSync
// @Accept json
// @Produce json
// @Param body body req.PostDecryptionErrorReportParams true "Decryption error report parameters"
// @Success 0 {object} object{code=int,msg=string,data=object} "success"
// @Failure 6400 {object} map[string]interface{} "invalid request parameters"
// @Failure 6501 {object} map[string]interface{} "internal server error"
// @Router /v1/groups/decryption/error/report [post]
func (c GroupDataSync) PostDecryptionErrorReport(ctx *gin.Context) {
	apiCtx := apicontext.NewApiContext(ctx)
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	logger.Debugf("%s PostDecryptionErrorReport - start handling decryption error report, Method: %s, Path: %s",
		constants.LogPrefixController, ctx.Request.Method, ctx.Request.URL.Path)

	params, err := request.BodyParse[req.PostDecryptionErrorReportParams](ctx)
	if err != nil {
		response.LogError(logger, err, "%s PostDecryptionErrorReport - failed to parse request body", constants.LogPrefixController)
		response.Error(ctx, err)
		return
	}

	logger.Debugf("%s PostDecryptionErrorReport - request parameters: TraceID=%s, ErrorType=%s, GroupID=%s",
		constants.LogPrefixController, params.TraceID, params.ErrorType, params.GroupID)

	// Call the Service layer
	err = c.GroupDecryptionErrorService.ReportDecryptionError(apiCtx, params)
	if err != nil {
		response.LogError(logger, err, "%s PostDecryptionErrorReport - decryption error report failed", constants.LogPrefixController)
		response.Error(ctx, err)
		return
	}

	logger.Debugf("%s PostDecryptionErrorReport - decryption error reported, TraceID=%s", constants.LogPrefixController, params.TraceID)
	response.Success(ctx, map[string]interface{}{})
}
