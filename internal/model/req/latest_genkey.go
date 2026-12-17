package req

// GroupGenkeyUpdateParams are the path parameters for the group owner / admin to get the latest genkey
type GroupGenkeyUpdateParams struct {
	GroupID string `uri:"group_id" binding:"required"` // Group ID
}
