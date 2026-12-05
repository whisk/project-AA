package capture

import (
	"math"
	"testing"

	"github.com/whisk/project-aa/mapfmt"
	"github.com/whisk/project-aa/vec"
)

func TestCaptureNeutralContestedLeaveResetAndDirectFlip(t *testing.T) {
	specs := []mapfmt.SectorSpec{
		{ID: 0, Name: "home_blue", HomePlayer: 0, HasFlag: false, Income: 8},
		{ID: 1, Name: "mid_flag", HomePlayer: -1, HasFlag: true, FlagPos: vec.V2(50, 50), Income: 4},
	}
	m := NewManager(specs, Config{CaptureRadius: 4.0, CaptureSeconds: 3.0})
	dt := 1.0 / 30.0

	// 1. Blue enters radius for 1.5s -> ~50% progress
	for i := 0; i < 45; i++ {
		flips := m.Step(dt, []Actor{{Team: 0, Pos: vec.V2(52, 50)}})
		if len(flips) != 0 {
			t.Fatalf("unexpected early flip at tick %d", i)
		}
	}
	sec := m.Sectors()[1]
	if sec.Owner != -1 || sec.CapturingTeam != 0 || math.Abs(sec.Progress-0.5) > 0.03 {
		t.Fatalf("expected ~0.5 blue progress, got %+v", sec)
	}

	// 2. Red enters -> contested pauses progress
	savedProg := sec.Progress
	for i := 0; i < 30; i++ {
		flips := m.Step(dt, []Actor{
			{Team: 0, Pos: vec.V2(52, 50)},
			{Team: 1, Pos: vec.V2(48, 50)},
		})
		if len(flips) != 0 {
			t.Fatalf("must not flip while contested")
		}
	}
	sec = m.Sectors()[1]
	if !sec.Contested || math.Abs(sec.Progress-savedProg) > 1e-6 {
		t.Fatalf("expected contested pause at %.3f, got contested=%v prog=%.3f", savedProg, sec.Contested, sec.Progress)
	}

	// 3. Both leave -> progress resets to 0
	m.Step(dt, nil)
	sec = m.Sectors()[1]
	if sec.Contested || sec.Progress != 0 || sec.CapturingTeam != -1 {
		t.Fatalf("expected reset on leave, got %+v", sec)
	}

	// 4. Blue captures uncontested in 3.0s (90 ticks)
	var flips []FlipEvent
	for i := 0; i < 91; i++ {
		flips = append(flips, m.Step(dt, []Actor{{Team: 0, Pos: vec.V2(50, 53.5)}})...)
	}
	if len(flips) != 1 || flips[0].SectorID != 1 || flips[0].OldOwner != -1 || flips[0].NewOwner != 0 {
		t.Fatalf("expected 1 neutral->blue flip, got %+v", flips)
	}
	if m.Owner(1) != 0 {
		t.Fatalf("expected sector 1 owned by blue, got %d", m.Owner(1))
	}

	// 5. Red flips Blue-owned sector straight to Red in 3.0s
	flips = nil
	for i := 0; i < 91; i++ {
		flips = append(flips, m.Step(dt, []Actor{{Team: 1, Pos: vec.V2(50, 47.0)}})...)
	}
	if len(flips) != 1 || flips[0].OldOwner != 0 || flips[0].NewOwner != 1 {
		t.Fatalf("expected direct blue->red flip, got %+v", flips)
	}
	if m.Owner(0) != 0 {
		t.Fatalf("home sector 0 must stay permanently owned by player 0")
	}
}
