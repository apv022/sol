package replicate

import (
	"testing"

	"github.com/apv022/sol/internal/feeds"
	"github.com/apv022/sol/internal/identity"
)

func TestAnnounceable(t *testing.T) {
	pid := identity.ID(make([]byte, 32))
	other := identity.ID(append(make([]byte, 31), 1))
	for _, c := range []struct {
		feed, mode string
		readable   bool
		ok         bool
	}{
		{pid + "/chat/room", feeds.ModeRead, true, true},
		{pid + "/chat/room", feeds.ModeWrite, true, true},
		{pid + "/chat/room", feeds.ModeCoauthor, true, true},
		{pid + "/chat/room", "", false, true}, // taken back
		{pid + "/chat/room", "", true, false},
		{pid + "/chat/room", "self", true, false},
		{pid + "/" + feeds.InternalApp + "/contacts", feeds.ModeRead, true, false},
		{other + "/chat/room", feeds.ModeRead, true, false},
		{"nonsense", feeds.ModeRead, true, false},
	} {
		if got := announceable(pid, Message{T: MsgFeed, Feed: c.feed, Mode: c.mode, Readable: c.readable}); got != c.ok {
			t.Errorf("%+v: %v", c, got)
		}
	}
}
