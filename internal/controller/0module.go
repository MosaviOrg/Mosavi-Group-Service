package controller

import "go.uber.org/fx"

func Module() fx.Option {
	return fx.Module("controller",
		fx.Invoke(
			RegisterGroup,
			RegisterGroupNotice,
			RegisterGroupMemberManagement,
			RegisterGroupDataSync,
			RegisterGroupTransferOwner,
			RegisterCron,
			RegisterGroupMembersInternal,
		),
	)
}
