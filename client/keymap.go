package client

import (
	"fmt"

	rl "github.com/gen2brain/raylib-go/raylib"
)

// ActionID names a rebindable keyboard action.
type ActionID string

const (
	ActionAttackMove   ActionID = "attack_move"
	ActionAttackGround ActionID = "attack_ground"
	ActionPatrol       ActionID = "patrol"
	ActionStop         ActionID = "stop"
	ActionHoldPosition ActionID = "hold_position"
	ActionFireStance   ActionID = "fire_stance"
	ActionMoveStance   ActionID = "move_stance"

	ActionBuildTurret   ActionID = "build_turret"
	ActionBuildHowitzer ActionID = "build_howitzer"
	ActionIdleFactory   ActionID = "idle_factory"
	ActionJumpAlert     ActionID = "jump_alert"
	ActionPause         ActionID = "pause"
	ActionSpeedDown     ActionID = "speed_down"
	ActionSpeedUp       ActionID = "speed_up"

	ActionPanUp         ActionID = "pan_up"
	ActionPanDown       ActionID = "pan_down"
	ActionPanLeft       ActionID = "pan_left"
	ActionPanRight      ActionID = "pan_right"
	ActionZoomIn        ActionID = "zoom_in"
	ActionZoomOut       ActionID = "zoom_out"
	ActionTiltDown      ActionID = "tilt_down"
	ActionTiltUp        ActionID = "tilt_up"
	ActionCyclePitch    ActionID = "cycle_pitch"
	ActionCycleIsolines ActionID = "cycle_isolines"
	ActionCycleMinimap  ActionID = "cycle_minimap"

	ActionHelp        ActionID = "help"
	ActionTelemetry   ActionID = "telemetry"
	ActionToggleInput ActionID = "toggle_input"
	ActionSnapshot    ActionID = "snapshot"
)

// ActionMeta describes a rebindable action for display in the Settings Keybindings tab.
type ActionMeta struct {
	ID       ActionID
	Category string
	Label    string
	Default  int32
}

// AllActions lists every rebindable action in deterministic display order.
var AllActions = []ActionMeta{
	{ID: ActionAttackMove, Category: "Orders & Stances", Label: "Attack-Move", Default: rl.KeyA},
	{ID: ActionAttackGround, Category: "Orders & Stances", Label: "Attack-Ground (Force Fire)", Default: rl.KeyG},
	{ID: ActionPatrol, Category: "Orders & Stances", Label: "Patrol Loop", Default: rl.KeyP},
	{ID: ActionStop, Category: "Orders & Stances", Label: "Stop Units", Default: rl.KeyS},
	{ID: ActionHoldPosition, Category: "Orders & Stances", Label: "Hold Position", Default: rl.KeyH},
	{ID: ActionFireStance, Category: "Orders & Stances", Label: "Toggle Fire Stance", Default: rl.KeyF},
	{ID: ActionMoveStance, Category: "Orders & Stances", Label: "Cycle Move Stance", Default: rl.KeyJ},

	{ID: ActionBuildTurret, Category: "Match & Base", Label: "Build Gun Turret", Default: rl.KeyB},
	{ID: ActionBuildHowitzer, Category: "Match & Base", Label: "Build Howitzer", Default: rl.KeyN},
	{ID: ActionIdleFactory, Category: "Match & Base", Label: "Cycle Idle Factory", Default: rl.KeyPeriod},
	{ID: ActionJumpAlert, Category: "Match & Base", Label: "Jump to Alert", Default: rl.KeyTab},
	{ID: ActionPause, Category: "Match & Base", Label: "Active Pause", Default: rl.KeySpace},
	{ID: ActionSpeedDown, Category: "Match & Base", Label: "Decrease Game Speed", Default: rl.KeyLeftBracket},
	{ID: ActionSpeedUp, Category: "Match & Base", Label: "Increase Game Speed", Default: rl.KeyRightBracket},

	{ID: ActionPanUp, Category: "Camera & View", Label: "Pan North", Default: rl.KeyUp},
	{ID: ActionPanDown, Category: "Camera & View", Label: "Pan South", Default: rl.KeyDown},
	{ID: ActionPanLeft, Category: "Camera & View", Label: "Pan West", Default: rl.KeyLeft},
	{ID: ActionPanRight, Category: "Camera & View", Label: "Pan East", Default: rl.KeyRight},
	{ID: ActionZoomIn, Category: "Camera & View", Label: "Zoom In", Default: rl.KeyEqual},
	{ID: ActionZoomOut, Category: "Camera & View", Label: "Zoom Out", Default: rl.KeyMinus},
	{ID: ActionTiltDown, Category: "Camera & View", Label: "Tilt Pitch Lower", Default: rl.KeyQ},
	{ID: ActionTiltUp, Category: "Camera & View", Label: "Tilt Pitch Higher", Default: rl.KeyE},
	{ID: ActionCyclePitch, Category: "Camera & View", Label: "Cycle Pitch Presets", Default: rl.KeyV},
	{ID: ActionCycleIsolines, Category: "Camera & View", Label: "Cycle Terrain Isolines", Default: rl.KeyI},
	{ID: ActionCycleMinimap, Category: "Camera & View", Label: "Cycle Minimap Size", Default: rl.KeyM},

	{ID: ActionHelp, Category: "System", Label: "Toggle Controls Help", Default: rl.KeySlash},
	{ID: ActionTelemetry, Category: "System", Label: "Cycle Telemetry Overlay", Default: rl.KeyF5},
	{ID: ActionToggleInput, Category: "System", Label: "Toggle Mouse / Trackpad", Default: rl.KeyF6},
	{ID: ActionSnapshot, Category: "System", Label: "Save Feedback Snapshot", Default: rl.KeyF9},
}

// DefaultKeybinds returns a fresh map of default action -> raylib keycode bindings.
func DefaultKeybinds() map[ActionID]int32 {
	out := make(map[ActionID]int32, len(AllActions))
	for _, a := range AllActions {
		out[a.ID] = a.Default
	}
	return out
}

// Keymap wraps active action keybindings with lookup, conflict detection, and safe swapping.
type Keymap struct {
	Binds map[ActionID]int32
}

// NewKeymap constructs a Keymap from saved bindings (filling any missing actions with defaults).
func NewKeymap(saved map[ActionID]int32) *Keymap {
	m := DefaultKeybinds()
	for k, v := range saved {
		if v > 0 {
			m[k] = v
		}
	}
	return &Keymap{Binds: m}
}

// Key returns the bound raylib keycode for action (or 0 if unbound).
func (km *Keymap) Key(act ActionID) int32 {
	if km == nil {
		for _, a := range AllActions {
			if a.ID == act {
				return a.Default
			}
		}
		return 0
	}
	return km.Binds[act]
}

// Pressed reports whether the key bound to act was pressed this frame.
func (km *Keymap) Pressed(act ActionID) bool {
	k := km.Key(act)
	return k > 0 && rl.IsKeyPressed(k)
}

// Down reports whether the key bound to act is currently held down.
func (km *Keymap) Down(act ActionID) bool {
	k := km.Key(act)
	return k > 0 && rl.IsKeyDown(k)
}

// Label returns the short human-readable key name for act (e.g. "A", "Space", "Tab").
func (km *Keymap) Label(act ActionID) string {
	return KeyCodeLabel(km.Key(act))
}

// FindConflict returns another action already using key, if any.
func (km *Keymap) FindConflict(act ActionID, key int32) (ActionID, bool) {
	if km == nil || key <= 0 {
		return "", false
	}
	for _, a := range AllActions {
		if a.ID == act {
			continue
		}
		if km.Binds[a.ID] == key {
			return a.ID, true
		}
	}
	return "", false
}

// TryAssign binds key to act if no other action uses it; otherwise returns the conflicting ActionID
// without modifying the map (preventing silent overwrites).
func (km *Keymap) TryAssign(act ActionID, key int32) (conflict ActionID, assigned bool) {
	if km == nil || key <= 0 {
		return "", false
	}
	if other, has := km.FindConflict(act, key); has {
		return other, false
	}
	km.Binds[act] = key
	return "", true
}

// Swap exchanges keybindings between two actions.
func (km *Keymap) Swap(a, b ActionID) {
	if km == nil {
		return
	}
	km.Binds[a], km.Binds[b] = km.Binds[b], km.Binds[a]
}

// ForceAssign binds key to act and unbinds any previously conflicting action.
func (km *Keymap) ForceAssign(act ActionID, key int32) {
	if km == nil || key <= 0 {
		return
	}
	if other, has := km.FindConflict(act, key); has {
		km.Binds[other] = 0
	}
	km.Binds[act] = key
}

// ResetDefaults restores all actions to their default keys.
func (km *Keymap) ResetDefaults() {
	km.Binds = DefaultKeybinds()
}

// ActionLabel returns the display name of an ActionID.
func ActionLabel(id ActionID) string {
	for _, a := range AllActions {
		if a.ID == id {
			return a.Label
		}
	}
	return string(id)
}

// IsBindableKey reports whether a raylib keycode is eligible for rebinding (excludes Esc and bare modifiers).
func IsBindableKey(k int32) bool {
	if k <= 0 || k == rl.KeyEscape {
		return false
	}
	switch k {
	case rl.KeyLeftShift, rl.KeyRightShift,
		rl.KeyLeftControl, rl.KeyRightControl,
		rl.KeyLeftAlt, rl.KeyRightAlt,
		rl.KeyLeftSuper, rl.KeyRightSuper,
		rl.KeyCapsLock, rl.KeyScrollLock, rl.KeyNumLock:
		return false
	}
	return true
}

// CaptureBindableKey polls raylib for a newly pressed bindable key (Esc cancels).
func CaptureBindableKey() (key int32, canceled bool, ok bool) {
	if rl.IsKeyPressed(rl.KeyEscape) {
		return 0, true, false
	}
	for {
		k := rl.GetKeyPressed()
		if k == 0 {
			break
		}
		if IsBindableKey(k) {
			return k, false, true
		}
	}
	return 0, false, false
}

// KeyCodeLabel formats a raylib keycode into a clean short UI string.
func KeyCodeLabel(k int32) string {
	if k <= 0 {
		return "Unbound"
	}
	if k >= rl.KeyA && k <= rl.KeyZ {
		return string(rune('A' + (k - rl.KeyA)))
	}
	if k >= rl.KeyZero && k <= rl.KeyNine {
		return string(rune('0' + (k - rl.KeyZero)))
	}
	if k >= rl.KeyF1 && k <= rl.KeyF12 {
		return fmt.Sprintf("F%d", 1+(k-rl.KeyF1))
	}
	switch k {
	case rl.KeySpace:
		return "Space"
	case rl.KeyTab:
		return "Tab"
	case rl.KeyEnter, rl.KeyKpEnter:
		return "Enter"
	case rl.KeyBackspace:
		return "Backspace"
	case rl.KeyDelete:
		return "Delete"
	case rl.KeyUp:
		return "Up"
	case rl.KeyDown:
		return "Down"
	case rl.KeyLeft:
		return "Left"
	case rl.KeyRight:
		return "Right"
	case rl.KeyHome:
		return "Home"
	case rl.KeyEnd:
		return "End"
	case rl.KeyPageUp:
		return "PgUp"
	case rl.KeyPageDown:
		return "PgDn"
	case rl.KeyLeftBracket:
		return "["
	case rl.KeyRightBracket:
		return "]"
	case rl.KeySemicolon:
		return ";"
	case rl.KeyApostrophe:
		return "'"
	case rl.KeyComma:
		return ","
	case rl.KeyPeriod:
		return "."
	case rl.KeySlash:
		return "/"
	case rl.KeyBackSlash:
		return "\\"
	case rl.KeyMinus:
		return "-"
	case rl.KeyEqual:
		return "="
	case rl.KeyGrave:
		return "`"
	default:
		return fmt.Sprintf("Key %d", k)
	}
}
