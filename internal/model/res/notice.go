package res

// GroupNoticeContent is the group notice content.
// Currently carries only the fields of owner_transfer that need to be returned to the client.
type GroupNoticeContent struct {
	GroupID         string `json:"groupId"`
	ApplyID         string `json:"applyId"`
	FromOwnerPubkey string `json:"fromOwnerPubkey"`
	ToOwnerPubkey   string `json:"toOwnerPubkey"`
	Status          string `json:"status"`
	CreatedAt       int64  `json:"createdAt"`
	ExpiredAt       int64  `json:"expiredAt"`
}

// GroupNoticeItem is a group notice item.
type GroupNoticeItem struct {
	NoticeID   string             `json:"noticeId"`
	NoticeType string             `json:"noticeType"`
	Content    GroupNoticeContent `json:"content"`
}

// GetGroupNoticesResponseData is the get group notice list response.
// Only the snapshot-level unreadCount is returned here, not isRead for each notice.
type GetGroupNoticesResponseData struct {
	EnteredAt   int64             `json:"enteredAt"`
	UnreadCount int64             `json:"unreadCount"`
	HasUnread   bool              `json:"hasUnread"`
	Notices     []GroupNoticeItem `json:"notices"`
}

// RemoveGroupNoticesResponseData is the delete group notices response.
type RemoveGroupNoticesResponseData struct {
	DeletedCount int64 `json:"deletedCount"`
}
