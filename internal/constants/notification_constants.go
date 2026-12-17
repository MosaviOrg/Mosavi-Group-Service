package constants

// ========== Push Notification Keys ==========
const (
	GroupTransferInvitationPendingKey = "group_transfer_ownership_invitation_pending_push_content"
	GroupTransferSuccessKey           = "group_transfer_ownership_success_push_content"
	GroupTransferDeclinedKey          = "group_transfer_ownership_invitation_declined_push_content"
	GroupTransferExpiredKey           = "group_transfer_ownership_invitation_expired_push_content"

	GroupNotificationDefaultTitle = "Group management Notification"
	GroupNotificationMsgType      = 0
	GroupNotificationChatType     = 6
)

// ========== Push Notification Message ==========

type NotificationContent struct {
	Title string
	Body  string
}

// GroupTransferNotifications holds the multilingual push content templates of group owner transfers
// key: notification key, value: map[language]content
var GroupTransferNotifications = map[string]map[string]NotificationContent{
	GroupTransferInvitationPendingKey: {
		"en":      {Title: "Group management Notification", Body: "Received an invitation to transfer group management rights; pending processing."},
		"zh-Hans": {Title: "群组管理通知", Body: "收到群主管理权转让邀请，待处理"},
		"zh-Hant": {Title: "群組管理通知", Body: "收到群主管理權轉讓邀請，待處理"},
		"ja":      {Title: "グループ管理通知", Body: "グループオーナーの権限移転招待を受け取りました。処理待ちです。"},
		"ru":      {Title: "Уведомление об управлении группой", Body: "Получено приглашение на передачу прав владельца группы; ожидает обработки."},
	},
	GroupTransferSuccessKey: {
		"en":      {Title: "Group management Notification", Body: "The group ownership transfer has been accepted successfully."},
		"zh-Hans": {Title: "群组管理通知", Body: "群转让已成功"},
		"zh-Hant": {Title: "群組管理通知", Body: "群轉讓已成功"},
		"ja":      {Title: "グループ管理通知", Body: "グループオーナーの権限移転が承認されました。"},
		"ru":      {Title: "Уведомление об управлении группой", Body: "Передача прав владельца группы успешно принята."},
	},
	GroupTransferDeclinedKey: {
		"en":      {Title: "Group management Notification", Body: "The group transfer invitation has been declined."},
		"zh-Hans": {Title: "群组管理通知", Body: "对方已拒绝群转让邀请"},
		"zh-Hant": {Title: "群組管理通知", Body: "對方已拒絕群轉讓邀請"},
		"ja":      {Title: "グループ管理通知", Body: "相手がグループ転送の招待を拒否しました。"},
		"ru":      {Title: "Уведомление об управлении группой", Body: "Приглашение на передачу прав владельца группы было отклонено."},
	},
	GroupTransferExpiredKey: {
		"en":      {Title: "Group management Notification", Body: "The group transfer invitation you sent has expired."},
		"zh-Hans": {Title: "群组管理通知", Body: "你发出的群转让邀请已过期"},
		"zh-Hant": {Title: "群組管理通知", Body: "你發出的群轉讓邀請已過期"},
		"ja":      {Title: "グループ管理通知", Body: "送信したグループ転送の招待が期限切れになりました。"},
		"ru":      {Title: "Уведомление об управлении группой", Body: "Отправленное вами приглашение на передачу прав истекло."},
	},
}
