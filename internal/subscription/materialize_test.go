package subscription

import (
	"testing"

	"github.com/shusfun/weir/internal/kernelconf/model"
)

func TestMaterializeKeepsIdentityAndPositionTags(t *testing.T) {
	first, err := ParseLink("trojan://pw1@a.example:443#alpha")
	if err != nil {
		t.Fatal(err)
	}
	second, err := ParseLink("trojan://pw2@b.example:443#beta")
	if err != nil {
		t.Fatal(err)
	}
	third, err := ParseLink("trojan://pw3@c.example:443#alpha")
	if err != nil {
		t.Fatal(err)
	}

	created, ids := Materialize(9, []ParsedLink{first, second, third}, nil, "sub9-")
	if len(created) != 3 || len(ids) != 3 {
		t.Fatalf("got %d nodes and %d identities, want 3 each", len(created), len(ids))
	}
	if created[0].Tag != "sub9-alpha" || created[2].Tag != "sub9-alpha-2" {
		t.Fatalf("deduplicated tags mismatch: %q, %q", created[0].Tag, created[2].Tag)
	}

	existing := []model.Outbound{
		{ID: 21, Tag: "id-match", Source: model.OutboundSourceSubscription, SubscriptionID: 9, SubscriptionIdentity: ids[1], Sort: 20},
		{ID: 20, Tag: "pos-match", Source: model.OutboundSourceSubscription, SubscriptionID: 9, SubscriptionIdentity: "stale", Sort: 10},
	}
	reconciled, _ := Materialize(9, []ParsedLink{first, second}, existing, "sub9-")
	if reconciled[0].ID != 20 || reconciled[0].Tag != "pos-match" {
		t.Fatalf("expected position match reuse, got %+v", reconciled[0])
	}
	if reconciled[1].ID != 21 || reconciled[1].Tag != "id-match" {
		t.Fatalf("expected identity match reuse, got %+v", reconciled[1])
	}
}
