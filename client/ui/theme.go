package ui

// Theme holds logical (unscaled, 100%-baseline) spacing, control heights, typography sizes,
// and responsive layout breakpoints shared across all screens and HUD panels.
type Theme struct {
	PadXS float32
	PadSm float32
	PadMd float32
	PadLg float32

	GapXS float32
	GapSm float32
	GapMd float32
	GapLg float32

	RowCompact float32
	RowSm      float32
	RowMd      float32
	RowLg      float32

	FontXS     int32
	FontSm     int32
	FontMd     int32
	FontLg     int32
	FontHeader int32
	FontHero   int32

	FormLabelW          float32 // side-by-side label column width when wide
	FormStackThreshold  float32 // stack label above control when logical column width < threshold
	ToolbarWrapLogicalW float32 // wrap top bar to 2 rows when ScreenW/Scale < threshold
}

// DefaultTheme returns the standard compact dark-RTS layout token set.
func DefaultTheme() Theme {
	return Theme{
		PadXS: 4,
		PadSm: 8,
		PadMd: 14,
		PadLg: 20,

		GapXS: 4,
		GapSm: 6,
		GapMd: 10,
		GapLg: 14,

		RowCompact: 24,
		RowSm:      28,
		RowMd:      34,
		RowLg:      42,

		FontXS:     10,
		FontSm:     11,
		FontMd:     12,
		FontLg:     14,
		FontHeader: 17,
		FontHero:   24,

		FormLabelW:          92,
		FormStackThreshold:  360,
		ToolbarWrapLogicalW: 1180,
	}
}
