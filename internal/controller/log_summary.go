package controller

import (
	"fmt"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/req"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/res"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/logmask"
)

// This file defines, in one place, the log summaries of Controller-layer requests / responses.
//
// These places used to print whole request / response bodies with %+v, which contain the member public key list,
// the group keys encrypted with each member's public key, the group key encrypted with the client public key (encryptedGenkeyWithClientKey),
// seeds, signatures and so on. The summary keeps only the counts, boolean switches and ID prefixes needed for troubleshooting.

func summarizeCreateGroupParams(p req.PostCreateGroupParams) string {
	return fmt.Sprintf("MemberCount=%d, EventCount=%d, RequireReview=%t, HasClientKeyGenkey=%t",
		len(p.MemberGenkeyList), len(p.EventList), p.Metadata.RequireReview,
		p.Metadata.EncryptedGenkeyWithClientKey != "")
}

func summarizeCreateGroupResult(r res.PostCreateGroupResponseData) string {
	return fmt.Sprintf("GroupID=%s, MemberVer=%d, GenkeyVer=%d, MetadataVer=%d, MemberCount=%d, AdminCount=%d",
		r.GroupID, r.VersionNumber.MemberVer, r.VersionNumber.GenkeyVer, r.VersionNumber.MetadataVer,
		len(r.MemberList), len(r.AdminList))
}

func summarizeUpdateMetadataParams(p req.PostUpdateMetadataParams) string {
	requireReview := "unset"
	if p.RequireReview != nil {
		requireReview = fmt.Sprintf("%t", *p.RequireReview)
	}
	return fmt.Sprintf("HasName=%t, HasPicture=%t, HasNotice=%t, HasBurnAfterRead=%t, RequireReview=%s, HasClientKeyGenkey=%t, EventCount=%d",
		p.Name != nil, p.Picture != nil, p.Notice != nil, p.BurnAfterRead != nil, requireReview,
		p.EncryptedGenKeyWithClientKey != nil && *p.EncryptedGenKeyWithClientKey != "", len(p.EventList))
}

func summarizeUpdateMetadataResult(r res.PostUpdateMetadataResponseData) string {
	return fmt.Sprintf("GroupID=%s, MetadataVer=%d, RequireReview=%t",
		r.GroupID, r.VersionNumber.MetadataVer, r.Metadata.RequireReview)
}

func summarizeUpgradeGroupsResult(r res.PostGroupUpgradeResponseData) string {
	return fmt.Sprintf("UpgradeResult=%s, SuccessCount=%d, FailedCount=%d",
		r.UpgradeResult, len(r.SuccessList), len(r.FailedList))
}

func summarizeJoinMemberResult(r res.PostMemberJoinResponseData) string {
	return fmt.Sprintf("State=%s, HasGenkey=%t",
		r.State, r.PostMemberJoinApiResponseDataPendingBlock != nil && r.PostMemberJoinApiResponseDataPendingBlock.Genkey != nil)
}

func summarizeJoinMemberGenkeyResult(r res.PostMemberJoinGenkeyResponseData) string {
	return fmt.Sprintf("GroupID=%s, MemberVer=%d, GenkeyVer=%d",
		r.GroupID, r.VersionNumber.MemberVer, r.VersionNumber.GenkeyVer)
}

func summarizeGetJoinRequestsResult(r res.GetJoinRequestsResponseData) string {
	return fmt.Sprintf("Page=%d, PageSize=%d, HasMore=%t, Count=%d", r.Page, r.PageSize, r.HasMore, len(r.List))
}

func summarizeDisbandGroupResult(r res.PostDisbandGroupResponseData) string {
	return fmt.Sprintf("GroupID=%s, Disbanded=%t, DisbandedAt=%d", r.GroupID, r.Disbanded, r.DisbandedAt)
}

func summarizeUpdateNicknameResult(r res.PostUpdateNicknameResponseData) string {
	return fmt.Sprintf("GroupID=%s, MemberVer=%d, MemberCount=%d", r.GroupID, r.VersionNumber.MemberVer, len(r.MemberList))
}

func summarizeOwnerTransferRequestParams(p req.PostOwnerTransferRequestParams) string {
	return fmt.Sprintf("Target=%s, CreatedAt=%d", logmask.Pubkey(p.TargetPubkey), p.CreatedAt)
}

func summarizeOwnerTransferRequestResult(r res.PostOwnerTransferRequestResponseData) string {
	return fmt.Sprintf("GroupID=%s, ApplyID=%s, Status=%s, ExpiredAt=%d", r.GroupID, r.ApplyID, r.Status, r.ExpiredAt)
}

func summarizeOwnerTransferHandleParams(p req.PostOwnerTransferHandleParams) string {
	return fmt.Sprintf("Action=%s, MemberGenkeyCount=%d, HasMetadata=%t, EventCount=%d",
		p.Action, len(p.MemberGenkeyList), p.Metadata != nil, len(p.EventList))
}
