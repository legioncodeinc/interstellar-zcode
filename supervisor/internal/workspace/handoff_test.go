package workspace

import (
	"fmt"
	"testing"
	"time"
)

func TestRecentHandoffsBoundedConfirmedOnly(t *testing.T) {
	actor := &Actor{messages: map[string]Message{}}
	for i, role := range []string{"CASE", "LADY", "KIPP", "COOP", "TARS", "unexpected"} {
		actor.messages[fmt.Sprint(i)] = Message{Sender: role, TargetRole: "MOON", Text: "private", State: Delivered, Receipt: &DeliveryReceipt{AcknowledgedAt: time.Unix(int64(i), 0).UTC().Format(time.RFC3339Nano), Confirmed: i != 4}}
	}
	actor.messages["pending"] = Message{Sender: "BRAND", TargetRole: "TARS", State: Pending}
	got := actor.RecentHandoffs()
	if len(got) != 2 || got[0].From != "COOP" || got[1].From != "KIPP" || got[1].To != "MOON" {
		t.Fatalf("handoffs %+v", got)
	}
}
