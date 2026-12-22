package client

import (
	"testing"

	"github.com/whisk/project-aa/sim"
	"github.com/whisk/project-aa/vec"
)

func TestAlertManagerFilterAndTabJump(t *testing.T) {
	var am alertManager
	cam := NewCamera(256, 256, 70)

	filter := AlertSettings{
		UnderAttack: true,
		Sectors:     true,
		Structures:  true,
		Domination:  true,
		UnitReady:   false, // disabled
	}

	am.Ingest([]sim.SimEvent{
		{Kind: "unit_ready", Team: 0, Pos: vec.V2(40, 40), Detail: "Light Tank ready"},
		{Kind: "under_attack", Team: 1, Pos: vec.V2(90, 90), Detail: "Red units under attack"}, // enemy team ignored
		{Kind: "under_attack", Team: 0, Pos: vec.V2(110, 120), Detail: "Units under attack"},
		{Kind: "sector_captured", Team: 0, Pos: vec.V2(160, 180), Detail: "Captured North Ridge"},
	}, 0, false, filter)

	if len(am.feed) != 2 {
		t.Fatalf("expected 2 filtered alerts, got %d", len(am.feed))
	}
	if len(am.pings) != 2 {
		t.Fatalf("expected 2 minimap pings, got %d", len(am.pings))
	}

	// First Tab jumps to newest alert (160, 180)
	if !am.JumpToNext(cam) {
		t.Fatalf("expected JumpToNext to succeed")
	}
	if cam.X != 160 || cam.Y != 180 {
		t.Fatalf("expected camera at (160,180), got (%.1f,%.1f)", cam.X, cam.Y)
	}

	// Second Tab cycles backward to earlier alert (110, 120)
	if !am.JumpToNext(cam) {
		t.Fatalf("expected second JumpToNext to succeed")
	}
	if cam.X != 110 || cam.Y != 120 {
		t.Fatalf("expected camera at (110,120), got (%.1f,%.1f)", cam.X, cam.Y)
	}

	// Aging past 6.5 s clears visible feed while keeping Tab jump history (<30 s)
	am.Update(6.5)
	if len(am.feed) != 0 {
		t.Fatalf("expected visible feed expired after 6.5s, got %d", len(am.feed))
	}
	if len(am.history) != 2 {
		t.Fatalf("expected history retained for Tab jump, got %d", len(am.history))
	}
}

func TestAlertManagerFacilityAndRadarEvents(t *testing.T) {
	filter := AlertSettings{UnderAttack: true, Structures: true}
	for _, kind := range []string{"radar_contact", "facility_module_collapsed", "facility_module_rebuilt"} {
		if !alertAllowedByFilter(kind, filter) {
			t.Errorf("expected alert kind %q to be allowed by filter", kind)
		}
	}
}
