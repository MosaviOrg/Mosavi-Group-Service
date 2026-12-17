package res

// MemberGenkeyItem is the genkey information of a member
type MemberGenkeyItem struct {
	GroupID   string `json:"groupId" example:"groupA"`             // Group ID
	Action    string `json:"action,omitempty" example:"join"`      // Action type (join/leave/rename, etc.)
	Alias     string `json:"alias,omitempty" example:"AAA"`        // Alias
	SortID    int64  `json:"sortId" example:"121"`                 // Sort ID
	MemberVer int64  `json:"memberVer" example:"121"`              // Member version
	Pubkey    string `json:"pubkey" example:"pubkey123"`           // Member public key
	Status    string `json:"status,omitempty" example:"unhandled"` // "unhandled" means whether the group key was updated by a generation change; lets admins decide whether a generation change is needed
	Role      string `json:"role,omitempty" example:"admin"`       // Role (admin/member)
}

// GroupMemberListResponse is the get member list response
type GroupMemberListResponse struct {
	Index      *string            `json:"index,omitempty"` // Index for the next request (absent when the end has been reached)
	MemberList []MemberGenkeyItem `json:"memberList"`      // Member list
}

// CurrentMemberItem is the current member information (for testing)
type CurrentMemberItem struct {
	GroupID      string `json:"groupId"`      // group ID
	MemberPubkey string `json:"memberPubkey"` // Member public key
	JoinVer      int64  `json:"joinVer"`      // Join version
	JoinedAt     int64  `json:"joinedAt"`     // Join time (millisecond timestamp)
}

// CurrentMembersResponse is the get current member list response (for testing)
type CurrentMembersResponse struct {
	Members []CurrentMemberItem `json:"members"` // Current member list
}
