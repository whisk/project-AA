package mapfmt

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// Symmetry describes how a half/partial sketch expands to the full map.
type Symmetry string

const (
	SymmetryNone    Symmetry = "none"
	SymmetryMirrorX Symmetry = "mirror-x"
	SymmetryMirrorY Symmetry = "mirror-y"
	SymmetryRot180  Symmetry = "rot180"
	SymmetryHybrid  Symmetry = "hybrid" // rot180 outer ring + balanced asymmetric central prize zone
)

// MarkerKind identifies a sketch marker type.
type MarkerKind string

const (
	MarkerHQ      MarkerKind = "hq"
	MarkerFactory MarkerKind = "factory"
	MarkerFlag    MarkerKind = "flag"
	MarkerVehicle MarkerKind = "vehicle"
	MarkerSpot    MarkerKind = "spot"
)

// SketchMarker is a marker placed at sketch cell coordinates.
type SketchMarker struct {
	Kind    MarkerKind
	Subtype string // e.g., vehicle type or spot name
	Col     int
	Row     int
}

// Sketch is the coarse editable map description format.
type Sketch struct {
	Width       int // world units (128..2048)
	Height      int // world units (128..2048)
	CellSize    int // world units per sketch cell (8..64)
	Biome       string
	Symmetry    Symmetry
	CenterBox   [4]int  // optional [c0, r0, c1, r1] full-map sketch bounds of central asymmetric region for SymmetryHybrid
	LevelHeight float64 // optional override; 0 means default from physics.json
	Cols        int     // authored columns (Width/CellSize, or half if mirrored)
	Rows        int     // authored rows (Height/CellSize, or half if mirror-y)
	Heights     []uint8 // row-major 0..9, len = Cols*Rows
	Features    []byte  // row-major feature code char, len = Cols*Rows
	Markers     []SketchMarker
	Rules       *MapRules
}

const validFeatureChars = "./~L^h=dmsnMfrbuwtBDcx"

// ParseSketch reads and validates a coarse sketch text file.
func ParseSketch(r io.Reader) (*Sketch, error) {
	s := &Sketch{
		Biome:    "temperate",
		Symmetry: SymmetryNone,
	}

	var section string
	var heightLines []string
	var featureLines []string
	var ruleLines []string

	sc := bufio.NewScanner(r)
	lineNum := 0
	for sc.Scan() {
		lineNum++
		line := stripComment(sc.Text())
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}

		// Section headers or top-level directives
		if !strings.HasPrefix(line, " ") && !strings.HasPrefix(line, "\t") {
			fields := strings.Fields(trimmed)
			key := strings.ToLower(fields[0])
			switch key {
			case "heights", "features", "markers", "rules":
				section = key
				continue
			case "size":
				section = ""
				if len(fields) != 2 {
					return nil, fmt.Errorf("line %d: expected 'size WxH'", lineNum)
				}
				parts := strings.Split(strings.ToLower(fields[1]), "x")
				if len(parts) != 2 {
					return nil, fmt.Errorf("line %d: invalid size %q", lineNum, fields[1])
				}
				w, err1 := strconv.Atoi(parts[0])
				h, err2 := strconv.Atoi(parts[1])
				if err1 != nil || err2 != nil {
					return nil, fmt.Errorf("line %d: invalid size %q", lineNum, fields[1])
				}
				s.Width, s.Height = w, h
				continue
			case "cell":
				section = ""
				if len(fields) != 2 {
					return nil, fmt.Errorf("line %d: expected 'cell N'", lineNum)
				}
				c, err := strconv.Atoi(fields[1])
				if err != nil {
					return nil, fmt.Errorf("line %d: invalid cell size %q", lineNum, fields[1])
				}
				s.CellSize = c
				continue
			case "biome":
				section = ""
				if len(fields) != 2 {
					return nil, fmt.Errorf("line %d: expected 'biome NAME'", lineNum)
				}
				s.Biome = strings.ToLower(fields[1])
				continue
			case "symmetry":
				section = ""
				if len(fields) != 2 {
					return nil, fmt.Errorf("line %d: expected 'symmetry KIND'", lineNum)
				}
				sym := Symmetry(strings.ToLower(fields[1]))
				switch sym {
				case SymmetryNone, SymmetryMirrorX, SymmetryMirrorY, SymmetryRot180, SymmetryHybrid:
					s.Symmetry = sym
				case "rot180-center", "combined":
					s.Symmetry = SymmetryHybrid
				default:
					return nil, fmt.Errorf("line %d: unknown symmetry %q", lineNum, fields[1])
				}
				continue
			case "center_box":
				section = ""
				if len(fields) != 2 {
					return nil, fmt.Errorf("line %d: expected 'center_box c0,r0,c1,r1'", lineNum)
				}
				parts := strings.Split(fields[1], ",")
				if len(parts) != 4 {
					return nil, fmt.Errorf("line %d: invalid center_box %q", lineNum, fields[1])
				}
				var cb [4]int
				for i := 0; i < 4; i++ {
					v, err := strconv.Atoi(strings.TrimSpace(parts[i]))
					if err != nil {
						return nil, fmt.Errorf("line %d: invalid center_box %q", lineNum, fields[1])
					}
					cb[i] = v
				}
				s.CenterBox = cb
				continue
			case "level_height":
				section = ""
				if len(fields) != 2 {
					return nil, fmt.Errorf("line %d: expected 'level_height N'", lineNum)
				}
				lh, err := strconv.ParseFloat(fields[1], 64)
				if err != nil || lh <= 0 {
					return nil, fmt.Errorf("line %d: invalid level_height %q", lineNum, fields[1])
				}
				s.LevelHeight = lh
				continue
			default:
				return nil, fmt.Errorf("line %d: unknown directive %q", lineNum, fields[0])
			}
		}

		// Indented section content
		switch section {
		case "heights":
			heightLines = append(heightLines, strings.ReplaceAll(trimmed, " ", ""))
		case "features":
			featureLines = append(featureLines, strings.ReplaceAll(trimmed, " ", ""))
		case "markers":
			m, err := parseMarkerLine(trimmed, lineNum)
			if err != nil {
				return nil, err
			}
			s.Markers = append(s.Markers, m)
		case "rules":
			ruleLines = append(ruleLines, trimmed)
		default:
			return nil, fmt.Errorf("line %d: indented line outside section", lineNum)
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}

	if len(ruleLines) > 0 {
		rawRules := strings.Join(ruleLines, "\n")
		var mr MapRules
		if err := json.Unmarshal([]byte(rawRules), &mr); err != nil {
			return nil, fmt.Errorf("parse sketch rules JSON: %w", err)
		}
		if err := mr.Validate(); err != nil {
			return nil, err
		}
		s.Rules = &mr
	}
	if err := s.validateAndPopulate(heightLines, featureLines); err != nil {
		return nil, err
	}
	return s, nil
}

func stripComment(line string) string {
	if idx := strings.IndexByte(line, '#'); idx >= 0 {
		return line[:idx]
	}
	return line
}

func parseMarkerLine(trimmed string, lineNum int) (SketchMarker, error) {
	fields := strings.Fields(trimmed)
	if len(fields) < 2 {
		return SketchMarker{}, fmt.Errorf("line %d: invalid marker %q", lineNum, trimmed)
	}
	kind := MarkerKind(strings.ToLower(fields[0]))
	var coordStr string
	var subtype string
	switch kind {
	case MarkerHQ, MarkerFactory, MarkerFlag:
		if len(fields) != 2 {
			return SketchMarker{}, fmt.Errorf("line %d: expected '%s col,row'", lineNum, kind)
		}
		coordStr = fields[1]
	case "robot_factory":
		if len(fields) != 2 {
			return SketchMarker{}, fmt.Errorf("line %d: expected 'robot_factory col,row'", lineNum)
		}
		kind = MarkerFactory
		subtype = "robot"
		coordStr = fields[1]
	case "vehicle_factory":
		if len(fields) != 2 {
			return SketchMarker{}, fmt.Errorf("line %d: expected 'vehicle_factory col,row'", lineNum)
		}
		kind = MarkerFactory
		coordStr = fields[1]
	case MarkerVehicle, MarkerSpot:
		if len(fields) != 3 {
			return SketchMarker{}, fmt.Errorf("line %d: expected '%s name col,row'", lineNum, kind)
		}
		subtype = fields[1]
		coordStr = fields[2]
	default:
		return SketchMarker{}, fmt.Errorf("line %d: unknown marker kind %q", lineNum, fields[0])
	}
	parts := strings.Split(coordStr, ",")
	if len(parts) != 2 {
		return SketchMarker{}, fmt.Errorf("line %d: invalid coords %q", lineNum, coordStr)
	}
	col, err1 := strconv.Atoi(parts[0])
	row, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil {
		return SketchMarker{}, fmt.Errorf("line %d: invalid coords %q", lineNum, coordStr)
	}
	return SketchMarker{Kind: kind, Subtype: subtype, Col: col, Row: row}, nil
}

func (s *Sketch) validateAndPopulate(heightLines, featureLines []string) error {
	if s.Width < 128 || s.Width > 2048 || s.Height < 128 || s.Height > 2048 {
		return fmt.Errorf("map size %dx%d out of range [128..2048]", s.Width, s.Height)
	}
	if s.CellSize < 8 || s.CellSize > 64 {
		return fmt.Errorf("cell size %d out of range [8..64]", s.CellSize)
	}
	if s.Width%s.CellSize != 0 || s.Height%s.CellSize != 0 {
		return fmt.Errorf("map size %dx%d must be divisible by cell size %d", s.Width, s.Height, s.CellSize)
	}

	fullCols := s.Width / s.CellSize
	fullRows := s.Height / s.CellSize

	expCols, expRows := fullCols, fullRows
	switch s.Symmetry {
	case SymmetryMirrorX, SymmetryRot180:
		if fullCols%2 != 0 {
			return fmt.Errorf("symmetry %s requires even column count (got %d)", s.Symmetry, fullCols)
		}
		// Allow either half-width (authored half) or full-width (already expanded).
		if len(heightLines) > 0 && len(heightLines[0]) == fullCols/2 {
			expCols = fullCols / 2
		}
	case SymmetryMirrorY:
		if fullRows%2 != 0 {
			return fmt.Errorf("symmetry %s requires even row count (got %d)", s.Symmetry, fullRows)
		}
		if len(heightLines) == fullRows/2 {
			expRows = fullRows / 2
		}
	}

	if len(heightLines) != expRows {
		return fmt.Errorf("heights: got %d rows, expected %d", len(heightLines), expRows)
	}
	if len(featureLines) != expRows {
		return fmt.Errorf("features: got %d rows, expected %d", len(featureLines), expRows)
	}

	s.Cols = expCols
	s.Rows = expRows
	s.Heights = make([]uint8, expCols*expRows)
	s.Features = make([]byte, expCols*expRows)

	for r := 0; r < expRows; r++ {
		if len(heightLines[r]) != expCols {
			return fmt.Errorf("heights row %d: got %d cols, expected %d", r, len(heightLines[r]), expCols)
		}
		if len(featureLines[r]) != expCols {
			return fmt.Errorf("features row %d: got %d cols, expected %d", r, len(featureLines[r]), expCols)
		}
		for c := 0; c < expCols; c++ {
			hc := heightLines[r][c]
			if hc < '0' || hc > '9' {
				return fmt.Errorf("heights(%d,%d): invalid height char %q", c, r, hc)
			}
			fc := featureLines[r][c]
			if !strings.ContainsRune(validFeatureChars, rune(fc)) {
				return fmt.Errorf("features(%d,%d): invalid feature char %q", c, r, fc)
			}
			idx := r*expCols + c
			s.Heights[idx] = hc - '0'
			s.Features[idx] = fc
		}
	}

	for _, m := range s.Markers {
		if m.Col < 0 || m.Col >= expCols || m.Row < 0 || m.Row >= expRows {
			return fmt.Errorf("marker %s at (%d,%d) out of authored bounds %dx%d", m.Kind, m.Col, m.Row, expCols, expRows)
		}
	}
	return nil
}

// Expand returns a full-size copy of the sketch with symmetry applied.
func (s *Sketch) Expand() (*Sketch, error) {
	fullCols := s.Width / s.CellSize
	fullRows := s.Height / s.CellSize

	out := &Sketch{
		Width:       s.Width,
		Height:      s.Height,
		CellSize:    s.CellSize,
		Biome:       s.Biome,
		Symmetry:    s.Symmetry,
		CenterBox:   s.CenterBox,
		LevelHeight: s.LevelHeight,
		Cols:        fullCols,
		Rows:        fullRows,
		Heights:     make([]uint8, fullCols*fullRows),
		Features:    make([]byte, fullCols*fullRows),
		Rules:       s.Rules,
	}

	if s.Cols == fullCols && s.Rows == fullRows {
		copy(out.Heights, s.Heights)
		copy(out.Features, s.Features)
		out.Markers = append([]SketchMarker(nil), s.Markers...)
		return out, nil
	}

	switch s.Symmetry {
	case SymmetryMirrorX:
		for r := 0; r < fullRows; r++ {
			for c := 0; c < s.Cols; c++ {
				h := s.Heights[r*s.Cols+c]
				f := s.Features[r*s.Cols+c]
				out.Heights[r*fullCols+c] = h
				out.Features[r*fullCols+c] = f
				mc := fullCols - 1 - c
				out.Heights[r*fullCols+mc] = h
				out.Features[r*fullCols+mc] = f
			}
		}
		for _, m := range s.Markers {
			out.Markers = append(out.Markers, m)
			mm := m
			mm.Col = fullCols - 1 - m.Col
			if mm.Kind == MarkerSpot {
				mm.Subtype = m.Subtype + "_mirror"
			}
			out.Markers = append(out.Markers, mm)
		}
	case SymmetryMirrorY:
		for r := 0; r < s.Rows; r++ {
			for c := 0; c < fullCols; c++ {
				h := s.Heights[r*fullCols+c]
				f := s.Features[r*fullCols+c]
				out.Heights[r*fullCols+c] = h
				out.Features[r*fullCols+c] = f
				mr := fullRows - 1 - r
				out.Heights[mr*fullCols+c] = h
				out.Features[mr*fullCols+c] = f
			}
		}
		for _, m := range s.Markers {
			out.Markers = append(out.Markers, m)
			mm := m
			mm.Row = fullRows - 1 - m.Row
			if mm.Kind == MarkerSpot {
				mm.Subtype = m.Subtype + "_mirror"
			}
			out.Markers = append(out.Markers, mm)
		}
	case SymmetryRot180:
		for r := 0; r < fullRows; r++ {
			for c := 0; c < s.Cols; c++ {
				h := s.Heights[r*s.Cols+c]
				f := s.Features[r*s.Cols+c]
				out.Heights[r*fullCols+c] = h
				out.Features[r*fullCols+c] = f
				mc := fullCols - 1 - c
				mr := fullRows - 1 - r
				out.Heights[mr*fullCols+mc] = h
				out.Features[mr*fullCols+mc] = f
			}
		}
		for _, m := range s.Markers {
			out.Markers = append(out.Markers, m)
			mm := m
			mm.Col = fullCols - 1 - m.Col
			mm.Row = fullRows - 1 - m.Row
			if mm.Kind == MarkerSpot {
				mm.Subtype = m.Subtype + "_mirror"
			}
			out.Markers = append(out.Markers, mm)
		}
	default:
		return nil, fmt.Errorf("cannot expand sketch %dx%d -> %dx%d with symmetry %q", s.Cols, s.Rows, fullCols, fullRows, s.Symmetry)
	}

	return out, nil
}

// Write serializes the sketch back to the plain-text format.
func (s *Sketch) Write(w io.Writer) error {
	var b strings.Builder
	fmt.Fprintf(&b, "size %dx%d\n", s.Width, s.Height)
	fmt.Fprintf(&b, "cell %d\n", s.CellSize)
	fmt.Fprintf(&b, "biome %s\n", s.Biome)
	if s.Symmetry != "" && s.Symmetry != SymmetryNone {
		fmt.Fprintf(&b, "symmetry %s\n", s.Symmetry)
	}
	if s.Symmetry == SymmetryHybrid && s.CenterBox[2] > s.CenterBox[0] && s.CenterBox[3] > s.CenterBox[1] {
		fmt.Fprintf(&b, "center_box %d,%d,%d,%d\n", s.CenterBox[0], s.CenterBox[1], s.CenterBox[2], s.CenterBox[3])
	}
	if s.LevelHeight > 0 {
		fmt.Fprintf(&b, "level_height %g\n", s.LevelHeight)
	}
	b.WriteString("heights\n")
	for r := 0; r < s.Rows; r++ {
		b.WriteString("  ")
		for c := 0; c < s.Cols; c++ {
			b.WriteByte('0' + s.Heights[r*s.Cols+c])
		}
		b.WriteByte('\n')
	}
	b.WriteString("features\n")
	for r := 0; r < s.Rows; r++ {
		b.WriteString("  ")
		for c := 0; c < s.Cols; c++ {
			b.WriteByte(s.Features[r*s.Cols+c])
		}
		b.WriteByte('\n')
	}
	if len(s.Markers) > 0 {
		b.WriteString("markers\n")
		for _, m := range s.Markers {
			if m.Kind == MarkerFactory && m.Subtype == "robot" {
				fmt.Fprintf(&b, "  robot_factory %d,%d\n", m.Col, m.Row)
			} else if m.Subtype != "" {
				fmt.Fprintf(&b, "  %s %s %d,%d\n", m.Kind, m.Subtype, m.Col, m.Row)
			} else {
				fmt.Fprintf(&b, "  %s %d,%d\n", m.Kind, m.Col, m.Row)
			}
		}
	}
	if s.Rules != nil {
		if raw, err := json.MarshalIndent(s.Rules, "  ", "  "); err == nil {
			b.WriteString("rules\n  ")
			b.Write(raw)
			b.WriteByte('\n')
		}
	}
	_, err := io.WriteString(w, b.String())
	return err
}

// HeightAt returns the sketch height level at (col, row), clamped to bounds.
func (s *Sketch) HeightAt(col, row int) uint8 {
	if col < 0 {
		col = 0
	} else if col >= s.Cols {
		col = s.Cols - 1
	}
	if row < 0 {
		row = 0
	} else if row >= s.Rows {
		row = s.Rows - 1
	}
	return s.Heights[row*s.Cols+col]
}

// FeatureAt returns the sketch feature char at (col, row), or '.' if out of bounds.
func (s *Sketch) FeatureAt(col, row int) byte {
	if col < 0 || col >= s.Cols || row < 0 || row >= s.Rows {
		return '.'
	}
	return s.Features[row*s.Cols+col]
}
