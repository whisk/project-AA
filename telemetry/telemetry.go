package telemetry

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"sync"
	"time"

	"github.com/whisk/project-aa/sim"
	"github.com/whisk/project-aa/vec"
)

const (
	ringCapacity  = 300 // ~10s of sim ticks (30 Hz) or ~5s of frames (60 fps)
	maxAnomalies  = 500
	maxSpikes     = 250
	maxEvents     = 1000
	maxStatsPts   = 1200 // up to 100 minutes at 5s intervals
	maxRecordedCm = 50000

	simSpikeThresholdMS   = 8.0
	simSevereThresholdMS  = 16.0
	aiSpikeThresholdMS    = 5.0
	frameSpikeThresholdMS = 33.3
	frameSevereThreshMS   = 55.0
)

// SessionConfig configures where and how frequently telemetry dumps are written.
type SessionConfig struct {
	Enabled       bool
	Dir           string        // default ".rts-logs"
	LatestFile    string        // default "latest.json"
	FlushInterval time.Duration // default 15s (0 = periodic disabled, exit/F9 still flushes)

	MapName     string
	MapWidth    int
	MapHeight   int
	Map         *MapSummary
	Seed        int64
	Mode        string // "match", "sandbox", "ai-vs-ai", "headless", "replay"
	PhysBackend string
	AIProfiles  []string
}

// MapFactoryInfo captures a factory's placement and type in the telemetry map summary.
type MapFactoryInfo struct {
	ID       int      `json:"id"`
	Kind     string   `json:"kind"`
	SectorID int      `json:"sectorId"`
	Pos      vec.Vec2 `json:"pos"`
}

// MapSummary logs the map's biome, generator version, heightmap hash, generation parameters,
// and strategic layout (HQs, factories, counts) so every match can be audited or reproduced.
type MapSummary struct {
	Biome                 string           `json:"biome,omitempty"`
	GeneratorVersion      string           `json:"generatorVersion,omitempty"`
	HeightmapHash         string           `json:"heightmapHash,omitempty"`
	Parameters            map[string]any   `json:"parameters,omitempty"`
	SectorCount           int              `json:"sectorCount"`
	TreeCount             int              `json:"treeCount"`
	ObstacleCount         int              `json:"obstacleCount"`
	BattleWreckCount      int              `json:"battleWreckCount,omitempty"`
	AbandonedVehicleCount int              `json:"abandonedVehicleCount,omitempty"`
	HQs                   []vec.Vec2       `json:"hqs,omitempty"`
	Factories             []MapFactoryInfo `json:"factories,omitempty"`
	Mapgen                any              `json:"mapgen,omitempty"`
}

// SnapshotRef is a lightweight cross-link stored in SessionMeta.Snapshots so any game log
// indexes all F9 feedback snapshots captured during that session.
type SnapshotRef struct {
	ID       string  `json:"id"`
	Tick     int64   `json:"tick"`
	TimeSec  float64 `json:"timeSec"`
	Comment  string  `json:"comment,omitempty"`
	JSONFile string  `json:"jsonFile"`
	PNGFile  string  `json:"pngFile,omitempty"`
}

// CameraSnapshot records exact camera coordinates (usable with ./rts -camera X,Y,OrthoHeight).
type CameraSnapshot struct {
	X           float64 `json:"x"`
	Y           float64 `json:"y"`
	OrthoHeight float64 `json:"orthoHeight"`
	PitchDeg    float64 `json:"pitchDeg"`
}

// WindowSnapshot captures logical screen and HiDPI render framebuffer dimensions.
type WindowSnapshot struct {
	ScreenW int `json:"screenW"`
	ScreenH int `json:"screenH"`
	RenderW int `json:"renderW"`
	RenderH int `json:"renderH"`
}

// CursorWorldInfo records terrain, bridge, and sector properties directly under the cursor.
type CursorWorldInfo struct {
	X               float64 `json:"x"`
	Y               float64 `json:"y"`
	Z               float64 `json:"z"`
	RawZ            float64 `json:"rawZ"`
	Surface         string  `json:"surface,omitempty"`
	Slope           float64 `json:"slope"`
	SectorID        int     `json:"sectorId"`
	SectorName      string  `json:"sectorName,omitempty"`
	OnBridge        bool    `json:"onBridge,omitempty"`
	BridgeID        int     `json:"bridgeId,omitempty"`
	BridgeSegmentID int     `json:"bridgeSegmentId,omitempty"`
}

// SnapshotUnitInfo is a compact diagnostic digest of a selected, hovered, or cursor-nearby entity.
type SnapshotUnitInfo struct {
	ID         uint32   `json:"id"`
	TypeKey    string   `json:"typeKey"`
	Kind       string   `json:"kind"`
	Team       int      `json:"team"`
	Pos        vec.Vec2 `json:"pos"`
	Z          float64  `json:"z"`
	Vel        vec.Vec2 `json:"vel,omitempty"`
	Angle      float64  `json:"angle"`
	HP         float64  `json:"hp"`
	MaxHP      float64  `json:"maxHp"`
	Behavior   string   `json:"behavior,omitempty"`
	Order      string   `json:"order,omitempty"`
	FireStance string   `json:"fireStance,omitempty"`
	MoveStance string   `json:"moveStance,omitempty"`
	TargetID   uint32   `json:"targetId,omitempty"`
	Airborne   bool     `json:"airborne,omitempty"`
	Wreck      bool     `json:"wreck,omitempty"`
}

// ClientSnapshotContext captures the complete visual, UI, cursor, and entity context at F9 capture time.
type ClientSnapshotContext struct {
	Camera           CameraSnapshot     `json:"camera"`
	Window           WindowSnapshot     `json:"window"`
	Paused           bool               `json:"paused"`
	GameSpeed        float64            `json:"gameSpeed"`
	Isolines         string             `json:"isolines,omitempty"`
	PerfMode         int                `json:"perfMode,omitempty"`
	ActiveAIOverlays []string           `json:"activeAiOverlays,omitempty"`
	ArmedOrder       string             `json:"armedOrder,omitempty"`
	ArmedDefence     string             `json:"armedDefence,omitempty"`
	CursorScreen     vec.Vec2           `json:"cursorScreen"`
	CursorWorld      *CursorWorldInfo   `json:"cursorWorld,omitempty"`
	SelectedUnitIDs  []uint32           `json:"selectedUnitIds,omitempty"`
	HoveredUnitID    uint32             `json:"hoveredUnitId,omitempty"`
	HoveredFactoryID uint32             `json:"hoveredFactoryId,omitempty"`
	FocusUnits       []SnapshotUnitInfo `json:"focusUnits,omitempty"`
}

// SnapshotClipWindow records the temporal recording bounds around a snapshot trigger.
// Currently emitted in "instant" mode (StartTick == TriggerTick == EndTick); designed so a future
// ±N-second rolling clip recorder can populate PastSec/FutureSec/StartTick/EndTick/KeyframeFile
// without breaking existing snapshot readers or -replay.
type SnapshotClipWindow struct {
	Mode         string  `json:"mode"` // "instant" | "rolling_window"
	PastSec      float64 `json:"pastSec,omitempty"`
	FutureSec    float64 `json:"futureSec,omitempty"`
	StartTick    int64   `json:"startTick"`
	TriggerTick  int64   `json:"triggerTick"`
	EndTick      int64   `json:"endTick"`
	KeyframeFile string  `json:"keyframeFile,omitempty"`
}

// SnapshotDetails attaches human feedback, paired PNG path, live client state, and temporal window
// metadata to an F9 debug snapshot dump.
type SnapshotDetails struct {
	ID               string                `json:"id"`
	SessionID        string                `json:"sessionId"`
	CapturedAt       string                `json:"capturedAt"`
	Comment          string                `json:"comment,omitempty"`
	ScreenshotFile   string                `json:"screenshotFile,omitempty"`
	TriggerTick      int64                 `json:"triggerTick"`
	TriggerTimeSec   float64               `json:"triggerTimeSec"`
	TriggerStateHash string                `json:"triggerStateHash,omitempty"`
	Client           ClientSnapshotContext `json:"client"`
	ClipWindow       SnapshotClipWindow    `json:"clipWindow"`
}

// SessionMeta captures match identity and termination status.
type SessionMeta struct {
	SessionID   string        `json:"sessionId,omitempty"`
	SessionFile string        `json:"sessionFile,omitempty"`
	StartedAt   string        `json:"startedAt"`
	UpdatedAt   string        `json:"updatedAt"`
	MapName     string        `json:"mapName"`
	MapWidth    int           `json:"mapWidth"`
	MapHeight   int           `json:"mapHeight"`
	Map         *MapSummary   `json:"map,omitempty"`
	Seed        int64         `json:"seed"`
	Mode        string        `json:"mode"`
	PhysBackend string        `json:"physBackend"`
	AIProfiles  []string      `json:"aiProfiles,omitempty"`
	Winner      int           `json:"winner"`
	FinalTick   int64         `json:"finalTick"`
	FinalHash   string        `json:"finalHash,omitempty"`
	ExitReason  string        `json:"exitReason,omitempty"`
	PanicStack  string        `json:"panicStack,omitempty"`
	Snapshots   []SnapshotRef `json:"snapshots,omitempty"`
}

// FrameProfile holds per-frame client timing and GC telemetry.
type FrameProfile struct {
	Tick         int64   `json:"tick"`
	TotalMS      float64 `json:"totalMs"`
	ShadowMS     float64 `json:"shadowMs"`
	Scene3DMS    float64 `json:"scene3dMs"`
	OverlayMS    float64 `json:"overlayMs"`
	UIMS         float64 `json:"uiMs"`
	SimMS        float64 `json:"simMs"`
	AIMS         float64 `json:"aiMs"`
	SimSteps     int     `json:"simSteps"`
	VisibleItems int     `json:"visibleItems"`
	OrthoHeight  float64 `json:"orthoHeight"`
	HeapMB       float64 `json:"heapMb"`
	GCDelta      uint32  `json:"gcDelta"`
}

// SpikeRecord logs a sim, AI, or render latency spike with culprit attribution.
type SpikeRecord struct {
	Kind       string  `json:"kind"` // "sim", "ai", "frame"
	Tick       int64   `json:"tick"`
	TimeSec    float64 `json:"timeSec"`
	DurationMS float64 `json:"durationMs"`
	Culprit    string  `json:"culprit"`
	Detail     string  `json:"detail"`
}

// AnomalyRecord logs any runtime condition that should not occur under normal operation.
type AnomalyRecord struct {
	Tick     int64             `json:"tick"`
	TimeSec  float64           `json:"timeSec"`
	Severity sim.EventSeverity `json:"severity"`
	Source   string            `json:"source"` // "sim", "ai", "client", "runtime"
	Kind     string            `json:"kind"`
	Team     int               `json:"team"`
	UnitID   uint32            `json:"unitId,omitempty"`
	Pos      vec.Vec2          `json:"pos,omitempty"`
	Detail   string            `json:"detail"`
}

// PlayerStats summarizes one player's economy and army at a 5-second checkpoint.
type PlayerStats struct {
	Stored     float64 `json:"stored"`
	Income     float64 `json:"income"`
	Demand     float64 `json:"demand"`
	Efficiency float64 `json:"efficiency"`
	Sectors    int     `json:"sectors"`
	Units      int     `json:"units"`
	ArmyValue  float64 `json:"armyValue"`
}

// MatchStatsPoint records per-player match metrics every 5 seconds of simulation time.
type MatchStatsPoint struct {
	Tick     int64          `json:"tick"`
	TimeSec  float64        `json:"timeSec"`
	Players  [2]PlayerStats `json:"players"`
	Wrecks   int            `json:"wrecks"`
	SimAvgMS float64        `json:"simAvgMs"`
	SimMaxMS float64        `json:"simMaxMs"`
}

// LiveSummary is a lightweight snapshot displayed by the client F5 telemetry overlay
// and persisted at the top of SessionDump.
type LiveSummary struct {
	SimAvgMS        float64 `json:"simAvgMs"`
	SimP95MS        float64 `json:"simP95Ms"`
	SimMaxMS        float64 `json:"simMaxMs"`
	SimMaxCulprit   string  `json:"simMaxCulprit"`
	PathAvgMS       float64 `json:"pathAvgMs"`
	PhysAvgMS       float64 `json:"physAvgMs"`
	CombatAvgMS     float64 `json:"combatAvgMs"`
	EconAvgMS       float64 `json:"econAvgMs"`
	AIAvgMS         float64 `json:"aiAvgMs"`
	FrameAvgMS      float64 `json:"frameAvgMs"`
	FrameP95MS      float64 `json:"frameP95Ms"`
	FrameMaxMS      float64 `json:"frameMaxMs"`
	FrameMaxCulprit string  `json:"frameMaxCulprit"`
	ShadowAvgMS     float64 `json:"shadowAvgMs"`
	Scene3DAvgMS    float64 `json:"scene3dAvgMs"`
	OverlayAvgMS    float64 `json:"overlayAvgMs"`
	UIAvgMS         float64 `json:"uiAvgMs"`
	HeapMB          float64 `json:"heapMb"`
	NumGC           uint32  `json:"numGc"`
	AnomalyCount    int     `json:"anomalyCount"`
	SpikeCount      int     `json:"spikeCount"`
	CommandCount    int     `json:"commandCount"`
	LastAnomaly     string  `json:"lastAnomaly,omitempty"`
	LastDumpPath    string  `json:"lastDumpPath,omitempty"`
}

// SessionDump is the atomic JSON payload saved to .rts-logs/session-*.json, latest.json, and F9 snapshots.
// Anomalies and Spikes are placed near the top for rapid inspection.
type SessionDump struct {
	Meta      SessionMeta       `json:"meta"`
	Snapshot  *SnapshotDetails  `json:"snapshot,omitempty"`
	Summary   LiveSummary       `json:"summary"`
	Anomalies []AnomalyRecord   `json:"anomalies"`
	Spikes    []SpikeRecord     `json:"spikes"`
	Events    []sim.SimEvent    `json:"events"`
	Stats     []MatchStatsPoint `json:"stats"`
	Commands  []sim.Command     `json:"commands"`
}

type simRingEntry struct {
	prof sim.TickProfile
	aiMS float64
}

// Session accumulates in-memory telemetry, anomalies, match stats, and deterministic commands,
// and flushes atomic JSON snapshots periodically and on exit/signal/panic/F9.
type Session struct {
	mu      sync.Mutex
	flushMu sync.Mutex

	cfg         SessionConfig
	meta        SessionMeta
	sessionFile string // persistent per-session log basename (e.g. session-20261214-221015-01.json)
	snapSeq     int    // monotonic fallback sequence for collision-free snapshot naming

	simRing   [ringCapacity]simRingEntry
	simHead   int
	simCount  int
	simMaxMS  float64
	simMaxCul string

	frameRing   [ringCapacity]FrameProfile
	frameHead   int
	frameCount  int
	totalFrames int64
	frameMaxMS  float64
	frameMaxCul string

	// Rolling 5s interval accumulators for MatchStatsPoint
	winSimSumMS float64
	winSimCnt   int
	winSimMaxMS float64
	lastStatTk  int64

	lastTickRate int
	lastHeapMB   float64
	lastNumGC    uint32
	lastDumpPath string

	anomalies []AnomalyRecord
	spikes    []SpikeRecord
	events    []sim.SimEvent
	stats     []MatchStatsPoint
	commands  []sim.Command

	lastFlush    time.Time
	asyncPending bool
	wg           sync.WaitGroup
}

// NewSession constructs a new in-memory telemetry session.
func NewSession(cfg SessionConfig) *Session {
	if cfg.Dir == "" {
		cfg.Dir = ".rts-logs"
	}
	if cfg.LatestFile == "" {
		cfg.LatestFile = "latest.json"
	}
	if cfg.FlushInterval == 0 && cfg.Enabled {
		cfg.FlushInterval = 15 * time.Second
	}
	now := time.Now()
	sessID, sessFile := allocateUniqueFile(cfg.Dir, "session", now, ".json")
	s := &Session{
		cfg:         cfg,
		sessionFile: sessFile,
		meta: SessionMeta{
			SessionID:   sessID,
			SessionFile: sessFile,
			StartedAt:   now.UTC().Format(time.RFC3339),
			UpdatedAt:   now.UTC().Format(time.RFC3339),
			MapName:     cfg.MapName,
			MapWidth:    cfg.MapWidth,
			MapHeight:   cfg.MapHeight,
			Map:         cfg.Map,
			Seed:        cfg.Seed,
			Mode:        cfg.Mode,
			PhysBackend: cfg.PhysBackend,
			AIProfiles:  append([]string(nil), cfg.AIProfiles...),
			Winner:      -1,
		},
		lastStatTk:   -150,
		lastTickRate: 30,
		lastFlush:    now,
	}
	return s
}

// UpdateMatchMeta refreshes the session's active map, seed, mode, and AI profiles whenever a new
// skirmish or replay is launched from the in-game UI so F9 snapshots always record the live match.
func (s *Session) UpdateMatchMeta(mapName string, mapWidth, mapHeight int, mapSummary *MapSummary, seed int64, mode string, aiProfiles []string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.meta.MapName = mapName
	s.meta.MapWidth = mapWidth
	s.meta.MapHeight = mapHeight
	s.meta.Map = mapSummary
	s.meta.Seed = seed
	if mode != "" {
		s.meta.Mode = mode
	}
	s.meta.AIProfiles = append([]string(nil), aiProfiles...)
	s.meta.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	s.mu.Unlock()
}

// SessionPath returns the permanent per-game log file path (e.g. .rts-logs/session-YYYYMMDD-HHMMSS-01.json).
func (s *Session) SessionPath() string {
	if s == nil {
		return ""
	}
	s.mu.Lock()
	sf := s.sessionFile
	s.mu.Unlock()
	if sf == "" {
		return s.LatestPath()
	}
	return filepath.Join(s.cfg.Dir, sf)
}

// Dir returns the directory where session logs and snapshots are written.
func (s *Session) Dir() string {
	if s == nil {
		return ".rts-logs"
	}
	return s.cfg.Dir
}

// SessionID returns the unique identifier for the current match/session log.
func (s *Session) SessionID() string {
	if s == nil {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.meta.SessionID
}

// LatestPath returns the full path of the rolling latest-run log file.
func (s *Session) LatestPath() string {
	if s == nil {
		return ""
	}
	return filepath.Join(s.cfg.Dir, s.cfg.LatestFile)
}

// ResetForNewMatch flushes the current match and resets buffers for a fresh restart.
func (s *Session) ResetForNewMatch(seed int64) {
	if s == nil {
		return
	}
	if s.cfg.Enabled {
		_, _ = s.FlushSync("match_restart", "")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	sessID, sessFile := allocateUniqueFile(s.cfg.Dir, "session", now, ".json")
	s.sessionFile = sessFile
	s.meta.SessionID = sessID
	s.meta.SessionFile = sessFile
	s.meta.StartedAt = now.UTC().Format(time.RFC3339)
	s.meta.UpdatedAt = s.meta.StartedAt
	if seed != 0 {
		s.meta.Seed = seed
	}
	s.meta.Winner = -1
	s.meta.FinalTick = 0
	s.meta.FinalHash = ""
	s.meta.ExitReason = ""
	s.meta.PanicStack = ""
	s.meta.Snapshots = nil
	s.simHead = 0
	s.simCount = 0
	s.simMaxMS = 0
	s.simMaxCul = ""
	s.frameHead = 0
	s.frameCount = 0
	s.totalFrames = 0
	s.frameMaxMS = 0
	s.frameMaxCul = ""
	s.winSimSumMS = 0
	s.winSimCnt = 0
	s.winSimMaxMS = 0
	s.lastStatTk = -150
	s.anomalies = s.anomalies[:0]
	s.spikes = s.spikes[:0]
	s.events = s.events[:0]
	s.stats = s.stats[:0]
	s.commands = s.commands[:0]
	s.lastFlush = now
}

// RecordSimTick captures one completed simulation tick's profile, applied commands, sparse events,
// anomalies, latency spikes, and 5-second match stats checkpoints.
func (s *Session) RecordSimTick(w *sim.World, aiMS float64) {
	if s == nil || w == nil {
		return
	}
	prof := w.LastTickProfile()
	evts := w.DrainEvents()
	cmds := w.DrainAppliedCommands()
	tickRate := w.GameData().Physics.TickRate
	if tickRate <= 0 {
		tickRate = 30
	}
	timeSec := float64(prof.Tick) / float64(tickRate)
	totalMS := float64(prof.TotalUS) / 1000.0

	// Decide whether a 5-second stats sample is due (done before locking to avoid holding lock across Units())
	needStats := prof.Tick == 0 || prof.Tick-s.lastStatTk >= int64(tickRate*5)
	var statPt MatchStatsPoint
	if needStats {
		statPt = buildStatsPoint(w, prof.Tick, timeSec)
	}

	s.mu.Lock()
	s.lastTickRate = tickRate
	s.meta.FinalTick = w.Tick()
	s.meta.Winner = w.Winner()

	s.simRing[s.simHead] = simRingEntry{prof: prof, aiMS: aiMS}
	s.simHead = (s.simHead + 1) % ringCapacity
	if s.simCount < ringCapacity {
		s.simCount++
	}

	s.winSimSumMS += totalMS
	s.winSimCnt++
	if totalMS > s.winSimMaxMS {
		s.winSimMaxMS = totalMS
	}

	culprit := simCulprit(prof)
	if totalMS > s.simMaxMS {
		s.simMaxMS = totalMS
		s.simMaxCul = culprit
	}

	// Record sim spikes (> 8 ms) and severe sim anomalies (> 16 ms)
	if totalMS >= simSpikeThresholdMS {
		detail := fmt.Sprintf("path=%.2fms phys=%.2fms combat=%.2fms econ=%.2fms units=%d wrecks=%d navUpd=%d repaths=%d",
			float64(prof.PathUS)/1000.0, float64(prof.PhysUS)/1000.0,
			float64(prof.CombatUS)/1000.0, float64(prof.EconUS)/1000.0,
			prof.LivingUnits, prof.Wrecks, prof.NavUpdates, prof.Repaths)
		s.appendSpikeLocked(SpikeRecord{
			Kind:       "sim",
			Tick:       prof.Tick,
			TimeSec:    round2(timeSec),
			DurationMS: round2(totalMS),
			Culprit:    culprit,
			Detail:     detail,
		})
		if totalMS >= simSevereThresholdMS {
			s.appendAnomalyLocked(AnomalyRecord{
				Tick:     prof.Tick,
				TimeSec:  round2(timeSec),
				Severity: sim.SeverityWarn,
				Source:   "sim",
				Kind:     "sim_tick_spike",
				Team:     -1,
				Detail:   fmt.Sprintf("sim tick took %.2fms (culprit=%s): %s", totalMS, culprit, detail),
			})
		}
	}

	// Record AI spikes (> 5 ms)
	if aiMS >= aiSpikeThresholdMS {
		detail := fmt.Sprintf("ai step took %.2fms at tick %d", aiMS, prof.Tick)
		s.appendSpikeLocked(SpikeRecord{
			Kind:       "ai",
			Tick:       prof.Tick,
			TimeSec:    round2(timeSec),
			DurationMS: round2(aiMS),
			Culprit:    "ai",
			Detail:     detail,
		})
		s.appendAnomalyLocked(AnomalyRecord{
			Tick:     prof.Tick,
			TimeSec:  round2(timeSec),
			Severity: sim.SeverityWarn,
			Source:   "ai",
			Kind:     "ai_step_spike",
			Team:     -1,
			Detail:   detail,
		})
	}

	// Route sim events -> anomalies (warn/error) vs sparse match event log (info)
	for _, ev := range evts {
		if ev.Severity == sim.SeverityWarn || ev.Severity == sim.SeverityError {
			s.appendAnomalyLocked(AnomalyRecord{
				Tick:     ev.Tick,
				TimeSec:  round2(float64(ev.Tick) / float64(tickRate)),
				Severity: ev.Severity,
				Source:   "sim",
				Kind:     ev.Kind,
				Team:     ev.Team,
				UnitID:   ev.UnitID,
				Pos:      ev.Pos,
				Detail:   ev.Detail,
			})
		} else {
			if len(s.events) < maxEvents {
				s.events = append(s.events, ev)
			}
		}
	}

	// Append applied commands for exact deterministic replay
	for _, c := range cmds {
		if len(s.commands) < maxRecordedCm {
			s.commands = append(s.commands, c)
		}
	}

	if needStats {
		if s.winSimCnt > 0 {
			statPt.SimAvgMS = round2(s.winSimSumMS / float64(s.winSimCnt))
			statPt.SimMaxMS = round2(s.winSimMaxMS)
		}
		if len(s.stats) < maxStatsPts {
			s.stats = append(s.stats, statPt)
		}
		s.lastStatTk = prof.Tick
		s.winSimSumMS = 0
		s.winSimCnt = 0
		s.winSimMaxMS = 0
	}

	shouldFlush := s.cfg.Enabled && s.cfg.FlushInterval > 0 && time.Since(s.lastFlush) >= s.cfg.FlushInterval
	s.mu.Unlock()

	if shouldFlush {
		s.FlushAsync()
	}
}

// RecordFrame records per-frame client render/UI/GC timings and detects frame stutters (> 33.3 ms).
func (s *Session) RecordFrame(fp FrameProfile) {
	if s == nil {
		return
	}

	s.mu.Lock()
	sampleMem := s.totalFrames%60 == 0
	s.mu.Unlock()

	var memSampled bool
	var sampledHeapMB float64
	var sampledNumGC uint32
	if sampleMem {
		// Sample MemStats at ~1 Hz (every 60 frames) so ReadMemStats STW never perturbs 60 fps pacing.
		var ms runtime.MemStats
		runtime.ReadMemStats(&ms)
		sampledHeapMB = float64(ms.HeapAlloc) / (1024.0 * 1024.0)
		sampledNumGC = ms.NumGC
		memSampled = true
	}

	s.mu.Lock()
	gcDelta := uint32(0)
	if memSampled {
		if s.totalFrames > 0 && sampledNumGC >= s.lastNumGC {
			gcDelta = sampledNumGC - s.lastNumGC
		}
		s.lastNumGC = sampledNumGC
		s.lastHeapMB = sampledHeapMB
	}
	fp.HeapMB = round2(s.lastHeapMB)
	fp.GCDelta = gcDelta

	s.totalFrames++
	s.frameRing[s.frameHead] = fp
	s.frameHead = (s.frameHead + 1) % ringCapacity
	if s.frameCount < ringCapacity {
		s.frameCount++
	}

	// Skip the initial 2-second window/GL warmup before flagging frame spikes
	if s.totalFrames > 120 {
		culprit := frameCulprit(fp)
		if fp.TotalMS > s.frameMaxMS {
			s.frameMaxMS = fp.TotalMS
			s.frameMaxCul = culprit
		}
		timeSec := float64(fp.Tick) / float64(maxInt(1, s.lastTickRate))
		if fp.TotalMS >= frameSpikeThresholdMS {
			detail := fmt.Sprintf("shadow=%.1fms 3d=%.1fms ovl=%.1fms ui=%.1fms sim=%.1fms(%dx) items=%d zoom=%.0f gc=+%d heap=%.1fMB",
				fp.ShadowMS, fp.Scene3DMS, fp.OverlayMS, fp.UIMS, fp.SimMS, fp.SimSteps,
				fp.VisibleItems, fp.OrthoHeight, fp.GCDelta, fp.HeapMB)
			s.appendSpikeLocked(SpikeRecord{
				Kind:       "frame",
				Tick:       fp.Tick,
				TimeSec:    round2(timeSec),
				DurationMS: round2(fp.TotalMS),
				Culprit:    culprit,
				Detail:     detail,
			})
			if fp.TotalMS >= frameSevereThreshMS {
				s.appendAnomalyLocked(AnomalyRecord{
					Tick:     fp.Tick,
					TimeSec:  round2(timeSec),
					Severity: sim.SeverityWarn,
					Source:   "client",
					Kind:     "frame_hitch",
					Team:     -1,
					Detail:   fmt.Sprintf("frame took %.1fms (culprit=%s): %s", fp.TotalMS, culprit, detail),
				})
			}
		}
		if fp.SimSteps >= 6 {
			s.appendAnomalyLocked(AnomalyRecord{
				Tick:     fp.Tick,
				TimeSec:  round2(timeSec),
				Severity: sim.SeverityWarn,
				Source:   "client",
				Kind:     "sim_catchup_cap",
				Team:     -1,
				Detail:   fmt.Sprintf("hit sim catch-up cap (%d steps in one frame, sim=%.1fms)", fp.SimSteps, fp.SimMS),
			})
		}
	}

	shouldFlush := s.cfg.Enabled && s.cfg.FlushInterval > 0 && time.Since(s.lastFlush) >= s.cfg.FlushInterval
	s.mu.Unlock()

	if shouldFlush {
		s.FlushAsync()
	}
}

// RecordAnomaly appends a custom runtime/client/AI anomaly directly to the session log.
func (s *Session) RecordAnomaly(source string, sev sim.EventSeverity, kind string, tick int64, detail string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	timeSec := float64(tick) / float64(maxInt(1, s.lastTickRate))
	s.appendAnomalyLocked(AnomalyRecord{
		Tick:     tick,
		TimeSec:  round2(timeSec),
		Severity: sev,
		Source:   source,
		Kind:     kind,
		Team:     -1,
		Detail:   detail,
	})
	s.mu.Unlock()
}

// SetFinalState records final match state hash & winner right before exit dump.
func (s *Session) SetFinalState(w *sim.World) {
	if s == nil || w == nil {
		return
	}
	hash := w.StateHash()
	s.mu.Lock()
	s.meta.FinalTick = w.Tick()
	s.meta.Winner = w.Winner()
	s.meta.FinalHash = hash
	s.mu.Unlock()
}

// RecordedCommands returns a copy of all deterministic applied commands captured so far for replay.
func (s *Session) RecordedCommands() []sim.Command {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.commands) == 0 {
		return nil
	}
	out := make([]sim.Command, len(s.commands))
	copy(out, s.commands)
	return out
}

// LiveSummary returns rolling performance & anomaly stats for the F5 telemetry HUD.
func (s *Session) LiveSummary() LiveSummary {
	if s == nil {
		return LiveSummary{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.computeSummaryLocked()
}

func (s *Session) computeSummaryLocked() LiveSummary {
	out := LiveSummary{
		SimMaxMS:        round2(s.simMaxMS),
		SimMaxCulprit:   s.simMaxCul,
		FrameMaxMS:      round2(s.frameMaxMS),
		FrameMaxCulprit: s.frameMaxCul,
		HeapMB:          round2(s.lastHeapMB),
		NumGC:           s.lastNumGC,
		AnomalyCount:    len(s.anomalies),
		SpikeCount:      len(s.spikes),
		CommandCount:    len(s.commands),
		LastDumpPath:    s.lastDumpPath,
	}
	if len(s.anomalies) > 0 {
		last := s.anomalies[len(s.anomalies)-1]
		out.LastAnomaly = fmt.Sprintf("[%s@t%d] %s", last.Kind, last.Tick, last.Detail)
	}

	if s.simCount > 0 {
		totals := make([]float64, s.simCount)
		var sumTot, sumPath, sumPhys, sumComb, sumEcon, sumAI float64
		for i := 0; i < s.simCount; i++ {
			e := s.simRing[i]
			t := float64(e.prof.TotalUS) / 1000.0
			totals[i] = t
			sumTot += t
			sumPath += float64(e.prof.PathUS) / 1000.0
			sumPhys += float64(e.prof.PhysUS) / 1000.0
			sumComb += float64(e.prof.CombatUS) / 1000.0
			sumEcon += float64(e.prof.EconUS) / 1000.0
			sumAI += e.aiMS
		}
		sort.Float64s(totals)
		n := float64(s.simCount)
		out.SimAvgMS = round2(sumTot / n)
		out.SimP95MS = round2(totals[int(math.Min(n-1, math.Floor(n*0.95)))])
		out.PathAvgMS = round2(sumPath / n)
		out.PhysAvgMS = round2(sumPhys / n)
		out.CombatAvgMS = round2(sumComb / n)
		out.EconAvgMS = round2(sumEcon / n)
		out.AIAvgMS = round3(sumAI / n)
	}

	if s.frameCount > 0 {
		totals := make([]float64, s.frameCount)
		var sumTot, sumSh, sum3D, sumOvl, sumUI float64
		for i := 0; i < s.frameCount; i++ {
			f := s.frameRing[i]
			totals[i] = f.TotalMS
			sumTot += f.TotalMS
			sumSh += f.ShadowMS
			sum3D += f.Scene3DMS
			sumOvl += f.OverlayMS
			sumUI += f.UIMS
		}
		sort.Float64s(totals)
		n := float64(s.frameCount)
		out.FrameAvgMS = round2(sumTot / n)
		out.FrameP95MS = round2(totals[int(math.Min(n-1, math.Floor(n*0.95)))])
		out.ShadowAvgMS = round2(sumSh / n)
		out.Scene3DAvgMS = round2(sum3D / n)
		out.OverlayAvgMS = round2(sumOvl / n)
		out.UIAvgMS = round2(sumUI / n)
	}
	return out
}

func (s *Session) snapshotDumpLocked(reason, panicStack string) SessionDump {
	meta := s.meta
	meta.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	if reason != "" {
		meta.ExitReason = reason
	}
	if panicStack != "" {
		meta.PanicStack = panicStack
	}
	dump := SessionDump{
		Meta:      meta,
		Summary:   s.computeSummaryLocked(),
		Anomalies: append([]AnomalyRecord(nil), s.anomalies...),
		Spikes:    append([]SpikeRecord(nil), s.spikes...),
		Events:    append([]sim.SimEvent(nil), s.events...),
		Stats:     append([]MatchStatsPoint(nil), s.stats...),
		Commands:  append([]sim.Command(nil), s.commands...),
	}
	if len(s.meta.Snapshots) > 0 {
		dump.Meta.Snapshots = append([]SnapshotRef(nil), s.meta.Snapshots...)
	}
	return dump
}

// FlushAsync snapshots state under a brief lock and writes both the permanent per-session log
// (session-*.json) and latest.json atomically on a background goroutine so the main loop never stalls.
func (s *Session) FlushAsync() {
	if s == nil || !s.cfg.Enabled {
		return
	}
	s.mu.Lock()
	if s.asyncPending {
		s.mu.Unlock()
		return
	}
	s.asyncPending = true
	s.lastFlush = time.Now()
	dump := s.snapshotDumpLocked("periodic", "")
	sessDst := filepath.Join(s.cfg.Dir, s.sessionFile)
	latestDst := s.LatestPath()
	s.mu.Unlock()

	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		s.flushMu.Lock()
		err := writeDumpAtomic(sessDst, &dump)
		if err == nil && latestDst != "" && latestDst != sessDst {
			_ = writeDumpAtomic(latestDst, &dump)
		}
		s.flushMu.Unlock()

		s.mu.Lock()
		s.asyncPending = false
		if err == nil {
			s.lastDumpPath = sessDst
		}
		s.mu.Unlock()
	}()
}

// FlushSync waits for any pending async flush and atomically writes both the permanent per-session
// log (session-*.json) and latest.json synchronously.
// Safe to call from defer, OS signal handlers, and panic recovery.
func (s *Session) FlushSync(reason, panicStack string) (string, error) {
	if s == nil || !s.cfg.Enabled {
		return "", nil
	}
	s.wg.Wait()
	s.mu.Lock()
	if panicStack != "" {
		s.appendAnomalyLocked(AnomalyRecord{
			Tick:     s.meta.FinalTick,
			TimeSec:  round2(float64(s.meta.FinalTick) / float64(maxInt(1, s.lastTickRate))),
			Severity: sim.SeverityError,
			Source:   "runtime",
			Kind:     "panic",
			Team:     -1,
			Detail:   reason,
		})
	}
	dump := s.snapshotDumpLocked(reason, panicStack)
	sessDst := filepath.Join(s.cfg.Dir, s.sessionFile)
	latestDst := s.LatestPath()
	s.lastFlush = time.Now()
	s.mu.Unlock()

	s.flushMu.Lock()
	err := writeDumpAtomic(sessDst, &dump)
	if err == nil && latestDst != "" && latestDst != sessDst {
		_ = writeDumpAtomic(latestDst, &dump)
	}
	s.flushMu.Unlock()
	if err == nil {
		s.mu.Lock()
		s.lastDumpPath = sessDst
		s.mu.Unlock()
	}
	return sessDst, err
}

// AllocateSnapshotPaths returns a collision-free snapshot ID plus paired JSON and PNG file paths
// inside the session's log directory (e.g. snapshot-20261214-221042-01.{json,png}).
func (s *Session) AllocateSnapshotPaths(at time.Time) (id, jsonPath, pngPath string) {
	if s == nil {
		return "", "", ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if at.IsZero() {
		at = time.Now()
	}
	s.snapSeq++
	id, jsonFile := allocateUniqueFile(s.cfg.Dir, "snapshot", at, ".json")
	jsonPath = filepath.Join(s.cfg.Dir, jsonFile)
	pngPath = filepath.Join(s.cfg.Dir, id+".png")
	return id, jsonPath, pngPath
}

// SaveSnapshot writes a frozen F9 snapshot JSON (with optional user comment, paired PNG filename,
// client/cursor/unit context, and forward-compatible ClipWindow metadata), appends a SnapshotRef
// to the active session log, and updates both session-*.json and latest.json.
func (s *Session) SaveSnapshot(reason string, details SnapshotDetails, explicitJSONPath string) (string, error) {
	if s == nil {
		return "", fmt.Errorf("telemetry session is nil")
	}
	s.wg.Wait()
	now := time.Now()

	s.mu.Lock()
	snapPath := explicitJSONPath
	if snapPath == "" {
		s.snapSeq++
		id, jsonFile := allocateUniqueFile(s.cfg.Dir, "snapshot", now, ".json")
		if details.ID == "" {
			details.ID = id
		}
		snapPath = filepath.Join(s.cfg.Dir, jsonFile)
	} else if details.ID == "" {
		base := filepath.Base(snapPath)
		details.ID = base[:len(base)-len(filepath.Ext(base))]
	}
	if details.SessionID == "" {
		details.SessionID = s.meta.SessionID
	}
	if details.CapturedAt == "" {
		details.CapturedAt = now.UTC().Format(time.RFC3339)
	}
	if details.ClipWindow.Mode == "" {
		details.ClipWindow = SnapshotClipWindow{
			Mode:        "instant",
			StartTick:   details.TriggerTick,
			TriggerTick: details.TriggerTick,
			EndTick:     details.TriggerTick,
		}
	}
	// Record cross-link in parent session metadata before snapshotting.
	ref := SnapshotRef{
		ID:       details.ID,
		Tick:     details.TriggerTick,
		TimeSec:  details.TriggerTimeSec,
		Comment:  details.Comment,
		JSONFile: filepath.Base(snapPath),
		PNGFile:  details.ScreenshotFile,
	}
	s.meta.Snapshots = append(s.meta.Snapshots, ref)

	dump := s.snapshotDumpLocked(reason, "")
	detCopy := details
	dump.Snapshot = &detCopy

	sessDump := s.snapshotDumpLocked("snapshot_taken", "")
	sessDst := filepath.Join(s.cfg.Dir, s.sessionFile)
	latestDst := s.LatestPath()
	s.lastFlush = now
	s.mu.Unlock()

	s.flushMu.Lock()
	err := writeDumpAtomic(snapPath, &dump)
	if err == nil && s.cfg.Enabled {
		_ = writeDumpAtomic(sessDst, &sessDump)
		if latestDst != "" && latestDst != sessDst {
			_ = writeDumpAtomic(latestDst, &sessDump)
		}
	}
	s.flushMu.Unlock()
	if err == nil {
		s.mu.Lock()
		s.lastDumpPath = snapPath
		s.mu.Unlock()
	}
	return snapPath, err
}

// SaveNamedSnapshot writes a frozen timestamped snapshot (.rts-logs/snapshot-YYYYMMDD-HHMMSS-NN.json)
// and updates the active session log and latest.json.
func (s *Session) SaveNamedSnapshot(reason string) (string, error) {
	if s == nil {
		return "", fmt.Errorf("telemetry session is nil")
	}
	s.mu.Lock()
	tick := s.meta.FinalTick
	tickRate := maxInt(1, s.lastTickRate)
	hash := s.meta.FinalHash
	s.mu.Unlock()

	return s.SaveSnapshot(reason, SnapshotDetails{
		TriggerTick:      tick,
		TriggerTimeSec:   round2(float64(tick) / float64(tickRate)),
		TriggerStateHash: hash,
		ClipWindow: SnapshotClipWindow{
			Mode:        "instant",
			StartTick:   tick,
			TriggerTick: tick,
			EndTick:     tick,
		},
	}, "")
}

var (
	allocMu       sync.Mutex
	reservedPaths = make(map[string]struct{})
)

// allocateUniqueFile reserves a collision-free `<prefix>-YYYYMMDD-HHMMSS-NN<ext>` filename in dir,
// safe against both existing files on disk and rapid same-second calls before first flush.
func allocateUniqueFile(dir, prefix string, at time.Time, ext string) (id, filename string) {
	allocMu.Lock()
	defer allocMu.Unlock()
	ts := at.Format("20060102-150405")
	for seq := 1; seq <= 999; seq++ {
		candID := fmt.Sprintf("%s-%s-%02d", prefix, ts, seq)
		candFile := candID + ext
		full := filepath.Clean(filepath.Join(dir, candFile))
		if _, used := reservedPaths[full]; used {
			continue
		}
		if _, err := os.Stat(full); os.IsNotExist(err) {
			reservedPaths[full] = struct{}{}
			return candID, candFile
		}
	}
	candID := fmt.Sprintf("%s-%s-%d", prefix, ts, at.UnixNano()%1_000_000)
	candFile := candID + ext
	reservedPaths[filepath.Clean(filepath.Join(dir, candFile))] = struct{}{}
	return candID, candFile
}

// LoadDump reads a previously saved SessionDump (.rts-logs/latest.json or snapshot-*.json)
// for deterministic -replay reproduction or post-mortem inspection.
func LoadDump(path string) (*SessionDump, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read telemetry dump %s: %w", path, err)
	}
	var dump SessionDump
	if err := json.Unmarshal(raw, &dump); err != nil {
		return nil, fmt.Errorf("parse telemetry dump %s: %w", path, err)
	}
	return &dump, nil
}

func writeDumpAtomic(dst string, dump *SessionDump) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(dump, "", "  ")
	if err != nil {
		return err
	}
	tmp := dst + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, dst)
}

func (s *Session) appendAnomalyLocked(rec AnomalyRecord) {
	if len(s.anomalies) >= maxAnomalies {
		// Drop oldest warn first so errors are retained
		dropIdx := 0
		for i := range s.anomalies {
			if s.anomalies[i].Severity != sim.SeverityError {
				dropIdx = i
				break
			}
		}
		copy(s.anomalies[dropIdx:], s.anomalies[dropIdx+1:])
		s.anomalies = s.anomalies[:len(s.anomalies)-1]
	}
	s.anomalies = append(s.anomalies, rec)
}

func (s *Session) appendSpikeLocked(rec SpikeRecord) {
	if len(s.spikes) >= maxSpikes {
		copy(s.spikes, s.spikes[1:])
		s.spikes = s.spikes[:len(s.spikes)-1]
	}
	s.spikes = append(s.spikes, rec)
}

func buildStatsPoint(w *sim.World, tick int64, timeSec float64) MatchStatsPoint {
	gd := w.GameData()
	pt := MatchStatsPoint{
		Tick:    tick,
		TimeSec: round2(timeSec),
	}
	for p := 0; p < 2; p++ {
		ec := w.PlayerEconomy(p)
		pt.Players[p] = PlayerStats{
			Stored:     round2(ec.Stored),
			Income:     round2(ec.IncomeRate),
			Demand:     round2(ec.DemandRate),
			Efficiency: round2(ec.Efficiency),
			Sectors:    ec.SectorsOwned,
		}
	}
	for _, u := range w.Units() {
		if u.Kind == sim.EntityVehicle && (u.Team == 0 || u.Team == 1) {
			pt.Players[u.Team].Units++
			pt.Players[u.Team].ArmyValue += gd.Units.Units[u.TypeKey].Cost
		} else if u.Kind == sim.EntityWreck {
			pt.Wrecks++
		}
	}
	return pt
}

func simCulprit(p sim.TickProfile) string {
	best := "phys"
	bestUS := p.PhysUS
	if p.PathUS > bestUS {
		best = "path"
		bestUS = p.PathUS
	}
	if p.CombatUS > bestUS {
		best = "combat"
		bestUS = p.CombatUS
	}
	if p.EconUS > bestUS {
		best = "econ"
		bestUS = p.EconUS
	}
	otherUS := p.TotalUS - (p.PathUS + p.PhysUS + p.CombatUS + p.EconUS)
	if otherUS > bestUS {
		best = "step_other"
	}
	return best
}

func frameCulprit(f FrameProfile) string {
	if f.GCDelta > 0 && f.TotalMS >= frameSpikeThresholdMS && f.ShadowMS+f.Scene3DMS+f.OverlayMS+f.UIMS+f.SimMS < f.TotalMS*0.65 {
		return "gc"
	}
	if f.SimSteps >= 4 && f.SimMS >= f.TotalMS*0.45 {
		return "sim_catchup"
	}
	best := "scene3d"
	bestMS := f.Scene3DMS
	if f.ShadowMS > bestMS {
		best = "shadow"
		bestMS = f.ShadowMS
	}
	if f.SimMS > bestMS {
		best = "sim"
		bestMS = f.SimMS
	}
	if f.OverlayMS > bestMS {
		best = "overlay"
		bestMS = f.OverlayMS
	}
	if f.UIMS > bestMS {
		best = "ui"
		bestMS = f.UIMS
	}
	otherMS := f.TotalMS - (f.ShadowMS + f.Scene3DMS + f.OverlayMS + f.UIMS + f.SimMS)
	if otherMS > bestMS {
		best = "present_vsync"
	}
	return best
}

func round2(v float64) float64 {
	return math.Round(v*100.0) / 100.0
}

func round3(v float64) float64 {
	return math.Round(v*1000.0) / 1000.0
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
