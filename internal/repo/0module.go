package repo

import "go.uber.org/fx"

func Module() fx.Option {
	return fx.Module("repo", fx.Provide(
		NewGroupRepo,
		NewGroupMemberRepo,
		NewGroupOwnerRepo,
		NewGroupRoleRepo,
		NewGroupKeyRepo,
		NewGroupMetadataRepo,
		NewGroupJoinRequestRepo,
		NewGroupNoticeRepo,
		NewGroupChangeLogRepo, // ChangeLog Repo
		NewRelayEventRepo,
		NewGroupMetadataEventIndexRepo,
		NewGroupDecryptionErrorRepo, // Decryption Error Repo
	))
}
