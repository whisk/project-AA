package telemetry_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/whisk/project-aa/ai"
	"github.com/whisk/project-aa/ai/basic"
	"github.com/whisk/project-aa/data"
	"github.com/whisk/project-aa/mapfmt"
	"github.com/whisk/project-aa/sim"
	"github.com/whisk/project-aa/sim/phys/box2d"
	"github.com/whisk/project-aa/sim/terrain"
	"github.com/whisk/project-aa/telemetry"
	"github.com/whisk/project-aa/vec"
)

func TestTelemetryRecordFlushReloadAndBitExactReplay(t *testing.T) {
	gd, err := data.LoadFrozenFixture()
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}
	pkg, err := mapfmt.ReadPackageFS(data.EmbeddedFS(), "maps/phase1_main")
	if err != nil {
		t.Fatalf("ReadPackageFS: %v", err)
	}
	ter := terrain.New(pkg, gd)

	tmpDir := t.TempDir()
	const seed int64 = 123
	const ticks = 600 // 20s of live AI-vs-AI action

	// 1. Run live AI-vs-AI match while recording telemetry + commands + events + 5s stats
	w1 := sim.NewWorld(ter, gd, sim.WorldConfig{Seed: seed, PhysFactory: box2d.New})
	defer w1.Destroy()
	w1.SpawnStarterSquads()

	p0 := basic.New(0, seed)
	p1 := basic.New(1, seed)
	sess := telemetry.NewSession(telemetry.SessionConfig{
		Enabled:       true,
		Dir:           tmpDir,
		LatestFile:    "latest.json",
		FlushInterval: time.Hour,
		MapName:       "phase1_main",
		MapWidth:      ter.Width,
		MapHeight:     ter.Height,
		Seed:          seed,
		Mode:          "ai-vs-ai",
		PhysBackend:   w1.BackendName(),
		AIProfiles:    []string{p0.Name(), p1.Name()},
	})

	for tick := 0; tick < ticks; tick++ {
		for _, c := range p0.Step(w1) {
			w1.Enqueue(c)
		}
		for _, c := range p1.Step(w1) {
			w1.Enqueue(c)
		}
		w1.Step()
		sess.RecordSimTick(w1, 0.05)
	}
	// Inject an intentional rejected-defence command to verify anomaly logging captures it
	w1.Enqueue(sim.Command{
		Player: 0,
		Kind:   sim.CmdBuildDefence,
		Arg:    "gun_turret",
		Target: vec.V2(float64(ter.Width-10), float64(ter.Height-10)), // enemy half -> rejected!
	})
	w1.Step()
	sess.RecordSimTick(w1, 0.05)

	sess.SetFinalState(w1)
	dumpPath, err := sess.FlushSync("test_done", "")
	if err != nil {
		t.Fatalf("FlushSync: %v", err)
	}
	if _, err := os.Stat(dumpPath); err != nil {
		t.Fatalf("expected dump file at %s: %v", dumpPath, err)
	}

	// Verify named snapshot (F9 path) also succeeds cleanly
	snapPath, err := sess.SaveNamedSnapshot("manual_f9")
	if err != nil {
		t.Fatalf("SaveNamedSnapshot: %v", err)
	}
	if filepath.Dir(snapPath) != tmpDir {
		t.Fatalf("unexpected snapshot path %s", snapPath)
	}

	// 2. Reload dump and verify metadata, stats, anomalies, and recorded commands
	dump, err := telemetry.LoadDump(dumpPath)
	if err != nil {
		t.Fatalf("LoadDump: %v", err)
	}
	if dump.Meta.Seed != seed || dump.Meta.FinalTick != w1.Tick() || dump.Meta.FinalHash != w1.StateHash() {
		t.Fatalf("dump meta mismatch: %+v", dump.Meta)
	}
	if len(dump.Stats) < 4 {
		t.Fatalf("expected >= 4 periodic 5s stats checkpoints over 20s, got %d", len(dump.Stats))
	}
	if len(dump.Commands) < 5 {
		t.Fatalf("expected recorded commands, got %d", len(dump.Commands))
	}
	foundDefReject := false
	for _, a := range dump.Anomalies {
		if a.Kind == "defence_rejected" {
			foundDefReject = true
			break
		}
	}
	if !foundDefReject {
		t.Fatalf("expected defence_rejected anomaly in dump.Anomalies, got %+v", dump.Anomalies)
	}

	// 3. Replay recorded commands via ai.ScriptPlayer and verify BIT-EXACT final StateHash!
	var bCmds, rCmds []sim.Command
	for _, c := range dump.Commands {
		if c.Player == 1 {
			rCmds = append(rCmds, c)
		} else {
			bCmds = append(bCmds, c)
		}
	}
	rp0 := ai.NewScriptPlayer("replay-blue", 0, bCmds)
	rp1 := ai.NewScriptPlayer("replay-red", 1, rCmds)

	w2 := sim.NewWorld(ter, gd, sim.WorldConfig{Seed: dump.Meta.Seed, PhysFactory: box2d.New})
	defer w2.Destroy()
	w2.SpawnStarterSquads()

	for tick := int64(0); tick < dump.Meta.FinalTick; tick++ {
		for _, c := range rp0.Step(w2) {
			w2.Enqueue(c)
		}
		for _, c := range rp1.Step(w2) {
			w2.Enqueue(c)
		}
		w2.Step()
	}

	if w2.StateHash() != dump.Meta.FinalHash {
		t.Fatalf("replay StateHash mismatch!\n  recorded: %s\n  replayed: %s", dump.Meta.FinalHash, w2.StateHash())
	}
}

func TestTelemetryFrameSpikesAndPanicDump(t *testing.T) {
	tmpDir := t.TempDir()
	sess := telemetry.NewSession(telemetry.SessionConfig{
		Enabled:       true,
		Dir:           tmpDir,
		LatestFile:    "latest.json",
		FlushInterval: time.Hour,
		MapName:       "phase1_tiny",
		Seed:          1,
		Mode:          "match",
	})

	// Warm up past 120-frame window-init grace period, then inject a severe shadow hitch + catch-up cap
	for i := 0; i < 125; i++ {
		sess.RecordFrame(telemetry.FrameProfile{
			Tick:      int64(i),
			TotalMS:   16.0,
			ShadowMS:  2.0,
			Scene3DMS: 5.0,
			OverlayMS: 1.0,
			UIMS:      1.0,
		})
	}
	sess.RecordFrame(telemetry.FrameProfile{
		Tick:      126,
		TotalMS:   68.5,
		ShadowMS:  42.0,
		Scene3DMS: 12.0,
		OverlayMS: 2.0,
		UIMS:      1.5,
		SimSteps:  6,
		SimMS:     8.0,
	})

	sum := sess.LiveSummary()
	if sum.SpikeCount < 1 || sum.FrameMaxCulprit != "shadow" {
		t.Fatalf("expected shadow frame spike captured, got summary=%+v", sum)
	}
	if sum.AnomalyCount < 2 { // frame_hitch + sim_catchup_cap
		t.Fatalf("expected frame_hitch and sim_catchup_cap anomalies, got %d", sum.AnomalyCount)
	}

	path, err := sess.FlushSync("panic: test boom", "goroutine 1 [running]:\nfake stack")
	if err != nil {
		t.Fatalf("panic FlushSync: %v", err)
	}
	dump, err := telemetry.LoadDump(path)
	if err != nil {
		t.Fatalf("LoadDump: %v", err)
	}
	if dump.Meta.ExitReason != "panic: test boom" || dump.Meta.PanicStack == "" {
		t.Fatalf("expected panic metadata & stack persisted, got %+v", dump.Meta)
	}
}
