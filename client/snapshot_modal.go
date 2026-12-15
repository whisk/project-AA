package client

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	rl "github.com/gen2brain/raylib-go/raylib"
	"github.com/whisk/project-aa/ai"
	"github.com/whisk/project-aa/client/render"
	"github.com/whisk/project-aa/client/ui"
	"github.com/whisk/project-aa/sim"
	"github.com/whisk/project-aa/sim/terrain"
	"github.com/whisk/project-aa/telemetry"
	"github.com/whisk/project-aa/vec"
)

const (
	snapshotMaxCommentRunes = 240
	snapshotFocusRadius     = 36.0
	snapshotMaxFocusUnits   = 24
)

type snapshotModalAction uint8

const (
	snapshotActionNone snapshotModalAction = iota
	snapshotActionSave
	snapshotActionCancel
)

// snapshotModal manages the F9 pre-modal framebuffer capture, frozen context, and comment dialog.
type snapshotModal struct {
	armCapture bool // true on the single frame F9 was pressed; captures screen before EndDrawing
	active     bool // true while comment dialog is open and blocking gameplay hotkeys
	wasPaused  bool // prior simulation pause state restored on Save or Cancel

	capturedAt  time.Time
	capturedImg *rl.Image
	details     telemetry.SnapshotDetails
	summaryLine string

	input textInputState
}

func newSnapshotModal() snapshotModal {
	return snapshotModal{
		input: newTextInputState(snapshotMaxCommentRunes),
	}
}

func (m *snapshotModal) isOpen() bool {
	return m.active || m.armCapture
}

func (m *snapshotModal) unload() {
	if m.capturedImg != nil {
		rl.UnloadImage(m.capturedImg)
		m.capturedImg = nil
	}
	m.active = false
	m.armCapture = false
	setNativeModalActive(false)
}

// arm freezes live world & client context right when F9 is pressed, scheduling a clean framebuffer
// capture at the end of the current frame (before the comment modal is ever rendered).
func (m *snapshotModal) arm(
	view sim.View,
	world *sim.World,
	ter *terrain.Terrain,
	cam *Camera,
	tr *render.TerrainRenderer,
	aiDebug aiDebugState,
	sel *selectionState,
	hud *hudState,
	snaps []sim.UnitSnapshot,
	act FrameActions,
	hoverPos vec.Vec3,
	hoverOK bool,
	paused bool,
	gameSpeed float64,
	perfMode int,
) {
	m.unload()
	now := time.Now()
	m.capturedAt = now
	m.wasPaused = paused
	m.armCapture = true
	m.input.Clear()
	drainModalKeyEvents()

	var tick int64
	var stateHash string
	tickRate := 30.0
	if view != nil {
		tick = view.Tick()
		if gd := view.GameData(); gd != nil && gd.Physics.TickRate > 0 {
			tickRate = float64(gd.Physics.TickRate)
		}
	}
	if world != nil {
		stateHash = world.StateHash()
	}
	timeSec := math.Round((float64(tick)/tickRate)*100.0) / 100.0

	clientCtx := collectClientSnapshotContext(ter, cam, tr, aiDebug, sel, hud, snaps, act, hoverPos, hoverOK, paused, gameSpeed, perfMode)
	m.details = telemetry.SnapshotDetails{
		CapturedAt:       now.UTC().Format(time.RFC3339),
		TriggerTick:      tick,
		TriggerTimeSec:   timeSec,
		TriggerStateHash: stateHash,
		Client:           clientCtx,
		ClipWindow: telemetry.SnapshotClipWindow{
			Mode:        "instant",
			StartTick:   tick,
			TriggerTick: tick,
			EndTick:     tick,
		},
	}

	// Build a crisp one-line header summary for the dialog.
	parts := []string{fmt.Sprintf("Tick %d (%02d:%02d)", tick, int(timeSec)/60, int(timeSec)%60)}
	if cw := clientCtx.CursorWorld; cw != nil {
		loc := fmt.Sprintf("Cursor (%.0f, %.0f)", cw.X, cw.Y)
		if cw.Surface != "" {
			loc += " · " + cw.Surface
		}
		if cw.OnBridge {
			loc += fmt.Sprintf(" (bridge #%d)", cw.BridgeID)
		}
		if cw.SectorName != "" {
			loc += " · " + cw.SectorName
		}
		parts = append(parts, loc)
	}
	if len(clientCtx.SelectedUnitIDs) > 0 {
		parts = append(parts, fmt.Sprintf("%d selected", len(clientCtx.SelectedUnitIDs)))
	}
	m.summaryLine = strings.Join(parts, " · ")
}

// captureScreenBeforeEndDrawing grabs the clean live framebuffer on the frame F9 was pressed
// and activates the comment dialog for subsequent frames.
func (m *snapshotModal) captureScreenBeforeEndDrawing() {
	if !m.armCapture {
		return
	}
	m.capturedImg = rl.LoadImageFromScreen()
	m.armCapture = false
	m.active = true
	setNativeModalActive(true)
	// Clear any buffered characters or key events from the trigger frame.
	drainModalKeyEvents()
	for rl.GetCharPressed() != 0 {
	}
}

// handleInput processes keyboard text input while the F9 comment modal is active.
func (m *snapshotModal) handleInput(dt float64) snapshotModalAction {
	if !m.active {
		return snapshotActionNone
	}
	submitted, canceled, _ := m.input.StepInput(dt)
	if canceled {
		return snapshotActionCancel
	}
	if submitted {
		return snapshotActionSave
	}
	return snapshotActionNone
}

type snapshotModalLayout struct {
	panel         ui.Rect
	titleX        float32
	titleY        float32
	summaryRect   ui.Rect
	inputBox      ui.Rect
	hintRect      ui.Rect
	counterRightX float32
	counterY      float32
	dividerY      float32
	shortcutRect  ui.Rect
	cancelBtn     ui.Rect
	saveBtn       ui.Rect
}

func computeSnapshotModalLayout(screenW, screenH, scale float32) snapshotModalLayout {
	tmp := ui.NewContext()
	tmp.ScreenW = screenW
	tmp.ScreenH = screenH
	if scale < 0.75 {
		scale = 1.0
	}
	tmp.Scale = scale

	panel := tmp.ModalRect(640, 196, 16)
	// Position slightly above exact vertical center (42%) for comfortable visual weight
	py := float32(math.Round(float64((screenH - panel.H) * 0.42)))
	if py < tmp.S(16) {
		py = tmp.S(16)
	}
	panel.Y = py

	col := tmp.VBox(panel.InsetXY(tmp.S(18), tmp.S(14)), 6)
	titleR := col.CutTop(18)
	summaryR := col.CutTop(18)
	inputBox := col.CutTop(40)

	hintRow := col.CutTop(16)
	hintHB := tmp.HBox(hintRow, 8)
	counterR := hintHB.CutRight(54)
	hintRect := hintHB.Remaining()

	btnRow := col.CutBottom(34)
	divR := col.Remaining()
	dividerY := divR.Y + divR.H*0.5

	btnHB := tmp.HBox(btnRow, 10)
	saveBtn := btnHB.CutRight(140)
	cancelBtn := btnHB.CutRight(96)
	shortcutR := btnHB.Remaining()
	shortcutRect := ui.R(shortcutR.X, shortcutR.Y+tmp.S(10), shortcutR.W, tmp.S(16))

	return snapshotModalLayout{
		panel:         panel,
		titleX:        titleR.X,
		titleY:        titleR.Y,
		summaryRect:   summaryR,
		inputBox:      inputBox,
		hintRect:      hintRect,
		counterRightX: counterR.X + counterR.W,
		counterY:      counterR.Y,
		dividerY:      dividerY,
		shortcutRect:  shortcutRect,
		cancelBtn:     cancelBtn,
		saveBtn:       saveBtn,
	}
}

// draw renders the centered F9 comment modal and returns any clicked button action.
func (m *snapshotModal) draw(ctx *ui.Context) snapshotModalAction {
	if !m.active {
		return snapshotActionNone
	}
	ctx.Backdrop(148)

	lay := computeSnapshotModalLayout(ctx.ScreenW, ctx.ScreenH, ctx.Scale)
	panel := lay.panel
	ctx.Panel(panel)

	// Header & captured-frame metadata line (clipped strictly to panel inner width via nested scissor stack)
	ctx.BoldLabel(lay.titleX, lay.titleY, "SAVE FEEDBACK SNAPSHOT (F9)", 15, rl.NewColor(116, 206, 255, 255))
	ctx.PushScissor(lay.summaryRect)
	ctx.Label(lay.summaryRect.X, lay.summaryRect.Y, m.summaryLine, 12, ctx.Style.TextMuted)
	ctx.PopScissor()

	// Text input box (shared Mac-native ui.TextInput widget)
	if ctx.TextInput(lay.inputBox, &m.input.Buf, "Add a short comment (optional)...", true, &m.input.ScrollX, m.input.BlinkTime) {
		m.input.BlinkTime = 0
	}

	// Dedicated hint + character counter row strictly ABOVE the button row
	ctx.PushScissor(lay.hintRect)
	ctx.Label(lay.hintRect.X, lay.hintRect.Y, "Saves PNG + full replayable JSON snapshot  •  [Enter] Save  •  [Esc] Cancel", 11, ctx.Style.TextMuted)
	ctx.PopScissor()

	cntText := fmt.Sprintf("%d/%d", len(m.input.Buf.Runes), m.input.Buf.MaxRunes)
	cntW := ui.MeasureText(cntText, ctx.FontSize(11)).X
	ctx.Label(lay.counterRightX-cntW, lay.counterY, cntText, 11, rl.NewColor(122, 140, 160, 220))

	// Subtle horizontal divider separating input/hint from action buttons
	rl.DrawLine(
		int32(panel.X+ctx.S(18)), int32(lay.dividerY),
		int32(panel.X+panel.W-ctx.S(18)), int32(lay.dividerY),
		rl.NewColor(54, 68, 86, 180),
	)

	// Optional left-aligned editing tip clipped cleanly to stay well left of Cancel button
	if lay.shortcutRect.W >= ctx.S(190) {
		ctx.PushScissor(lay.shortcutRect)
		ctx.Label(lay.shortcutRect.X, lay.shortcutRect.Y, "Cmd/Alt+Arrows move  •  Cmd+V paste", 11, rl.NewColor(118, 136, 156, 210))
		ctx.PopScissor()
	}

	if ctx.Button(lay.cancelBtn, "Cancel", false, rl.NewColor(126, 150, 178, 235)) {
		return snapshotActionCancel
	}
	if ctx.Button(lay.saveBtn, "Save (Enter)", true, rl.NewColor(84, 178, 246, 255)) {
		return snapshotActionSave
	}
	return snapshotActionNone
}

// commit writes the paired snapshot PNG and commented JSON to .rts-logs/ and closes the modal.
func (m *snapshotModal) commit(sess *telemetry.Session, world *sim.World) (jsonPath, pngPath string, err error) {
	defer m.unload()
	if sess == nil {
		return "", "", fmt.Errorf("telemetry disabled (-no-log)")
	}
	if world != nil {
		sess.SetFinalState(world)
	}
	id, jPath, pPath := sess.AllocateSnapshotPaths(m.capturedAt)
	if err := os.MkdirAll(filepath.Dir(jPath), 0o755); err != nil {
		return "", "", err
	}

	pngBase := ""
	if m.capturedImg != nil {
		if rl.ExportImage(*m.capturedImg, pPath) {
			pngBase = filepath.Base(pPath)
		}
	}

	details := m.details
	details.ID = id
	details.Comment = strings.TrimSpace(m.input.Buf.String())
	details.ScreenshotFile = pngBase

	savedJSON, err := sess.SaveSnapshot("manual_f9", details, jPath)
	if err != nil {
		return "", "", err
	}
	return savedJSON, pPath, nil
}

func collectClientSnapshotContext(
	ter *terrain.Terrain,
	cam *Camera,
	tr *render.TerrainRenderer,
	aiDebug aiDebugState,
	sel *selectionState,
	hud *hudState,
	snaps []sim.UnitSnapshot,
	act FrameActions,
	hoverPos vec.Vec3,
	hoverOK bool,
	paused bool,
	gameSpeed float64,
	perfMode int,
) telemetry.ClientSnapshotContext {
	out := telemetry.ClientSnapshotContext{
		Window: telemetry.WindowSnapshot{
			ScreenW: rl.GetScreenWidth(),
			ScreenH: rl.GetScreenHeight(),
			RenderW: rl.GetRenderWidth(),
			RenderH: rl.GetRenderHeight(),
		},
		Paused:       paused,
		GameSpeed:    gameSpeed,
		PerfMode:     perfMode,
		CursorScreen: vec.V2(float64(act.MouseScreenX), float64(act.MouseScreenY)),
	}
	if cam != nil {
		out.Camera = telemetry.CameraSnapshot{
			X:           roundSnap2(cam.X),
			Y:           roundSnap2(cam.Y),
			OrthoHeight: roundSnap2(cam.OrthoHeight),
			PitchDeg:    roundSnap2(cam.PitchDeg),
		}
	}
	if tr != nil {
		out.Isolines = tr.ContourMode().Label()
	}
	if aiDebug.layers != 0 {
		type layerTag struct {
			bit  ai.DebugLayer
			name string
		}
		for _, lt := range []layerTag{
			{ai.LayerThreat, "threat"},
			{ai.LayerTasks, "tasks"},
			{ai.LayerPosture, "posture"},
			{ai.LayerLookahead, "lookahead"},
			{ai.LayerBelief, "belief"},
		} {
			if aiDebug.layers&lt.bit != 0 {
				out.ActiveAIOverlays = append(out.ActiveAIOverlays, lt.name)
			}
		}
	}
	if sel != nil {
		out.SelectedUnitIDs = sel.selectedIDs()
		switch {
		case sel.attackMoveArmed:
			out.ArmedOrder = "attack_move"
		case sel.attackGroundArmed:
			out.ArmedOrder = "attack_ground"
		case sel.patrolArmed:
			out.ArmedOrder = "patrol"
		}
	}
	if hud != nil && hud.armedDefenceKey != "" {
		out.ArmedDefence = hud.armedDefenceKey
	}

	// Cursor world terrain, bridge, and sector details.
	if hoverOK && ter != nil {
		wx, wy := hoverPos.X, hoverPos.Y
		surf := ter.SurfaceAt(wx, wy)
		grad := ter.GradientAt(wx, wy)
		secID := ter.SectorAt(wx, wy)
		secName := ""
		if secID >= 0 && secID < len(ter.Meta.Sectors) {
			secName = ter.Meta.Sectors[secID].Name
		}
		cw := &telemetry.CursorWorldInfo{
			X:          roundSnap2(wx),
			Y:          roundSnap2(wy),
			Z:          roundSnap2(ter.HeightAt(wx, wy)),
			RawZ:       roundSnap2(ter.RawHeightAt(wx, wy)),
			Surface:    surf.Name,
			Slope:      roundSnap3(grad.Len()),
			SectorID:   secID,
			SectorName: secName,
		}
		if _, _, bIdx, sIdx, onBr := ter.BridgeDeckAt(wx, wy); onBr && bIdx >= 0 && bIdx < len(ter.Bridges) {
			cw.OnBridge = true
			cw.BridgeID = ter.Bridges[bIdx].ID
			if sIdx >= 0 && sIdx < len(ter.Bridges[bIdx].Segments) {
				cw.BridgeSegmentID = ter.Bridges[bIdx].Segments[sIdx].SegID
			}
		}
		out.CursorWorld = cw
	}

	// Collect selected units, hovered unit/factory, and nearby units/wrecks around cursor.
	if len(snaps) > 0 {
		var hoveredID uint32
		var hoveredFacID uint32
		if hoverOK {
			bestD := 1e9
			for i := range snaps {
				u := &snaps[i]
				if !u.Kind.IsAlive() && u.Kind != sim.EntityWreck {
					continue
				}
				d := u.Pos.Dist(hoverPos.XY())
				pickR := math.Max(2.8, u.Radius+1.4)
				if d <= pickR && d < bestD {
					bestD = d
					hoveredID = u.ID
					if u.IsFactory {
						hoveredFacID = u.ID
					} else {
						hoveredFacID = 0
					}
				}
			}
		}
		out.HoveredUnitID = hoveredID
		out.HoveredFactoryID = hoveredFacID

		selectedSet := make(map[uint32]bool, len(out.SelectedUnitIDs))
		for _, id := range out.SelectedUnitIDs {
			selectedSet[id] = true
		}
		added := make(map[uint32]bool, snapshotMaxFocusUnits)
		addFocus := func(u *sim.UnitSnapshot) {
			if added[u.ID] || len(out.FocusUnits) >= snapshotMaxFocusUnits {
				return
			}
			added[u.ID] = true
			vel := u.Pos.Sub(u.PrevPos).Scale(30.0)
			out.FocusUnits = append(out.FocusUnits, telemetry.SnapshotUnitInfo{
				ID:         u.ID,
				TypeKey:    u.TypeKey,
				Kind:       entityKindLabel(u.Kind),
				Team:       u.Team,
				Pos:        vec.V2(roundSnap2(u.Pos.X), roundSnap2(u.Pos.Y)),
				Z:          roundSnap2(u.Z),
				Vel:        vec.V2(roundSnap2(vel.X), roundSnap2(vel.Y)),
				Angle:      roundSnap3(u.Angle),
				HP:         roundSnap2(u.HP),
				MaxHP:      roundSnap2(u.MaxHP),
				Behavior:   u.Behavior.String(),
				Order:      orderKindLabel(u.Order.Kind),
				FireStance: u.FireStance.String(),
				MoveStance: u.MoveStance.String(),
				TargetID:   u.Order.TargetUnitID,
				Airborne:   u.Airborne,
				Wreck:      u.Wreck,
			})
		}

		// Priority 1: hovered unit, then selected units.
		if hoveredID != 0 {
			for i := range snaps {
				if snaps[i].ID == hoveredID {
					addFocus(&snaps[i])
					break
				}
			}
		}
		for i := range snaps {
			if selectedSet[snaps[i].ID] {
				addFocus(&snaps[i])
			}
		}
		// Priority 2: nearby units/structures/wrecks within snapshotFocusRadius of cursor, closest first.
		if hoverOK && len(out.FocusUnits) < snapshotMaxFocusUnits {
			type nearEntry struct {
				idx int
				d   float64
			}
			var near []nearEntry
			for i := range snaps {
				u := &snaps[i]
				if added[u.ID] || u.Kind == sim.EntityScrap {
					continue
				}
				if u.Kind == sim.EntityObstacle && (u.PartKind == sim.PartBush || u.PartKind == sim.PartReeds || u.PartKind == sim.PartTree) {
					continue
				}
				if d := u.Pos.Dist(hoverPos.XY()); d <= snapshotFocusRadius {
					near = append(near, nearEntry{idx: i, d: d})
				}
			}
			sort.Slice(near, func(i, j int) bool {
				if math.Abs(near[i].d-near[j].d) > 1e-4 {
					return near[i].d < near[j].d
				}
				return snaps[near[i].idx].ID < snaps[near[j].idx].ID
			})
			for _, ne := range near {
				addFocus(&snaps[ne.idx])
			}
		}
	}

	return out
}

func entityKindLabel(k sim.EntityKind) string {
	switch k {
	case sim.EntityVehicle:
		return "vehicle"
	case sim.EntityStructure:
		return "structure"
	case sim.EntityWreck:
		return "wreck"
	case sim.EntityObstacle:
		return "obstacle"
	case sim.EntityScrap:
		return "scrap"
	default:
		return "unknown"
	}
}

func orderKindLabel(k sim.OrderKind) string {
	switch k {
	case sim.OrderMove:
		return "move"
	case sim.OrderAttackMove:
		return "attack_move"
	case sim.OrderAttackUnit:
		return "attack_unit"
	case sim.OrderAttackGround:
		return "attack_ground"
	case sim.OrderPatrol:
		return "patrol"
	default:
		return ""
	}
}

func roundSnap2(v float64) float64 { return math.Round(v*100.0) / 100.0 }
func roundSnap3(v float64) float64 { return math.Round(v*1000.0) / 1000.0 }
