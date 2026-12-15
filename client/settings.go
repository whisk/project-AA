package client

import (
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/whisk/project-aa/client/render"
)

// RangeCircleMode controls when weapon range rings are drawn in-match.
type RangeCircleMode string

const (
	RangeCirclesSelected RangeCircleMode = "selected"
	RangeCirclesAlways   RangeCircleMode = "always"
	RangeCirclesNever    RangeCircleMode = "never"
)

// HealthBarMode controls when world-space unit HP bars are visible.
type HealthBarMode string

const (
	HealthBarsDamagedOrSelected HealthBarMode = "damaged_and_selected"
	HealthBarsSelected          HealthBarMode = "selected"
	HealthBarsAlways            HealthBarMode = "always"
)

// AlertSettings selects which gameplay alert categories appear in the alert feed & minimap pings.
type AlertSettings struct {
	UnderAttack bool `json:"underAttack"`
	Sectors     bool `json:"sectors"`
	Structures  bool `json:"structures"`
	Domination  bool `json:"domination"`
	UnitReady   bool `json:"unitReady"`
}

// Settings holds all user-configurable client preferences persisted to settings.json.
// (Fog-of-war settings are intentionally omitted until Phase 3.)
type Settings struct {
	Version int `json:"version"`

	// Controls & Input
	InputMode       InputMode `json:"inputMode"`
	EdgeScroll      bool      `json:"edgeScroll"`
	EdgeScrollSpeed float64   `json:"edgeScrollSpeed"`
	PanSpeed        float64   `json:"panSpeed"`
	ZoomSpeed       float64   `json:"zoomSpeed"`

	// Display & HUD
	UIScale        float32         `json:"uiScale"`
	Fullscreen     bool            `json:"fullscreen"`
	CameraPitchDeg float64         `json:"cameraPitchDeg"`
	Isolines       string          `json:"isolines"`
	RangeCircles   RangeCircleMode `json:"rangeCircles"`
	HealthBars     HealthBarMode   `json:"healthBars"`
	Alerts         AlertSettings   `json:"alerts"`

	// Audio (persisted now, wired once audio lands)
	MasterVolume float64 `json:"masterVolume"`
	SFXVolume    float64 `json:"sfxVolume"`
	UIVolume     float64 `json:"uiVolume"`

	// Quick Start remembered preferences
	QuickStartPreset     string `json:"quickStartPreset"`
	QuickStartDifficulty string `json:"quickStartDifficulty"`

	// Rebindable hotkeys
	Keybinds map[ActionID]int32 `json:"keybinds"`
}

// DefaultSettings returns the clean default Settings configuration.
func DefaultSettings() Settings {
	return Settings{
		Version:              1,
		InputMode:            InputAuto,
		EdgeScroll:           true,
		EdgeScrollSpeed:      1.0,
		PanSpeed:             1.1,
		ZoomSpeed:            0.12,
		UIScale:              1.0,
		Fullscreen:           false,
		CameraPitchDeg:       70.0,
		Isolines:             "1x",
		RangeCircles:         RangeCirclesSelected,
		HealthBars:           HealthBarsDamagedOrSelected,
		Alerts:               AlertSettings{UnderAttack: true, Sectors: true, Structures: true, Domination: true, UnitReady: false},
		MasterVolume:         0.80,
		SFXVolume:            0.85,
		UIVolume:             0.75,
		QuickStartPreset:     "medium",
		QuickStartDifficulty: "normal",
		Keybinds:             DefaultKeybinds(),
	}
}

// Sanitize clamps numeric settings into valid ranges and fills any missing keybindings.
func (s *Settings) Sanitize() {
	def := DefaultSettings()
	if s.Version <= 0 {
		s.Version = 1
	}
	switch s.InputMode {
	case InputAuto, InputMouse, InputTrackpad:
	default:
		s.InputMode = def.InputMode
	}
	if s.EdgeScrollSpeed < 0.3 || s.EdgeScrollSpeed > 2.5 {
		s.EdgeScrollSpeed = def.EdgeScrollSpeed
	}
	if s.PanSpeed < 0.4 || s.PanSpeed > 2.5 {
		s.PanSpeed = def.PanSpeed
	}
	if s.ZoomSpeed < 0.04 || s.ZoomSpeed > 0.30 {
		s.ZoomSpeed = def.ZoomSpeed
	}
	if s.UIScale < 0.75 || s.UIScale > 2.0 {
		s.UIScale = def.UIScale
	}
	if s.CameraPitchDeg < MinCameraPitchDeg || s.CameraPitchDeg > MaxCameraPitchDeg {
		s.CameraPitchDeg = def.CameraPitchDeg
	}
	switch s.Isolines {
	case "1x", "2x", "off":
	default:
		s.Isolines = def.Isolines
	}
	switch s.RangeCircles {
	case RangeCirclesSelected, RangeCirclesAlways, RangeCirclesNever:
	default:
		s.RangeCircles = def.RangeCircles
	}
	switch s.HealthBars {
	case HealthBarsDamagedOrSelected, HealthBarsSelected, HealthBarsAlways:
	default:
		s.HealthBars = def.HealthBars
	}
	s.MasterVolume = clamp01(s.MasterVolume)
	s.SFXVolume = clamp01(s.SFXVolume)
	s.UIVolume = clamp01(s.UIVolume)
	switch s.QuickStartPreset {
	case "small", "medium", "large", "huge":
	default:
		s.QuickStartPreset = def.QuickStartPreset
	}
	switch s.QuickStartDifficulty {
	case "easy", "normal", "hard", "brutal":
	default:
		s.QuickStartDifficulty = def.QuickStartDifficulty
	}
	if s.Keybinds == nil {
		s.Keybinds = DefaultKeybinds()
	} else {
		for act, key := range def.Keybinds {
			if _, ok := s.Keybinds[act]; !ok {
				s.Keybinds[act] = key
			}
		}
	}
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

// ContourMode converts the persisted Isolines string into render.ContourMode.
func (s Settings) ContourMode() render.ContourMode {
	switch s.Isolines {
	case "2x":
		return render.ContourDense
	case "off":
		return render.ContourNone
	default:
		return render.ContourRare
	}
}

// DefaultSettingsPath returns os.UserConfigDir()/rts-demo/settings.json.
func DefaultSettingsPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "rts-demo", "settings.json"), nil
}

// LoadSettings reads Settings from DefaultSettingsPath(), falling back cleanly to DefaultSettings().
func LoadSettings() Settings {
	p, err := DefaultSettingsPath()
	if err != nil {
		return DefaultSettings()
	}
	s, err := LoadSettingsFrom(p)
	if err != nil {
		return DefaultSettings()
	}
	return s
}

// LoadSettingsFrom reads Settings JSON from path.
func LoadSettingsFrom(path string) (Settings, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return DefaultSettings(), err
	}
	s := DefaultSettings()
	if err := json.Unmarshal(data, &s); err != nil {
		return DefaultSettings(), err
	}
	s.Sanitize()
	return s, nil
}

// SaveSettings atomically persists Settings to DefaultSettingsPath().
func SaveSettings(s Settings) error {
	p, err := DefaultSettingsPath()
	if err != nil {
		return err
	}
	return SaveSettingsTo(p, s)
}

// SaveSettingsTo atomically writes Settings JSON to path (.tmp + os.Rename).
func SaveSettingsTo(path string, s Settings) error {
	s.Sanitize()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
