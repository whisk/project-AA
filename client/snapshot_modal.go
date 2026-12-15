package client

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode"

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

// snapshotTextBuffer is a pure-Go editable rune buffer with caret movement and paste sanitization
// used by the F9 comment modal (unit-tested headlessly without raylib).
type snapshotTextBuffer struct {
	runes    []rune
	caret    int
	maxRunes int
}

func newSnapshotTextBuffer(maxRunes int) snapshotTextBuffer {
	if maxRunes <= 0 {
		maxRunes = snapshotMaxCommentRunes
	}
	return snapshotTextBuffer{maxRunes: maxRunes}
}

func (b *snapshotTextBuffer) String() string {
	return string(b.runes)
}

func (b *snapshotTextBuffer) Clear() {
	b.runes = b.runes[:0]
	b.caret = 0
}

func (b *snapshotTextBuffer) InsertRune(r rune) {
	if !unicode.IsPrint(r) || r == '\t' || r == '\n' || r == '\r' {
		return
	}
	if len(b.runes) >= b.maxRunes {
		return
	}
	b.runes = append(b.runes, 0)
	copy(b.runes[b.caret+1:], b.runes[b.caret:])
	b.runes[b.caret] = r
	b.caret++
}

func (b *snapshotTextBuffer) Paste(s string) {
	prevSpace := false
	for _, r := range s {
		if r == '\n' || r == '\r' || r == '\t' {
			if !prevSpace {
				b.InsertRune(' ')
				prevSpace = true
			}
			continue
		}
		if unicode.IsPrint(r) {
			b.InsertRune(r)
			prevSpace = (r == ' ')
		}
	}
}

func (b *snapshotTextBuffer) Backspace() {
	if b.caret <= 0 || len(b.runes) == 0 {
		return
	}
	copy(b.runes[b.caret-1:], b.runes[b.caret:])
	b.runes = b.runes[:len(b.runes)-1]
	b.caret--
}

func (b *snapshotTextBuffer) DeleteForward() {
	if b.caret < 0 || b.caret >= len(b.runes) {
		return
	}
	copy(b.runes[b.caret:], b.runes[b.caret+1:])
	b.runes = b.runes[:len(b.runes)-1]
}

func (b *snapshotTextBuffer) MoveLeft() {
	if b.caret > 0 {
		b.caret--
	}
}

func (b *snapshotTextBuffer) MoveRight() {
	if b.caret < len(b.runes) {
		b.caret++
	}
}

func (b *snapshotTextBuffer) MoveHome() { b.caret = 0 }
func (b *snapshotTextBuffer) MoveEnd()  { b.caret = len(b.runes) }

func isSnapshotWordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_'
}

func (b *snapshotTextBuffer) MoveWordLeft() {
	for b.caret > 0 && !isSnapshotWordRune(b.runes[b.caret-1]) {
		b.caret--
	}
	for b.caret > 0 && isSnapshotWordRune(b.runes[b.caret-1]) {
		b.caret--
	}
}

func (b *snapshotTextBuffer) MoveWordRight() {
	n := len(b.runes)
	for b.caret < n && !isSnapshotWordRune(b.runes[b.caret]) {
		b.caret++
	}
	for b.caret < n && isSnapshotWordRune(b.runes[b.caret]) {
		b.caret++
	}
}

func (b *snapshotTextBuffer) DeleteWordLeft() {
	end := b.caret
	if end <= 0 {
		return
	}
	b.MoveWordLeft()
	start := b.caret
	copy(b.runes[start:], b.runes[end:])
	b.runes = b.runes[:len(b.runes)-(end-start)]
}

func (b *snapshotTextBuffer) DeleteWordRight() {
	start := b.caret
	if start >= len(b.runes) {
		return
	}
	b.MoveWordRight()
	end := b.caret
	b.caret = start
	copy(b.runes[start:], b.runes[end:])
	b.runes = b.runes[:len(b.runes)-(end-start)]
}

func (b *snapshotTextBuffer) DeleteToStart() {
	if b.caret <= 0 {
		return
	}
	copy(b.runes, b.runes[b.caret:])
	b.runes = b.runes[:len(b.runes)-b.caret]
	b.caret = 0
}

func (b *snapshotTextBuffer) DeleteToEnd() {
	if b.caret < 0 || b.caret >= len(b.runes) {
		return
	}
	b.runes = b.runes[:b.caret]
}

// ApplyModalKey applies a navigation, deletion, or editing shortcut key event to the buffer.
func (b *snapshotTextBuffer) ApplyModalKey(ev modalKeyEvent, clipboard string) bool {
	switch ev.code {
	case modalKeyLeft:
		switch {
		case ev.cmd:
			b.MoveHome()
		case ev.alt || ev.ctrl:
			b.MoveWordLeft()
		default:
			b.MoveLeft()
		}
		return true
	case modalKeyRight:
		switch {
		case ev.cmd:
			b.MoveEnd()
		case ev.alt || ev.ctrl:
			b.MoveWordRight()
		default:
			b.MoveRight()
		}
		return true
	case modalKeyUp, modalKeyHome, modalKeyLineStart:
		b.MoveHome()
		return true
	case modalKeyDown, modalKeyEnd, modalKeyLineEnd:
		b.MoveEnd()
		return true
	case modalKeyBackspace:
		switch {
		case ev.cmd:
			b.DeleteToStart()
		case ev.alt || ev.ctrl:
			b.DeleteWordLeft()
		default:
			b.Backspace()
		}
		return true
	case modalKeyDelete:
		switch {
		case ev.cmd:
			b.DeleteToEnd()
		case ev.alt || ev.ctrl:
			b.DeleteWordRight()
		default:
			b.DeleteForward()
		}
		return true
	case modalKeyPaste:
		b.Paste(clipboard)
		return true
	case modalKeyClearLine:
		b.DeleteToStart()
		return true
	case modalKeyKillEnd:
		b.DeleteToEnd()
		return true
	case modalKeyDelWord:
		b.DeleteWordLeft()
		return true
	default:
		return false
	}
}

// snapshotModal manages the F9 pre-modal framebuffer capture, frozen context, and comment dialog.
type snapshotModal struct {
	armCapture bool // true on the single frame F9 was pressed; captures screen before EndDrawing
	active     bool // true while comment dialog is open and blocking gameplay hotkeys
	wasPaused  bool // prior simulation pause state restored on Save or Cancel

	capturedAt  time.Time
	capturedImg *rl.Image
	details     telemetry.SnapshotDetails
	summaryLine string

	buf            snapshotTextBuffer
	blinkTime      float64
	scrollX        float32
	bsHoldTime     float64
	bsRepeatAccum  float64
	delHoldTime    float64
	delRepeatAcc   float64
	leftHoldTime   float64
	leftRepeatAcc  float64
	rightHoldTime  float64
	rightRepeatAcc float64
}

func newSnapshotModal() snapshotModal {
	return snapshotModal{
		buf: newSnapshotTextBuffer(snapshotMaxCommentRunes),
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
	m.buf.Clear()
	m.blinkTime = 0
	m.scrollX = 0
	m.bsHoldTime = 0
	m.bsRepeatAccum = 0
	m.delHoldTime = 0
	m.delRepeatAcc = 0
	m.leftHoldTime = 0
	m.leftRepeatAcc = 0
	m.rightHoldTime = 0
	m.rightRepeatAcc = 0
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
	m.blinkTime += dt

	if rl.IsKeyPressed(rl.KeyEscape) {
		drainModalKeyEvents()
		return snapshotActionCancel
	}
	if rl.IsKeyPressed(rl.KeyEnter) || rl.IsKeyPressed(rl.KeyKpEnter) {
		drainModalKeyEvents()
		return snapshotActionSave
	}

	mods := currentModifiers()
	shortcutMod := mods.cmd || mods.ctrl

	// Always drain queued Unicode characters so buffered input never leaks across frames.
	for ch := rl.GetCharPressed(); ch != 0; ch = rl.GetCharPressed() {
		if !shortcutMod {
			m.buf.InsertRune(ch)
			m.blinkTime = 0
		}
	}

	// On macOS, native NSEventTypeKeyDown events capture Cmd+Arrow, Alt+Arrow, Cmd/Alt+Backspace,
	// and OS key-repeat reliably even though Cocoa omits keyUp while Command is held.
	if hasNativeModalKeys() {
		for _, ev := range drainModalKeyEvents() {
			clip := ""
			if ev.code == modalKeyPaste {
				clip = rl.GetClipboardText()
			}
			if m.buf.ApplyModalKey(ev, clip) {
				m.blinkTime = 0
			}
		}
		return snapshotActionNone
	}

	// Cross-platform fallback (Linux / Windows): raylib key polling with hold-to-repeat.
	if shortcutMod && rl.IsKeyPressed(rl.KeyV) {
		m.buf.ApplyModalKey(modalKeyEvent{code: modalKeyPaste, cmd: mods.cmd, ctrl: mods.ctrl}, rl.GetClipboardText())
		m.blinkTime = 0
		return snapshotActionNone
	}
	if shortcutMod && rl.IsKeyPressed(rl.KeyU) {
		m.buf.ApplyModalKey(modalKeyEvent{code: modalKeyClearLine, cmd: mods.cmd, ctrl: mods.ctrl}, "")
		m.blinkTime = 0
		return snapshotActionNone
	}
	if mods.ctrl && !mods.cmd {
		switch {
		case rl.IsKeyPressed(rl.KeyA):
			m.buf.MoveHome()
			m.blinkTime = 0
		case rl.IsKeyPressed(rl.KeyE):
			m.buf.MoveEnd()
			m.blinkTime = 0
		case rl.IsKeyPressed(rl.KeyK):
			m.buf.DeleteToEnd()
			m.blinkTime = 0
		case rl.IsKeyPressed(rl.KeyW):
			m.buf.DeleteWordLeft()
			m.blinkTime = 0
		}
	}

	stepRepeat := func(key int32, holdTime, repeatAcc *float64, code modalKeyCode) {
		ev := modalKeyEvent{code: code, shift: mods.shift, alt: mods.alt, ctrl: mods.ctrl, cmd: mods.cmd}
		if rl.IsKeyPressed(key) {
			m.buf.ApplyModalKey(ev, "")
			m.blinkTime = 0
			*holdTime = 0
			*repeatAcc = 0
		} else if rl.IsKeyDown(key) && !mods.cmd {
			*holdTime += dt
			if *holdTime >= 0.35 {
				*repeatAcc += dt
				interval := 0.04
				if (code == modalKeyLeft || code == modalKeyRight) && (mods.alt || mods.ctrl) {
					interval = 0.08
				}
				for *repeatAcc >= interval {
					*repeatAcc -= interval
					m.buf.ApplyModalKey(ev, "")
					m.blinkTime = 0
				}
			}
		} else {
			*holdTime = 0
			*repeatAcc = 0
		}
	}

	stepRepeat(rl.KeyBackspace, &m.bsHoldTime, &m.bsRepeatAccum, modalKeyBackspace)
	stepRepeat(rl.KeyDelete, &m.delHoldTime, &m.delRepeatAcc, modalKeyDelete)
	stepRepeat(rl.KeyLeft, &m.leftHoldTime, &m.leftRepeatAcc, modalKeyLeft)
	stepRepeat(rl.KeyRight, &m.rightHoldTime, &m.rightRepeatAcc, modalKeyRight)

	if rl.IsKeyPressed(rl.KeyHome) || rl.IsKeyPressed(rl.KeyUp) {
		m.buf.MoveHome()
		m.blinkTime = 0
	}
	if rl.IsKeyPressed(rl.KeyEnd) || rl.IsKeyPressed(rl.KeyDown) {
		m.buf.MoveEnd()
		m.blinkTime = 0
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
	if scale < 0.75 {
		scale = 1.0
	}
	s := func(v float32) float32 { return float32(math.Round(float64(v * scale))) }
	pw := s(640)
	if maxW := screenW - s(32); maxW > s(360) && pw > maxW {
		pw = maxW
	}
	ph := s(196)
	px := float32(math.Round(float64((screenW - pw) * 0.5)))
	py := float32(math.Round(float64((screenH - ph) * 0.42)))
	if py < s(16) {
		py = s(16)
	}
	pad := s(18)
	panel := ui.R(px, py, pw, ph)
	summaryRect := ui.R(px+pad, py+s(38), pw-pad*2, s(18))
	inputBox := ui.R(px+pad, py+s(62), pw-pad*2, s(40))
	counterW := s(54)
	hintY := py + s(110)
	hintRect := ui.R(px+pad, hintY, pw-pad*2-counterW-s(8), s(16))
	dividerY := py + s(134)

	btnH := s(34)
	btnY := py + ph - btnH - s(14)
	saveW := s(140)
	cancelW := s(96)
	saveBtn := ui.R(px+pw-pad-saveW, btnY, saveW, btnH)
	cancelBtn := ui.R(saveBtn.X-s(10)-cancelW, btnY, cancelW, btnH)
	shortcutW := cancelBtn.X - (px + pad) - s(12)
	if shortcutW < 0 {
		shortcutW = 0
	}
	shortcutRect := ui.R(px+pad, btnY+s(10), shortcutW, s(16))

	return snapshotModalLayout{
		panel:         panel,
		titleX:        px + pad,
		titleY:        py + s(15),
		summaryRect:   summaryRect,
		inputBox:      inputBox,
		hintRect:      hintRect,
		counterRightX: px + pw - pad,
		counterY:      hintY,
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
	// Dim backdrop scrim while keeping the frozen battlefield readable behind it.
	rl.DrawRectangle(0, 0, int32(ctx.ScreenW), int32(ctx.ScreenH), rl.NewColor(6, 9, 14, 148))
	ctx.ConsumedMouse = true

	lay := computeSnapshotModalLayout(ctx.ScreenW, ctx.ScreenH, ctx.Scale)
	panel := lay.panel
	ctx.Panel(panel)

	// Header & captured-frame metadata line (clipped strictly to panel inner width)
	ctx.BoldLabel(lay.titleX, lay.titleY, "SAVE FEEDBACK SNAPSHOT (F9)", 15, rl.NewColor(116, 206, 255, 255))
	rl.BeginScissorMode(int32(lay.summaryRect.X), int32(lay.summaryRect.Y), int32(lay.summaryRect.W), int32(lay.summaryRect.H))
	ctx.Label(lay.summaryRect.X, lay.summaryRect.Y, m.summaryLine, 12, ctx.Style.TextMuted)
	rl.EndScissorMode()

	// Text input box
	boxR := lay.inputBox
	rl.DrawRectangleRec(rl.NewRectangle(boxR.X, boxR.Y, boxR.W, boxR.H), rl.NewColor(10, 14, 20, 245))
	rl.DrawRectangleLinesEx(rl.NewRectangle(boxR.X, boxR.Y, boxR.W, boxR.H), 1.5, rl.NewColor(84, 178, 246, 235))

	padX := ctx.S(10)
	textY := boxR.Y + ctx.S(11)
	maxVisW := boxR.W - padX*2
	textStr := m.buf.String()

	// Click inside text box positions the caret directly at the clicked rune boundary.
	if ctx.MousePressed && boxR.Contains(ctx.MouseX, ctx.MouseY) {
		clickX := ctx.MouseX - (boxR.X + padX - m.scrollX)
		bestIdx := len(m.buf.runes)
		bestDist := float32(1e9)
		fs := ctx.FontSize(14)
		for i := 0; i <= len(m.buf.runes); i++ {
			w := ui.MeasureText(string(m.buf.runes[:i]), fs).X
			d := w - clickX
			if d < 0 {
				d = -d
			}
			if d < bestDist {
				bestDist = d
				bestIdx = i
			}
		}
		m.buf.caret = bestIdx
		m.blinkTime = 0
	}

	rl.BeginScissorMode(int32(boxR.X+4), int32(boxR.Y+2), int32(boxR.W-8), int32(boxR.H-4))
	if len(m.buf.runes) == 0 {
		m.scrollX = 0
		ctx.Label(boxR.X+padX, textY, "Add a short comment (optional)...", 14, rl.NewColor(112, 128, 146, 210))
		if math.Mod(m.blinkTime, 1.0) < 0.55 {
			rl.DrawRectangle(int32(boxR.X+padX), int32(boxR.Y+ctx.S(9)), 2, int32(ctx.S(22)), rl.NewColor(126, 224, 255, 255))
		}
	} else {
		prefix := string(m.buf.runes[:m.buf.caret])
		caretXOffset := ui.MeasureText(prefix, ctx.FontSize(14)).X
		scrollX := m.scrollX
		if caretXOffset-scrollX > maxVisW-ctx.S(6) {
			scrollX = caretXOffset - (maxVisW - ctx.S(6))
		} else if caretXOffset-scrollX < 0 {
			scrollX = caretXOffset
		}
		if scrollX < 0 {
			scrollX = 0
		}
		m.scrollX = scrollX
		ctx.Label(boxR.X+padX-scrollX, textY, textStr, 14, ctx.Style.TextPrimary)
		if math.Mod(m.blinkTime, 1.0) < 0.55 {
			cx := boxR.X + padX + caretXOffset - scrollX
			rl.DrawRectangle(int32(cx), int32(boxR.Y+ctx.S(9)), 2, int32(ctx.S(22)), rl.NewColor(126, 224, 255, 255))
		}
	}
	rl.EndScissorMode()

	// Dedicated hint + character counter row strictly ABOVE the button row (no overlap possible)
	rl.BeginScissorMode(int32(lay.hintRect.X), int32(lay.hintRect.Y), int32(lay.hintRect.W), int32(lay.hintRect.H))
	ctx.Label(lay.hintRect.X, lay.hintRect.Y, "Saves PNG + full replayable JSON snapshot  ·  [Enter] Save  ·  [Esc] Cancel", 11, ctx.Style.TextMuted)
	rl.EndScissorMode()

	cntText := fmt.Sprintf("%d/%d", len(m.buf.runes), m.buf.maxRunes)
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
		rl.BeginScissorMode(int32(lay.shortcutRect.X), int32(lay.shortcutRect.Y), int32(lay.shortcutRect.W), int32(lay.shortcutRect.H))
		ctx.Label(lay.shortcutRect.X, lay.shortcutRect.Y, "Cmd/Alt+Arrows move  ·  Cmd+V paste", 11, rl.NewColor(118, 136, 156, 210))
		rl.EndScissorMode()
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
	details.Comment = strings.TrimSpace(m.buf.String())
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
