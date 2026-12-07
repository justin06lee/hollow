//go:build darwin

package vz

import (
	"net"
	"testing"
)

func TestLeaseIs(t *testing.T) {
	mac, _ := net.ParseMAC("b6:fe:47:75:9a:ce")
	cases := map[string]bool{
		"1,b6:fe:47:75:9a:ce": true,
		"1,b6:fe:47:75:9a:cf": false,
		// Alpine's: IAID 47:75:9a:ce, then a DUID made on another machine
		"ff,47:75:9a:ce:0:1:0:1:32:a8:d5:6d:aa:bb:cc:dd:ee:ff": true,
		"ff,47:75:9a:cf:0:1:0:1:32:a8:d5:6d:b6:fe:47:75:9a:ce": false,
	}
	for hw, want := range cases {
		if got := leaseIs(hw, mac); got != want {
			t.Errorf("leaseIs(%q) = %v, want %v", hw, got, want)
		}
	}
	zeros, _ := net.ParseMAC("06:00:0a:75:9a:0e")
	if !leaseIs("1,6:0:a:75:9a:e", zeros) {
		t.Error("leading zeros: the leases file drops them")
	}
}
