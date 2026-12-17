package service

import "go.uber.org/fx"

func Module() fx.Option {
	return fx.Module("service", fx.Provide(
		NewGroupService,
		NewJoinGuard,
		NewGroupSyncGenkeyService,
		NewGroupSyncMetadataService,
		NewGroupSyncMemberService,
		NewGroupOwnerTransferService,
		NewGroupNoticeService,
		NewGroupDecryptionErrorService,
		NewSwitchboardClient,
		NewNostrEventSender,
		NewNostrEventBroadcaster,
		NewNostrEventStore,
		NewSwitchboardHelperService,
		NewGroupMembersInternalService,
	), fx.Invoke(
		RegisterSwitchboard,
	))
}
