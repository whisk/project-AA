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

func TestTelemetryRetainsAllSessionLogsAndCommentedSnapshots(t *testing.T) {
	tmpDir := t.TempDir()

	// 1. Create two separate sessions in the same second and flush both; neither should overwrite the other.
	s1 := telemetry.NewSession(telemetry.SessionConfig{
		Enabled:       true,
		Dir:           tmpDir,
		LatestFile:    "latest.json",
		FlushInterval: time.Hour,
		MapName:       "map_one",
		Seed:          11,
		Mode:          "match",
	})
	p1, err := s1.FlushSync("normal_exit", "")
	if err != nil {
		t.Fatalf("s1 FlushSync: %v", err)
	}

	s2 := telemetry.NewSession(telemetry.SessionConfig{
		Enabled:       true,
		Dir:           tmpDir,
		LatestFile:    "latest.json",
		FlushInterval: time.Hour,
		MapName:       "map_two",
		Seed:          22,
		Mode:          "match",
	})

	// Capture two rapid commented F9 snapshots during s2 (same second -> collision-free -01 & -02).
	snapID1, snapJSON1, snapPNG1 := s2.AllocateSnapshotPaths(time.Now())
	if filepath.Dir(snapJSON1) != tmpDir || filepath.Dir(snapPNG1) != tmpDir {
		t.Fatalf("unexpected snapshot paths: %s, %s", snapJSON1, snapPNG1)
	}
	saved1, err := s2.SaveSnapshot("manual_f9", telemetry.SnapshotDetails{
		ID:             snapID1,
		Comment:        "bridge crosses river too diagonally",
		ScreenshotFile: filepath.Base(snapPNG1),
		TriggerTick:    420,
		TriggerTimeSec: 14.0,
		Client: telemetry.ClientSnapshotContext{
			Camera: telemetry.CameraSnapshot{X: 440, Y: 515, OrthoHeight: 72, PitchDeg: 70},
			CursorWorld: &telemetry.CursorWorldInfo{
				X: 442.5, Y: 512.0, Z: 4.3, RawZ: 1.2,
				Surface: "road", OnBridge: true, BridgeID: 2, BridgeSegmentID: 202,
			},
			SelectedUnitIDs: []uint32{7, 8},
		},
	}, snapJSON1)
	if err != nil {
		t.Fatalf("SaveSnapshot #1: %v", err)
	}

	saved2, err := s2.SaveSnapshot("manual_f9", telemetry.SnapshotDetails{
		Comment:        "town buildings look scattered",
		TriggerTick:    450,
		TriggerTimeSec: 15.0,
	}, "")
	if err != nil {
		t.Fatalf("SaveSnapshot #2: %v", err)
	}
	if saved1 == saved2 {
		t.Fatalf("expected distinct snapshot filenames for rapid F9 captures, got %s twice", saved1)
	}

	// ResetForNewMatch must flush s2's finished match and start a fresh persistent session file s2b!
	s2OldPath := s2.SessionPath()
	s2.ResetForNewMatch(33)
	s2NewPath := s2.SessionPath()
	if s2OldPath == s2NewPath {
		t.Fatalf("ResetForNewMatch reused old session file %s", s2OldPath)
	}
	p3, err := s2.FlushSync("normal_exit", "")
	if err != nil {
		t.Fatalf("s2 post-reset FlushSync: %v", err)
	}

	// Verify all three distinct session files persist on disk alongside latest.json!
	if p1 == s2OldPath || p1 == p3 || s2OldPath == p3 {
		t.Fatalf("expected 3 unique session files, got %s, %s, %s", p1, s2OldPath, p3)
	}
	for _, path := range []string{p1, s2OldPath, p3, filepath.Join(tmpDir, "latest.json")} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("expected retained log file %s: %v", path, err)
		}
	}

	// Verify latest.json mirrors the newest post-reset session (seed 33), while s1 still has seed 11!
	d1, err := telemetry.LoadDump(p1)
	if err != nil || d1.Meta.Seed != 11 {
		t.Fatalf("session 1 mismatch: err=%v seed=%d", err, d1.Meta.Seed)
	}
	dLatest, err := telemetry.LoadDump(filepath.Join(tmpDir, "latest.json"))
	if err != nil || dLatest.Meta.Seed != 33 {
		t.Fatalf("latest.json mismatch: err=%v seed=%d", err, dLatest.Meta.Seed)
	}

	// Verify s2's finished session log cross-links both F9 snapshots!
	d2, err := telemetry.LoadDump(s2OldPath)
	if err != nil {
		t.Fatalf("LoadDump(s2OldPath): %v", err)
	}
	if len(d2.Meta.Snapshots) != 2 {
		t.Fatalf("expected 2 snapshot cross-links in s2 session log, got %d", len(d2.Meta.Snapshots))
	}
	if d2.Meta.Snapshots[0].Comment != "bridge crosses river too diagonally" {
		t.Fatalf("unexpected snapshot ref comment: %q", d2.Meta.Snapshots[0].Comment)
	}

	// Verify snapshot #1 round-trips comment, client context, and forward-compatible instant ClipWindow!
	ds1, err := telemetry.LoadDump(saved1)
	if err != nil {
		t.Fatalf("LoadDump(saved1): %v", err)
	}
	if ds1.Snapshot == nil {
		t.Fatalf("expected non-nil Snapshot block in %s", saved1)
	}
	if ds1.Snapshot.Comment != "bridge crosses river too diagonally" ||
		ds1.Snapshot.ScreenshotFile != filepath.Base(snapPNG1) ||
		ds1.Snapshot.ClipWindow.Mode != "instant" ||
		ds1.Snapshot.ClipWindow.StartTick != 420 ||
		ds1.Snapshot.ClipWindow.EndTick != 420 ||
		ds1.Snapshot.Client.CursorWorld == nil ||
		!ds1.Snapshot.Client.CursorWorld.OnBridge ||
		ds1.Snapshot.Client.CursorWorld.BridgeID != 2 {
		t.Fatalf("snapshot #1 fields mismatch: %+v", ds1.Snapshot)
	}
}

func TestSessionUpdateMatchMetaReflectedInSnapshot(t *testing.T) {
	tmpDir := t.TempDir()
	s := telemetry.NewSession(telemetry.SessionConfig{
		Enabled:       true,
		Dir:           tmpDir,
		LatestFile:    "latest.json",
		FlushInterval: time.Hour,
		MapName:       "phase2_main",
		MapWidth:      1024,
		MapHeight:     1024,
		Seed:          42,
		Mode:          "match",
	})

	// Launch a new skirmish with a generated geomorph map and verify F9 snapshots reflect it!
	s.UpdateMatchMeta(
		"abandoned_earth:large:987654",
		1536,
		1152,
		&telemetry.MapSummary{
			Biome:            "abandoned_earth",
			GeneratorVersion: "geomorph-v1",
			SectorCount:      17,
		},
		987654,
		"match",
		[]string{"P1:basic:normal/balanced"},
	)

	saved, err := s.SaveSnapshot("manual_f9", telemetry.SnapshotDetails{
		Comment: "skirmish map metadata check",
	}, "")
	if err != nil {
		t.Fatalf("SaveSnapshot: %v", err)
	}
	dump, err := telemetry.LoadDump(saved)
	if err != nil {
		t.Fatalf("LoadDump: %v", err)
	}
	if dump.Meta.MapName != "abandoned_earth:large:987654" ||
		dump.Meta.MapWidth != 1536 ||
		dump.Meta.MapHeight != 1152 ||
		dump.Meta.Seed != 987654 ||
		dump.Meta.Map == nil ||
		dump.Meta.Map.SectorCount != 17 ||
		dump.Meta.Map.Biome != "abandoned_earth" {
		t.Fatalf("snapshot did not reflect updated match metadata: %+v (map=%+v)", dump.Meta, dump.Meta.Map)
	}
}
