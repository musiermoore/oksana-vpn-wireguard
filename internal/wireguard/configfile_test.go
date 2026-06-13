package wireguard

import (
	"strings"
	"testing"
)

func TestAppendPeerBlock(t *testing.T) {
	input := "[Interface]\nListenPort = 51820\n"
	block := buildPeerBlock("user_1", "pub", "psk", "10.7.0.2/32", "")

	got := appendPeerBlock(input, block)
	if want := "[Interface]\nListenPort = 51820\n\n# BEGIN_PEER user_1"; got[:len(want)] != want {
		t.Fatalf("unexpected peer block append result:\n%s", got)
	}
}

func TestRemovePeerBlock(t *testing.T) {
	input := "[Interface]\nListenPort = 51820\n\n# BEGIN_PEER user_1\n[Peer]\nPublicKey = pub\nPresharedKey = psk\nAllowedIPs = 10.7.0.2/32\n# END_PEER user_1\n\n# BEGIN_PEER user_2\n[Peer]\nPublicKey = pub2\nPresharedKey = psk2\nAllowedIPs = 10.7.0.3/32\n# END_PEER user_2\n"

	got, removed := removePeerBlock(input, "user_1")
	if !removed {
		t.Fatal("expected peer block to be removed")
	}
	if got == input {
		t.Fatal("expected updated content to change")
	}
	if want := "# BEGIN_PEER user_2"; !strings.Contains(got, want) {
		t.Fatalf("expected %q to stay in config", want)
	}
	if strings.Contains(got, "# BEGIN_PEER user_1") {
		t.Fatal("expected user_1 block to be removed")
	}
}

func TestFirstIPIPv4(t *testing.T) {
	got, err := firstIP("10.7.0.0/24")
	if err != nil {
		t.Fatal(err)
	}

	if got != "10.7.0.1/24" {
		t.Fatalf("unexpected first IPv4 address: %s", got)
	}
}
