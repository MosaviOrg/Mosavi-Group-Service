package req

// RemoveGroupNoticesParams is the delete group notices request.
// An empty NoticeIDs means clearing all notices of the current user.
type RemoveGroupNoticesParams struct {
	NoticeIDs []string `json:"noticeIds" binding:"omitempty"`
}
