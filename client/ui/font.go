package ui

import (
	_ "embed"
	"math"

	rl "github.com/gen2brain/raylib-go/raylib"
)

//go:embed assets/ChakraPetch-Medium.ttf
var chakraMediumTTF []byte

//go:embed assets/ChakraPetch-Bold.ttf
var chakraBoldTTF []byte

var (
	fontMedium rl.Font
	fontBold   rl.Font
	fontsReady bool
)

// InitFonts loads the embedded OFL-licensed Chakra Petch Medium & Bold TrueType fonts onto the GPU
// at high supersampled resolution (64/96 px) so HUD & screen text stays crisp from 75% to 200% UI scale
// on both 1x and Retina displays. Must be called after rl.InitWindow.
func InitFonts() {
	if fontsReady {
		return
	}
	codepoints := make([]int32, 0, 128)
	for cp := int32(32); cp <= 126; cp++ {
		codepoints = append(codepoints, cp)
	}
	// Extended tactical HUD punctuation: • (bullet), ° (degree), — (em dash), – (en dash), × (multiply), ∞ (infinity)
	codepoints = append(codepoints, 0x2022, 0x00B0, 0x2014, 0x2013, 0x00D7, 0x221E)
	fontMedium = rl.LoadFontFromMemory(".ttf", chakraMediumTTF, 64, codepoints)
	fontBold = rl.LoadFontFromMemory(".ttf", chakraBoldTTF, 96, codepoints)
	if fontMedium.Texture.ID != 0 {
		rl.SetTextureFilter(fontMedium.Texture, rl.FilterBilinear)
	}
	if fontBold.Texture.ID != 0 {
		rl.SetTextureFilter(fontBold.Texture, rl.FilterBilinear)
	}
	fontsReady = fontMedium.Texture.ID != 0 && fontBold.Texture.ID != 0
}

// UnloadFonts releases the GPU font atlases before rl.CloseWindow.
func UnloadFonts() {
	if !fontsReady {
		return
	}
	rl.UnloadFont(fontMedium)
	rl.UnloadFont(fontBold)
	fontMedium = rl.Font{}
	fontBold = rl.Font{}
	fontsReady = false
}

// fontVisualSize scales logical fontSize slightly for TrueType ascender/descender balance vs raylib's
// default bitmap font so labels remain crisp and comfortably readable.
func fontVisualSize(size int32) float32 {
	return float32(size) * 1.18
}

func fontSpacing(size int32) float32 {
	return float32(math.Max(0.4, float64(size)*0.03))
}

func activeFont(bold bool) (rl.Font, bool) {
	if !fontsReady {
		return rl.Font{}, false
	}
	if bold {
		return fontBold, true
	}
	return fontMedium, true
}

// DrawText renders crisp anti-aliased Chakra Petch Medium text at (x, y).
func DrawText(text string, x, y float32, size int32, col rl.Color) {
	if f, ok := activeFont(false); ok {
		fs := fontVisualSize(size)
		sp := fontSpacing(size)
		rl.DrawTextEx(f, text, rl.NewVector2(float32(math.Round(float64(x))), float32(math.Round(float64(y)))), fs, sp, col)
		return
	}
	rl.DrawText(text, int32(x), int32(y), size, col)
}

// DrawTextBold renders crisp anti-aliased Chakra Petch Bold text at (x, y).
func DrawTextBold(text string, x, y float32, size int32, col rl.Color) {
	if f, ok := activeFont(true); ok {
		fs := fontVisualSize(size)
		sp := fontSpacing(size)
		rl.DrawTextEx(f, text, rl.NewVector2(float32(math.Round(float64(x))), float32(math.Round(float64(y)))), fs, sp, col)
		return
	}
	rl.DrawText(text, int32(x), int32(y), size, col)
}

// MeasureText returns the pixel width and height of text rendered in Chakra Petch Medium.
func MeasureText(text string, size int32) rl.Vector2 {
	if f, ok := activeFont(false); ok {
		return rl.MeasureTextEx(f, text, fontVisualSize(size), fontSpacing(size))
	}
	return rl.NewVector2(float32(rl.MeasureText(text, size)), float32(size))
}

// MeasureTextBold returns the pixel width and height of text rendered in Chakra Petch Bold.
func MeasureTextBold(text string, size int32) rl.Vector2 {
	if f, ok := activeFont(true); ok {
		return rl.MeasureTextEx(f, text, fontVisualSize(size), fontSpacing(size))
	}
	return rl.NewVector2(float32(rl.MeasureText(text, size)), float32(size))
}
