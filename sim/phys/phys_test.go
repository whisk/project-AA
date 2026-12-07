package phys_test

import (
	"strings"
	"sync"
	"testing"

	"github.com/whisk/project-aa/data"
	"github.com/whisk/project-aa/mapfmt"
	"github.com/whisk/project-aa/mapgen"
	"github.com/whisk/project-aa/sim/phys"
	"github.com/whisk/project-aa/sim/phys/box2d"
	"github.com/whisk/project-aa/sim/phys/chipmunk"
	"github.com/whisk/project-aa/sim/terrain"
	"github.com/whisk/project-aa/vec"
)

func loadTestTerrain(t *testing.T, sketchSrc string) (*terrain.Terrain, *data.GameData) {
	t.Helper()
	gd, err := data.LoadFrozenFixture()
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}
	sk, err := mapfmt.ParseSketch(strings.NewReader(sketchSrc))
	if err != nil {
		t.Fatalf("ParseSketch: %v", err)
	}
	cfg := mapgen.DefaultRefineConfig("phys-test", 123)
	cfg.LevelHeight = gd.Physics.HeightLevelUnits
	cfg.WaterLevel = gd.Physics.WaterLevel
	cfg.GentleMaxSlope = gd.Physics.GentleMaxSlope
	cfg.MaxSlope = gd.Physics.MaxSlope
	pkg, _, err := mapgen.Refine(sk, cfg)
	if err != nil {
		t.Fatalf("Refine: %v", err)
	}
	return terrain.New(pkg, gd), gd
}

const cliffSketch = `
size 128x128
cell 16
biome temperate
heights
  22220000
  22220000
  22220000
  22220000
  22220000
  22220000
  22220000
  22220000
features
  ........
  ........
  ........
  ........
  ........
  ........
  ........
  ........
markers
  hq 1,4
`

func TestBackendsDeterminismParallelAndMechanics(t *testing.T) {
	ter, gd := loadTestTerrain(t, cliffSketch)

	backends := []struct {
		name string
		fn   phys.Factory
	}{
		{"box2d", box2d.New},
		{"chipmunk", chipmunk.New},
	}

	for _, be := range backends {
		t.Run(be.name, func(t *testing.T) {
			runScenario := func() (hash string, fellAndLanded bool, blockedAtBase bool) {
				w := phys.NewWorld(be.fn(), ter, gd)
				defer w.Destroy()

				// 1. Light tank on high plateau driving east off the cliff (around x=64)
				jumper := w.AddBody(phys.BodySpec{
					Shape:     phys.ShapeBox,
					Radius:    1.5,
					Mass:      10,
					SizeClass: data.SizeS,
					Pos:       vec.V2(46, 48),
					Angle:     0,
					MaxAccel:  24,
				})
				w.SetDrive(jumper, 11.0, 0)

				// 2. Light tank in low valley driving west into the base of the cliff
				climber := w.AddBody(phys.BodySpec{
					Shape:     phys.ShapeBox,
					Radius:    1.5,
					Mass:      10,
					SizeClass: data.SizeS,
					Pos:       vec.V2(84, 80),
					Angle:     3.14159265,
					MaxAccel:  24,
				})
				w.SetDrive(climber, 10.0, 3.14159265)

				// 3. Cluster for blast knockback & airborne pass-over
				for i := 0; i < 12; i++ {
					id := w.AddBody(phys.BodySpec{
						Shape:     phys.ShapeBox,
						Radius:    1.5,
						Mass:      10,
						SizeClass: data.SizeS,
						Pos:       vec.V2(24+float64(i%4)*4.2, 84+float64(i/4)*4.2),
					})
					w.SetDrive(id, 4.0, 0.5)
				}

				sawAirborne := false
				sawLanding := false
				for tick := 0; tick < 240; tick++ {
					if tick == 20 {
						w.Explode(vec.V2(28, 88), 0, 14.0, 220.0, 0.85, 50.0, 999)
					}
					w.StepTick()
					jb, _ := w.Body(jumper)
					if jb.Airborne {
						sawAirborne = true
					}
					for _, le := range w.LastLandings() {
						if le.ID == jumper && le.ImpactSpeed > 6.0 {
							sawLanding = true
						}
					}
				}

				jb, _ := w.Body(jumper)
				cb, _ := w.Body(climber)
				fellAndLanded = sawAirborne && sawLanding && jb.Pos.X > 66 && jb.Z < 6.0
				// Climber must be blocked on the low side (cannot reach plateau height ~16)
				blockedAtBase = cb.Z < 10.0 && cb.Pos.X > 58
				return w.StateHash(), fellAndLanded, blockedAtBase
			}

			h1, fell, blocked := runScenario()
			if !fell {
				t.Fatalf("%s: expected plateau tank to drive off cliff, go airborne, and land in valley", be.name)
			}
			if !blocked {
				t.Fatalf("%s: expected valley tank to be blocked by one-way cliff", be.name)
			}

			// Sequential determinism
			h2, _, _ := runScenario()
			if h1 != h2 {
				t.Fatalf("%s: sequential determinism failed: %s != %s", be.name, h1, h2)
			}

			// Parallel goroutine determinism (8 concurrent worlds, tested under -race too)
			const workers = 8
			hashes := make([]string, workers)
			var wg sync.WaitGroup
			wg.Add(workers)
			for i := 0; i < workers; i++ {
				go func(idx int) {
					defer wg.Done()
					hashes[idx], _, _ = runScenario()
				}(i)
			}
			wg.Wait()
			for i, hi := range hashes {
				if hi != h1 {
					t.Fatalf("%s: parallel worker %d hash mismatch: %s != %s", be.name, i, hi, h1)
				}
			}
		})
	}
}
