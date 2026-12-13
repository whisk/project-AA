package client

import (
	"math"
	"testing"

	"github.com/whisk/project-aa/data"
	"github.com/whisk/project-aa/mapfmt"
	"github.com/whisk/project-aa/sim/terrain"
	"github.com/whisk/project-aa/vec"
)

func TestCameraPickingTopDownAndTilted(t *testing.T) {
	gd, err := data.LoadFrozenFixture()
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}
	pkg, err := mapfmt.ReadPackageFS(data.EmbeddedFS(), "maps/phase1_main")
	if err != nil {
		t.Fatalf("ReadPackageFS: %v", err)
	}
	ter := terrain.New(pkg, gd)

	// 90-degree straight down picking fallback: centre pixel must pick camera (X, Y) and terrain height.
	cam := NewCamera(ter.Width, ter.Height, 70.0)
	cam.PitchDeg = 90.0
	cam.X, cam.Y = 128, 128
	cam.OrthoHeight = 200

	// Simulate Retina 2x framebuffer (2560x1440 from 1280x720 logical screen)
	fbX, fbY := ScreenToFramebuffer(640, 360, 2.0, 2.0)
	hit, ok := cam.PickTerrain(fbX, fbY, 2560, 1440, ter)
	if !ok {
		t.Fatalf("90-deg pick failed")
	}
	if math.Abs(hit.X-128) > 0.1 || math.Abs(hit.Y-128) > 0.1 {
		t.Fatalf("90-deg centre pick = (%.2f, %.2f), want (128, 128)", hit.X, hit.Y)
	}
	if math.Abs(hit.Z-ter.HeightAt(128, 128)) > 0.1 {
		t.Fatalf("90-deg pick Z = %.2f, want %.2f", hit.Z, ter.HeightAt(128, 128))
	}

	// Supported camera pitches (60, 70, 80 deg) picking via terrain raycast must all hit terrain cleanly.
	for _, pitch := range []float64{60.0, 70.0, 80.0} {
		camTilt := NewCamera(ter.Width, ter.Height, pitch)
		camTilt.X, camTilt.Y = 128, 128
		camTilt.OrthoHeight = 200
		hitTilt, ok := camTilt.PickTerrain(1280, 720, 2560, 1440, ter)
		if !ok {
			t.Fatalf("tilted pick (%.0f deg) failed", pitch)
		}
		if math.Abs(hitTilt.Z-ter.HeightAt(hitTilt.X, hitTilt.Y)) > 0.2 {
			t.Fatalf("tilted pick (%.0f deg) Z = %.2f != terrain height %.2f", pitch, hitTilt.Z, ter.HeightAt(hitTilt.X, hitTilt.Y))
		}
	}

	// Out-of-range pitch clamps cleanly into [60, 80]
	camClamp := NewCamera(ter.Width, ter.Height, 70.0)
	camClamp.PitchDeg = 95.0
	camClamp.Clamp()
	if camClamp.PitchDeg != MaxCameraPitchDeg {
		t.Fatalf("expected pitch clamped to %.0f, got %.1f", MaxCameraPitchDeg, camClamp.PitchDeg)
	}
}

func TestDefaultHQCameraPosSelectsPlayerZeroRegardlessOfOrder(t *testing.T) {
	bluePos := vec.V2(40, 60)
	redPos := vec.V2(460, 440)
	ter := &terrain.Terrain{
		Width:  512,
		Height: 512,
		Meta: mapfmt.MapMeta{
			// Intentionally list Red (Player 1) before Blue (Player 0).
			HQs: []mapfmt.HQSpec{
				{Player: 1, SectorID: 0, Pos: redPos},
				{Player: 0, SectorID: 5, Pos: bluePos},
			},
		},
	}

	got, ok := DefaultHQCameraPos(ter, 0)
	if !ok {
		t.Fatalf("DefaultHQCameraPos(ter, 0) returned ok=false")
	}
	if got.Dist(bluePos) > 15.0 || got.Dist(bluePos) < 13.0 {
		t.Fatalf("expected camera near Blue HQ (%.1f, %.1f) nudged 14u inward, got (%.1f, %.1f) (distBlue=%.1f, distRed=%.1f)",
			bluePos.X, bluePos.Y, got.X, got.Y, got.Dist(bluePos), got.Dist(redPos))
	}
	// Must nudge inward toward map center (256, 256), so both X and Y should increase from (40, 60).
	if got.X <= bluePos.X || got.Y <= bluePos.Y {
		t.Fatalf("expected inward nudge toward center (256,256), got (%.1f, %.1f) from (%.1f, %.1f)",
			got.X, got.Y, bluePos.X, bluePos.Y)
	}
}
