package controller

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"
)

// Oversized client lists are refused with 6400 before the handler calls its service: the controllers below have no
// services at all (nil), so reaching one would panic.
func TestOversizedListsRefusedBeforeService(t *testing.T) {
	gin.SetMode(gin.TestMode)
	groupList := func(n int) string {
		items := make([]string, n)
		for i := range items {
			items[i] = fmt.Sprintf(`{"groupId":"g%d"}`, i)
		}
		return `{"groupList":[` + strings.Join(items, ",") + `]}`
	}
	events := `{"seed":"s","genPubkey":"p","memberGenkeyList":[],"metadata":{"name":"n","requireReview":true},"eventList":[` +
		strings.TrimSuffix(strings.Repeat(`"e",`, constants.EventListMaxCount+1), ",") + `]}`

	cases := []struct {
		name    string
		handler gin.HandlerFunc
		url     string
		body    string
		field   string
	}{
		{"upgrade", (&Group{}).UpgradeGroups, "/x", groupList(constants.DefaultMaxUpgradeGroupListItems + 1), "groupList"},
		{"create", (&Group{}).CreateGroup, "/x", events, "eventList"},
		{"genkey list", GroupDataSync{}.GetGenkeyList, "/x?requestId=r1", groupList(constants.DefaultMaxSyncGroupListItems + 1), "groupList"},
		{"metadata list", GroupDataSync{}.GetMetadataList, "/x?requestId=r1", groupList(constants.DefaultMaxSyncGroupListItems + 1), "groupList"},
		{"member list", GroupDataSync{}.GetGroupMemberList, "/x?requestId=r1", groupList(constants.DefaultMaxSyncGroupListItems + 1), "groupList"},
		{"remove notices", (&GroupNotice{}).RemoveGroupNotices, "/x", `{"noticeIds":[` +
			strings.TrimSuffix(strings.Repeat(`"n",`, constants.GroupNoticeMaxPerUser+1), ",") + `]}`, "noticeIds"},
	}
	for _, c := range cases {
		r := gin.New()
		r.POST("/x", c.handler)
		w := httptest.NewRecorder()
		httpReq := httptest.NewRequest(http.MethodPost, c.url, strings.NewReader(c.body))
		httpReq.Header.Set("Content-Type", "application/json")
		httpReq.Header.Set(constants.HeaderPubkey, strings.Repeat("ab", 32))
		r.ServeHTTP(w, httpReq)
		var out struct {
			Code int    `json:"code"`
			Msg  string `json:"msg"`
		}
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		if out.Code != 6400 || !strings.HasPrefix(out.Msg, c.field+": too many") {
			t.Errorf("%s: want 6400 on %s, got %d %q (HTTP %d)", c.name, c.field, out.Code, out.Msg, w.Code)
		}
	}
}
