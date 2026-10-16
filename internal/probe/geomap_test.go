package probe

import (
	"context"
	"errors"
	"testing"
)

func TestHostOfTargets(t *testing.T) {
	cases := map[[2]string]string{
		{KindHTTP, "https://example.com:8443/path"}: "example.com",
		{KindTCP, "1.2.3.4"}:                        "1.2.3.4",
		{KindTCP, "example.com:22"}:                 "example.com",
		{KindPing, "[2001:db8::1]"}:                 "2001:db8::1",
		{KindDNS, "example.org"}:                    "example.org",
	}
	for input, want := range cases {
		if got := hostOf(input[0], input[1]); got != want {
			t.Errorf("hostOf(%q, %q) = %q, want %q", input[0], input[1], got, want)
		}
	}
	if publicIP(context.Background(), "10.0.0.8") != "" || publicIP(context.Background(), "127.0.0.1") != "" {
		t.Fatal("private addresses must not be placed")
	}
}

func TestNodeLocationPins(t *testing.T) {
	service := newTestService(t)
	ctx := context.Background()
	if err := service.SetNodeLocation(ctx, "nope", &GeoPoint{Lat: 1, Lon: 1}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown node: %v", err)
	}
	if err := service.SetNodeLocation(ctx, PanelNode, &GeoPoint{Lat: 120, Lon: 1}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("bad latitude: %v", err)
	}
	if err := service.SetNodeLocation(ctx, PanelNode, &GeoPoint{Lat: 31.23041, Lon: 121.47371, Place: "上海"}); err != nil {
		t.Fatal(err)
	}
	pin := service.pinnedLocation(ctx, PanelNode)
	if pin == nil || pin.Lat != 31.2304 || pin.Source != "manual" || pin.Place != "上海" {
		t.Fatalf("pin = %+v", pin)
	}
	if err := service.SetNodeLocation(ctx, PanelNode, nil); err != nil || service.pinnedLocation(ctx, PanelNode) != nil {
		t.Fatalf("clear: %v", err)
	}
	ObserveNodeAddress("host-1", " 203.0.113.9 ")
	if observedAddress("host-1") != "203.0.113.9" {
		t.Fatal("observed address not kept")
	}
}
