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
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/logmask"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/repo"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/server/http/middlewares"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/service"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/util/request"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/util/response"
)

// GroupMemberManagement is the controller for group member management
type GroupMemberManagement struct {
	fx.In

	GroupService *service.GroupService
	GroupRepo    *repo.GroupRepo
	Route        *gin.RouterGroup `name:"api-v1"`
	Config       model.Env
}

// RegisterGroupMemberManagement registers the group member management routes
func RegisterGroupMemberManagement(c GroupMemberManagement) {
	// Group member management endpoints
	u := c.Route.Group(constants.RouteGroupRootPathGroup)

	// Admin management
	u.POST(constants.RouteGroupRootSubPathAdminAdd,
		middlewares.ValidatePathParams(constants.ParamGroupID),
		c.AddAdmin)
	u.POST(constants.RouteGroupRootSubPathAdminRemove,
		middlewares.ValidatePathParams(constants.ParamGroupID),
		c.RemoveAdmin)

	// Member management
	u.POST(constants.RouteGroupRootSubPathMemberAdd,
		middlewares.ValidatePathParams(constants.ParamGroupID),
		c.AddMember)
	u.POST(constants.RouteGroupRootSubPathMemberInvite,
		middlewares.ValidatePathParams(constants.ParamGroupID),
		c.InviteMemberNoReview)
	u.POST(constants.RouteGroupRootSubPathMemberRemove,
		middlewares.ValidatePathParams(constants.ParamGroupID),
		c.RemoveMember)
	u.POST(constants.RouteGroupRootSubPathMemberQuit,
		middlewares.ValidatePathParams(constants.ParamGroupID),
		c.QuitMember)
	u.POST(constants.RouteGroupRootSubPathMemberJoin,
		middlewares.ValidatePathParams(constants.ParamGroupID),
		c.JoinMember)
	u.POST(constants.RouteGroupRootSubPathMemberJoinGenkey,
		middlewares.ValidatePathParams(constants.ParamGroupID),
		c.JoinMemberGenkey)

	// Join request management
	u.GET(constants.RouteGroupRootSubPathJoinRequests,
		middlewares.ValidatePathParams(constants.ParamGroupID),
		c.GetJoinRequests)
	u.POST(constants.RouteGroupRootSubPathJoinRequestsHandle,
		middlewares.ValidatePathParams(constants.ParamGroupID),
		c.HandleJoinRequests)

	// Group disband
	u.POST(constants.RouteGroupRootSubPathDisband,
		middlewares.ValidatePathParams(constants.ParamGroupID),
		c.DisbandGroup)

	// Change own nickname
	u.POST(constants.RouteGroupRootSubPathMemberAlias,
		middlewares.ValidatePathParams(constants.ParamGroupID),
		c.UpdateNickname)
}

// AddAdmin adds group admins
// @Summary Add group admins
// @Description Add admins to a group
// @Tags GroupMemberManagement
// @Accept json
// @Produce json
// @Param groupId path string true "Group ID"
// @Param data body req.PostAdminOperationParams true "Add admins parameters"
// @Success 0 {object} res.Result[res.PostAdminOperationResponseData] "success"
// @Failure 6400 {object} map[string]interface{} "invalid request parameters"
// @Failure 6501 {object} map[string]interface{} "internal server error"
// @Router /v1/groups/{groupId}/admin/add [post]
func (c *GroupMemberManagement) AddAdmin(ctx *gin.Context) {
	apiCtx := apicontext.NewApiContext(ctx)
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	logger.Debugf("%s AddAdmin - start handling add group admins request, Method: %s, Path: %s",
		constants.LogPrefixController, ctx.Request.Method, ctx.Request.URL.Path)

	groupId := ctx.Param(constants.ParamGroupID)
	postAddAdminParams, err := request.BodyParse[req.PostAdminOperationParams](ctx)
	if err != nil {
		response.LogError(logger, err, "%s AddAdmin - failed to parse parameters", constants.LogPrefixController)
		response.Error(ctx, err)
		return
	}

	logger.Debugf("%s AddAdmin - parsed successfully, GroupId: %s, AdminCount: %d",
		constants.LogPrefixController, groupId, len(postAddAdminParams.AdminList))

	// Call the Service layer
	result, err := c.GroupService.AddAdmin(apiCtx, groupId, postAddAdminParams)
	if err != nil {
		var versionErr *xerror.VersionMismatchWithDataError
		if errors.As(err, &versionErr) {
			logger.Debugf("%s AddAdmin - version mismatch, GroupID: %s, Data: %+v",
				constants.LogPrefixController, groupId, versionErr.Data)
			response.ErrorWithData(ctx, versionErr.Code, versionErr.Msg, response.BuildVersionMismatchResponseData(groupId, versionErr.Data))
			return
		}
		response.LogError(logger, err, "%s AddAdmin - failed to add group admins, GroupID: %s", constants.LogPrefixController, groupId)
		response.Error(ctx, err)
		return
	}

	logger.Infof("%s AddAdmin - group admins added, GroupID: %s", constants.LogPrefixController, groupId)
	response.Success(ctx, result)
}

// RemoveAdmin removes group admins
// @Summary Remove group admins
// @Description Remove admins from a group
// @Tags GroupMemberManagement
// @Accept json
// @Produce json
// @Param groupId path string true "Group ID"
// @Param data body req.PostAdminOperationParams true "Remove admins parameters"
// @Success 0 {object} res.Result[res.PostAdminOperationResponseData] "success"
// @Failure 6400 {object} map[string]interface{} "invalid request parameters"
// @Failure 6501 {object} map[string]interface{} "internal server error"
// @Router /v1/groups/{groupId}/admin/remove [post]
func (c *GroupMemberManagement) RemoveAdmin(ctx *gin.Context) {
	apiCtx := apicontext.NewApiContext(ctx)
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	logger.Debugf("%s RemoveAdmin - start handling remove group admins request, Method: %s, Path: %s",
		constants.LogPrefixController, ctx.Request.Method, ctx.Request.URL.Path)

	groupId := ctx.Param(constants.ParamGroupID)
	postRemoveAdminParams, err := request.BodyParse[req.PostAdminOperationParams](ctx)
	if err != nil {
		response.LogError(logger, err, "%s RemoveAdmin - failed to parse parameters", constants.LogPrefixController)
		response.Error(ctx, err)
		return
	}

	logger.Debugf("%s RemoveAdmin - parsed successfully, GroupId: %s, AdminCount: %d",
		constants.LogPrefixController, groupId, len(postRemoveAdminParams.AdminList))

	// Call the Service layer
	result, err := c.GroupService.RemoveAdmin(apiCtx, groupId, postRemoveAdminParams)
	if err != nil {
		var versionErr *xerror.VersionMismatchWithDataError
		if errors.As(err, &versionErr) {
			logger.Debugf("%s RemoveAdmin - version mismatch, GroupID: %s, Data: %+v",
				constants.LogPrefixController, groupId, versionErr.Data)
			response.ErrorWithData(ctx, versionErr.Code, versionErr.Msg, response.BuildVersionMismatchResponseData(groupId, versionErr.Data))
			return
		}
		response.LogError(logger, err, "%s RemoveAdmin - failed to remove group admins, GroupID: %s", constants.LogPrefixController, groupId)
		response.Error(ctx, err)
		return
	}

	logger.Infof("%s RemoveAdmin - group admins removed, GroupID: %s", constants.LogPrefixController, groupId)
	response.Success(ctx, result)
}

// AddMember adds group members
// @Summary Add group members
// @Description Add new members to a group
// @Tags GroupMemberManagement
// @Accept json
// @Produce json
// @Param groupId path string true "Group ID"
// @Param data body req.PostMemberOperationParams true "Add members parameters"
// @Success 0 {object} res.Result[res.PostMemberOperationResponseData] "success"
// @Failure 6400 {object} map[string]interface{} "invalid request parameters"
// @Failure 6501 {object} map[string]interface{} "internal server error"
// @Router /v1/groups/{groupId}/member/add [post]
func (c *GroupMemberManagement) AddMember(ctx *gin.Context) {
	apiCtx := apicontext.NewApiContext(ctx)
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	logger.Debugf("%s AddMember - start handling add group members request, Method: %s, Path: %s",
		constants.LogPrefixController, ctx.Request.Method, ctx.Request.URL.Path)

	groupId := ctx.Param(constants.ParamGroupID)
	postAddMemberParams, err := request.BodyParse[req.PostMemberOperationParams](ctx)
	if err != nil {
		response.LogError(logger, err, "%s AddMember - failed to parse parameters", constants.LogPrefixController)
		response.Error(ctx, err)
		return
	}

	logger.Debugf("%s AddMember - parsed successfully, GroupId: %s, MemberGenkeyCount: %d",
		constants.LogPrefixController, groupId, len(postAddMemberParams.MemberGenkeyList))

	// Call the Service layer
	result, err := c.GroupService.AddMember(apiCtx, groupId, postAddMemberParams)
	if err != nil {
		var versionErr *xerror.VersionMismatchWithDataError
		if errors.As(err, &versionErr) {
			logger.Debugf("%s AddMember - version mismatch, GroupID: %s, Data: %+v",
				constants.LogPrefixController, groupId, versionErr.Data)
			response.ErrorWithData(ctx, versionErr.Code, versionErr.Msg, response.BuildVersionMismatchResponseData(groupId, versionErr.Data))
			return
		}
		response.LogError(logger, err, "%s AddMember - failed to add group members, GroupID: %s", constants.LogPrefixController, groupId)
		response.Error(ctx, err)
		return
	}

	logger.Infof("%s AddMember - group members added, GroupID: %s", constants.LogPrefixController, groupId)
	response.Success(ctx, result)
}

// InviteMemberNoReview invites members without review
// @Summary Invite members without review
// @Description A regular member invites others to the group (no review required)
// @Tags GroupMemberManagement
// @Accept json
// @Produce json
// @Param groupId path string true "Group ID"
// @Param pubkey header string true "Operator public key"
// @Param data body req.PostMemberInviteNoReviewParams true "Invite members parameters"
// @Success 0 {object} res.Result[res.PostMemberInviteNoReviewResponseData] "success"
// @Failure 6400 {object} map[string]interface{} "invalid request parameters"
// @Failure 6501 {object} map[string]interface{} "internal server error"
// @Router /v1/groups/{groupId}/member/invite [post]
func (c *GroupMemberManagement) InviteMemberNoReview(ctx *gin.Context) {
	apiCtx := apicontext.NewApiContext(ctx)
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	logger.Debugf("%s InviteMemberNoReview - start handling invite members without review request, Method: %s, Path: %s",
		constants.LogPrefixController, ctx.Request.Method, ctx.Request.URL.Path)

	groupId := ctx.Param(constants.ParamGroupID)
	postInviteParams, err := request.BodyParse[req.PostMemberInviteNoReviewParams](ctx)
	if err != nil {
		response.LogError(logger, err, "%s InviteMemberNoReview - failed to parse parameters", constants.LogPrefixController)
		response.Error(ctx, err)
		return
	}

	logger.Debugf("%s InviteMemberNoReview - parsed successfully, GroupId: %s, InviteeGenkeyCount: %d",
		constants.LogPrefixController, groupId, len(postInviteParams.InviteeGenkeyList))

	result, err := c.GroupService.InviteMemberNoReview(apiCtx, groupId, postInviteParams)
	if err != nil {
		var versionErr *xerror.VersionMismatchWithDataError
		if errors.As(err, &versionErr) {
			logger.Debugf("%s InviteMemberNoReview - version mismatch, GroupID: %s, Data: %+v",
				constants.LogPrefixController, groupId, versionErr.Data)
			response.ErrorWithData(ctx, versionErr.Code, versionErr.Msg, response.BuildVersionMismatchResponseData(groupId, versionErr.Data))
			return
		}
		response.LogError(logger, err, "%s InviteMemberNoReview - failed to invite members, GroupID: %s", constants.LogPrefixController, groupId)
		response.Error(ctx, err)
		return
	}

	logger.Infof("%s InviteMemberNoReview - members invited, GroupID: %s", constants.LogPrefixController, groupId)
	response.Success(ctx, result)
}

// RemoveMember removes group members
// @Summary Remove group members
// @Description Remove the specified members from the group
// @Tags GroupMemberManagement
// @Accept json
// @Produce json
// @Param groupId path string true "Group ID"
// @Param data body req.PostMemberOperationParams true "Remove members parameters"
// @Success 0 {object} res.Result[res.PostMemberOperationResponseData] "success"
// @Failure 6400 {object} map[string]interface{} "invalid request parameters"
// @Failure 6501 {object} map[string]interface{} "internal server error"
// @Router /v1/groups/{groupId}/member/remove [post]
func (c *GroupMemberManagement) RemoveMember(ctx *gin.Context) {
	apiCtx := apicontext.NewApiContext(ctx)
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	logger.Debugf("%s RemoveMember - start handling remove group members request, Method: %s, Path: %s",
		constants.LogPrefixController, ctx.Request.Method, ctx.Request.URL.Path)

	groupId := ctx.Param(constants.ParamGroupID)
	postRemoveMemberParams, err := request.BodyParse[req.PostMemberOperationParams](ctx)
	if err != nil {
		response.LogError(logger, err, "%s RemoveMember - failed to parse parameters", constants.LogPrefixController)
		response.Error(ctx, err)
		return
	}

	logger.Debugf("%s RemoveMember - parsed successfully, GroupId: %s, MemberGenkeyCount: %d",
		constants.LogPrefixController, groupId, len(postRemoveMemberParams.MemberGenkeyList))

	// Call the Service layer
	result, err := c.GroupService.RemoveMember(apiCtx, groupId, postRemoveMemberParams)
	if err != nil {
		var versionErr *xerror.VersionMismatchWithDataError
		if errors.As(err, &versionErr) {
			logger.Debugf("%s RemoveMember - version mismatch, GroupID: %s, Data: %+v",
				constants.LogPrefixController, groupId, versionErr.Data)
			response.ErrorWithData(ctx, versionErr.Code, versionErr.Msg, response.BuildVersionMismatchResponseData(groupId, versionErr.Data))
			return
		}
		response.LogError(logger, err, "%s RemoveMember - failed to remove group members, GroupID: %s", constants.LogPrefixController, groupId)
		response.Error(ctx, err)
		return
	}

	logger.Infof("%s RemoveMember - group members removed, GroupID: %s", constants.LogPrefixController, groupId)
	response.Success(ctx, result)
}

// QuitMember handles a member leaving the group voluntarily
// @Summary Member leaves group
// @Description A member leaves the group voluntarily (regular member / admin)
// @Tags GroupMemberManagement
// @Accept json
// @Produce json
// @Param groupId path string true "Group ID"
// @Param pubkey header string true "Operator public key"
// @Param data body req.PostMemberQuitParams true "Leave group parameters"
// @Success 0 {object} res.Result[res.PostMemberQuitResponseData] "success"
// @Failure 6400 {object} map[string]interface{} "invalid request parameters"
// @Failure 6501 {object} map[string]interface{} "internal server error"
// @Router /v1/groups/{groupId}/member/quit [post]
func (c *GroupMemberManagement) QuitMember(ctx *gin.Context) {
	apiCtx := apicontext.NewApiContext(ctx)
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	logger.Debugf("%s QuitMember - start handling member leave request, Method: %s, Path: %s",
		constants.LogPrefixController, ctx.Request.Method, ctx.Request.URL.Path)

	groupId := ctx.Param(constants.ParamGroupID)
	postQuitParams, err := request.BodyParse[req.PostMemberQuitParams](ctx)
	if err != nil {
		response.LogError(logger, err, "%s QuitMember - failed to parse parameters", constants.LogPrefixController)
		response.Error(ctx, err)
		return
	}

	logger.Debugf("%s QuitMember - parsed successfully, GroupId: %s", constants.LogPrefixController, groupId)

	result, err := c.GroupService.QuitMember(apiCtx, groupId, postQuitParams)
	if err != nil {
		response.LogError(logger, err, "%s QuitMember - member failed to leave the group, GroupID: %s", constants.LogPrefixController, groupId)
		response.Error(ctx, err)
		return
	}

	logger.Infof("%s QuitMember - member left the group, GroupID: %s", constants.LogPrefixController, groupId)
	response.Success(ctx, result)
}

// JoinMember godoc
// @Summary Outsider joins group
// @Description People outside the group join through the group card or by scanning a QR code
// @Tags Group
// @Accept json
// @Produce json
// @Param group_id path string true "Group ID"
// @Param data body req.PostMemberJoinParams true "Join request parameters"
// @Success 0 {object} res.Result[res.PostMemberJoinResponseData] "success"
// @Failure 6400 {object} map[string]interface{} "invalid request parameters"
// @Failure 6501 {object} map[string]interface{} "internal server error"
// @Router /v1/groups/{group_id}/member/join [post]
func (c *GroupMemberManagement) JoinMember(ctx *gin.Context) {
	apiCtx := apicontext.NewApiContext(ctx)
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	logger.Debugf("%s JoinMember - start handling join request, Method: %s, Path: %s",
		constants.LogPrefixController, ctx.Request.Method, ctx.Request.URL.Path)

	groupID := ctx.Param(constants.ParamGroupID)
	if groupID == "" {
		logger.Debugf("%s JoinMember - missing group_id parameter", constants.LogPrefixController)
		response.Error(ctx, nil)
		return
	}

	bodyData, err := request.BodyParse[req.PostMemberJoinParams](ctx)
	if err != nil {
		response.LogError(logger, err, "%s JoinMember - failed to parse request parameters", constants.LogPrefixController)
		response.Error(ctx, err)
		return
	}

	logger.Debugf("%s JoinMember - request parameters: GroupID=%s, SharedPubkey=%s, CreatedAt=%d, Version=%s",
		constants.LogPrefixController, groupID, logmask.Pubkey(bodyData.SharedPubkey), bodyData.CreatedAt, bodyData.Version)

	result, err := c.GroupService.JoinMember(apiCtx, groupID, bodyData)
	if err != nil {
		response.LogError(logger, err, "%s JoinMember - join request failed, GroupID: %s", constants.LogPrefixController, groupID)
		response.Error(ctx, err)
		return
	}

	logger.Infof("%s JoinMember - join request succeeded, %s", constants.LogPrefixController, summarizeJoinMemberResult(result))
	response.Success(ctx, result)
}

// JoinMemberGenkey godoc
// @Summary Outsider reports genkey
// @Description An outsider reports their own genkey after joining a group without review
// @Tags Group
// @Accept json
// @Produce json
// @Param group_id path string true "Group ID"
// @Param data body req.PostMemberJoinGenkeyParams true "Report genkey parameters"
// @Success 0 {object} res.Result[res.PostMemberJoinGenkeyResponseData] "success"
// @Failure 6400 {object} map[string]interface{} "invalid request parameters"
// @Failure 6501 {object} map[string]interface{} "internal server error"
// @Router /v1/groups/{group_id}/member/join/genkey [post]
func (c *GroupMemberManagement) JoinMemberGenkey(ctx *gin.Context) {
	apiCtx := apicontext.NewApiContext(ctx)
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	logger.Debugf("%s JoinMemberGenkey - start handling report genkey request, Method: %s, Path: %s",
		constants.LogPrefixController, ctx.Request.Method, ctx.Request.URL.Path)

	groupID := ctx.Param(constants.ParamGroupID)
	if groupID == "" {
		logger.Debugf("%s JoinMemberGenkey - missing group_id parameter", constants.LogPrefixController)
		response.Error(ctx, nil)
		return
	}

	bodyData, err := request.BodyParse[req.PostMemberJoinGenkeyParams](ctx)
	if err != nil {
		response.LogError(logger, err, "%s JoinMemberGenkey - failed to parse request parameters", constants.LogPrefixController)
		response.Error(ctx, err)
		return
	}

	logger.Debugf("%s JoinMemberGenkey - request parameters: GroupID=%s, Pubkey=%s",
		constants.LogPrefixController, groupID, logmask.Pubkey(bodyData.MemberGenkey.Pubkey))

	result, err := c.GroupService.JoinMemberGenkey(apiCtx, groupID, bodyData)
	if err != nil {
		response.LogError(logger, err, "%s JoinMemberGenkey - failed to report genkey, GroupID: %s", constants.LogPrefixController, groupID)
		response.Error(ctx, err)
		return
	}

	logger.Infof("%s JoinMemberGenkey - genkey reported, %s", constants.LogPrefixController, summarizeJoinMemberGenkeyResult(result))
	response.Success(ctx, result)
}

// GetJoinRequests godoc
// @Summary Get join request list
// @Description The group owner / admins view join requests
// @Tags Group
// @Accept json
// @Produce json
// @Param group_id path string true "Group ID"
// @Param Pubkey header string true "Operator public key"
// @Param page query int false "Page number, starting from 1, default 1"
// @Param pageSize query int false "Items per page, default 20, maximum 1000"
// @Success 0 {object} res.Result[res.GetJoinRequestsResponseData] "success"
// @Failure 6400 {object} map[string]interface{} "invalid request parameters"
// @Failure 6501 {object} map[string]interface{} "internal server error"
// @Failure 6601 {object} map[string]interface{} "group not found"
// @Failure 6604 {object} map[string]interface{} "permission denied"
// @Router /v1/groups/{group_id}/joinRequests [get]
func (c *GroupMemberManagement) GetJoinRequests(ctx *gin.Context) {
	// Create the API context
	apiCtx := apicontext.NewApiContext(ctx)
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	logger.Debugf("%s GetJoinRequests - start handling get join requests request, Method: %s, Path: %s",
		constants.LogPrefixController, ctx.Request.Method, ctx.Request.URL.Path)

	// Get the path parameters
	groupID := ctx.Param(constants.ParamGroupID)

	// Parse the query parameters
	var params req.GetJoinRequestsParams
	if err := ctx.ShouldBindQuery(&params); err != nil {
		response.LogError(logger, err, "%s GetJoinRequests - failed to parse query parameters", constants.LogPrefixController)
		response.Error(ctx, err)
		return
	}

	logger.Debugf("%s GetJoinRequests - GroupID: %s, Page: %d, PageSize: %d",
		constants.LogPrefixController, groupID, params.GetPage(), params.GetPageSize())

	// Call the Service layer
	result, err := c.GroupService.GetJoinRequests(apiCtx, groupID, &params)
	if err != nil {
		response.LogError(logger, err, "%s GetJoinRequests - failed to get join request list, GroupID: %s", constants.LogPrefixController, groupID)
		response.Error(ctx, err)
		return
	}

	logger.Debugf("%s GetJoinRequests - got join request list, %s", constants.LogPrefixController, summarizeGetJoinRequestsResult(result))
	response.Success(ctx, result)
}

// HandleJoinRequests godoc
// @Summary Handle join requests
// @Description The group owner / admins approve or reject join requests
// @Tags Group
// @Accept json
// @Produce json
// @Param group_id path string true "Group ID"
// @Param Pubkey header string true "Operator public key"
// @Param data body req.HandleJoinRequestsParams true "Handle join requests parameters"
// @Success 0 {object} res.Result[res.PostMemberOperationResponseData] "success (an empty object is returned only for rejectList)"
// @Failure 6400 {object} map[string]interface{} "invalid request parameters"
// @Failure 6501 {object} map[string]interface{} "internal server error"
// @Failure 6601 {object} map[string]interface{} "group not found"
// @Failure 6604 {object} map[string]interface{} "permission denied"
// @Failure 6407 {object} map[string]interface{} "version mismatch"
// @Router /v1/groups/{group_id}/joinRequests/handle [post]
func (c *GroupMemberManagement) HandleJoinRequests(ctx *gin.Context) {
	// Create the API context
	apiCtx := apicontext.NewApiContext(ctx)
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	logger.Debugf("%s HandleJoinRequests - start handling join requests, Method: %s, Path: %s",
		constants.LogPrefixController, ctx.Request.Method, ctx.Request.URL.Path)

	// Get the group ID (already validated by the ValidatePathParams middleware)
	groupID := ctx.Param(constants.ParamGroupID)

	// Parse the request parameters (versionNumber is already validated by the ValidateVersionNumber middleware)
	bodyData, err := request.BodyParse[req.HandleJoinRequestsParams](ctx)
	if err != nil {
		response.LogError(logger, err, "%s HandleJoinRequests - failed to parse request parameters", constants.LogPrefixController)
		response.Error(ctx, err)
		return
	}

	logger.Debugf("%s HandleJoinRequests - request parameters: GroupID=%s, AcceptCount=%d, RejectCount=%d",
		constants.LogPrefixController, groupID, len(bodyData.GetAcceptList()), len(bodyData.RejectList))

	// Call the Service layer
	result, err := c.GroupService.HandleJoinRequests(apiCtx, groupID, bodyData)
	if err != nil {
		var versionErr *xerror.VersionMismatchWithDataError
		if errors.As(err, &versionErr) {
			logger.Debugf("%s HandleJoinRequests - version mismatch, GroupID: %s, Data: %+v",
				constants.LogPrefixController, groupID, versionErr.Data)
			response.ErrorWithData(ctx, versionErr.Code, versionErr.Msg, response.BuildVersionMismatchResponseData(groupID, versionErr.Data))
			return
		}
		response.LogError(logger, err, "%s HandleJoinRequests - failed to handle join requests, GroupID: %s", constants.LogPrefixController, groupID)
		response.Error(ctx, err)
		return
	}

	logger.Infof("%s HandleJoinRequests - join requests handled, GroupID: %s", constants.LogPrefixController, groupID)
	response.Success(ctx, result)
}

// DisbandGroup godoc
// @Summary Disband group
// @Description The group owner disbands the group
// @Tags Group
// @Accept json
// @Produce json
// @Param group_id path string true "Group ID"
// @Param Pubkey header string true "Operator public key"
// @Param data body req.PostDisbandGroupParams true "Disband group parameters"
// @Success 0 {object} res.Result[res.PostDisbandGroupResponseData] "success"
// @Failure 6400 {object} map[string]interface{} "invalid request parameters"
// @Failure 6501 {object} map[string]interface{} "internal server error"
// @Failure 6601 {object} map[string]interface{} "group not found"
// @Failure 6606 {object} map[string]interface{} "not group owner"
// @Failure 6610 {object} map[string]interface{} "group already disbanded"
// @Failure 6407 {object} map[string]interface{} "version mismatch"
// @Router /v1/groups/{group_id}/disband [post]
func (c *GroupMemberManagement) DisbandGroup(ctx *gin.Context) {
	// Create the API context
	apiCtx := apicontext.NewApiContext(ctx)
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	logger.Debugf("%s DisbandGroup - start handling disband group request, Method: %s, Path: %s",
		constants.LogPrefixController, ctx.Request.Method, ctx.Request.URL.Path)

	// Get the group ID (already validated by the ValidatePathParams middleware)
	groupID := ctx.Param(constants.ParamGroupID)

	// Parse the request parameters (versionNumber is already validated by the ValidateVersionNumber middleware)
	bodyData, err := request.BodyParse[req.PostDisbandGroupParams](ctx)
	if err != nil {
		response.LogError(logger, err, "%s DisbandGroup - failed to parse request parameters", constants.LogPrefixController)
		response.Error(ctx, err)
		return
	}

	logger.Debugf("%s DisbandGroup - request parameters: GroupID=%s, VersionNumber=%+v",
		constants.LogPrefixController, groupID, bodyData.VersionNumber)

	// Call the Service layer
	result, err := c.GroupService.DisbandGroup(apiCtx, groupID, bodyData)
	if err != nil {
		var versionErr *xerror.VersionMismatchWithDataError
		if errors.As(err, &versionErr) {
			logger.Debugf("%s DisbandGroup - version mismatch, GroupID: %s, Data: %+v",
				constants.LogPrefixController, groupID, versionErr.Data)
			response.ErrorWithData(ctx, versionErr.Code, versionErr.Msg, response.BuildVersionMismatchResponseData(groupID, versionErr.Data))
			return
		}
		response.LogError(logger, err, "%s DisbandGroup - failed to disband group, GroupID: %s", constants.LogPrefixController, groupID)
		response.Error(ctx, err)
		return
	}

	logger.Infof("%s DisbandGroup - group disbanded, %s", constants.LogPrefixController, summarizeDisbandGroupResult(result))
	response.Success(ctx, result)
}

// UpdateNickname changes own nickname
// @Summary Change own nickname
// @Description Change a member's nickname in the group
// @Tags GroupMemberManagement
// @Accept json
// @Produce json
// @Param group_id path string true "Group ID"
// @Param Pubkey header string true "Operator public key"
// @Param data body req.PostUpdateNicknameParams true "Change nickname parameters"
// @Success 0 {object} res.Result[res.PostUpdateNicknameResponseData] "success"
// @Failure 6601 {object} map[string]interface{} "group not found"
// @Failure 6603 {object} map[string]interface{} "member not found"
// @Failure 6610 {object} map[string]interface{} "group already disbanded"
// @Router /v1/groups/{group_id}/member/alias [post]
func (c *GroupMemberManagement) UpdateNickname(ctx *gin.Context) {
	// Create the API context
	apiCtx := apicontext.NewApiContext(ctx)
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	logger.Debugf("%s UpdateNickname - start handling change nickname request, Method: %s, Path: %s",
		constants.LogPrefixController, ctx.Request.Method, ctx.Request.URL.Path)

	// Get the group ID (already validated by the ValidatePathParams middleware)
	groupID := ctx.Param(constants.ParamGroupID)

	// Parse the request parameters
	bodyData, err := request.BodyParse[req.PostUpdateNicknameParams](ctx)
	if err != nil {
		response.LogError(logger, err, "%s UpdateNickname - failed to parse request parameters", constants.LogPrefixController)
		response.Error(ctx, err)
		return
	}

	logger.Debugf("%s UpdateNickname - request parameters: GroupID=%s, NicknameLen=%d, VersionNumber=%+v",
		constants.LogPrefixController, groupID, len(bodyData.Alias), bodyData.VersionNumber)

	// Call the Service layer
	result, err := c.GroupService.UpdateNickname(apiCtx, groupID, bodyData)
	if err != nil {
		response.LogError(logger, err, "%s UpdateNickname - failed to change nickname, GroupID: %s", constants.LogPrefixController, groupID)
		response.Error(ctx, err)
		return
	}

	logger.Infof("%s UpdateNickname - nickname changed, %s", constants.LogPrefixController, summarizeUpdateNicknameResult(result))
	response.Success(ctx, result)
}
