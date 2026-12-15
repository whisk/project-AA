package ui

import "unicode"

// KeyCode identifies logical text-editing navigation and shortcut keys delivered either by
// native macOS -[NSApplication sendEvent:] capture or cross-platform raylib key polling.
// Values MUST stay synchronized with RTSModalKey* in client/trackpad_darwin.m.
type KeyCode int

const (
	KeyNone KeyCode = iota
	KeyLeft
	KeyRight
	KeyUp
	KeyDown
	KeyHome
	KeyEnd
	KeyBackspace
	KeyDelete
	KeyPaste
	KeyClearLine
	KeyLineStart
	KeyLineEnd
	KeyKillEnd
	KeyDelWord
	KeyCopy
	KeySelectAll
)

// KeyEvent carries one editing key press with its live modifier flags.
type KeyEvent struct {
	Code  KeyCode
	Shift bool
	Alt   bool
	Ctrl  bool
	Cmd   bool
}

// TextBuffer is a pure-Go editable UTF-8 rune buffer with caret navigation, select-all,
// word jumping/deleting, and paste sanitization shared by every text input across the client.
type TextBuffer struct {
	Runes     []rune
	Caret     int
	MaxRunes  int
	SelectAll bool
}

// NewTextBuffer initializes a TextBuffer capped at maxRunes (default 240 if <= 0).
func NewTextBuffer(maxRunes int) TextBuffer {
	if maxRunes <= 0 {
		maxRunes = 240
	}
	return TextBuffer{MaxRunes: maxRunes}
}

// String returns the current buffer contents.
func (b *TextBuffer) String() string {
	return string(b.Runes)
}

// SetText replaces the buffer contents (clamped to MaxRunes) and places the caret at the end.
func (b *TextBuffer) SetText(s string) {
	b.Runes = b.Runes[:0]
	b.Caret = 0
	b.SelectAll = false
	b.Paste(s)
}

// Clear empties the buffer and resets caret & selection.
func (b *TextBuffer) Clear() {
	b.Runes = b.Runes[:0]
	b.Caret = 0
	b.SelectAll = false
}

// InsertRune inserts a single printable rune at the caret (replacing all text if SelectAll is set).
func (b *TextBuffer) InsertRune(r rune) {
	if !unicode.IsPrint(r) || r == '\t' || r == '\n' || r == '\r' {
		return
	}
	if b.SelectAll {
		b.Clear()
	}
	if b.MaxRunes > 0 && len(b.Runes) >= b.MaxRunes {
		return
	}
	if b.Caret < 0 {
		b.Caret = 0
	}
	if b.Caret > len(b.Runes) {
		b.Caret = len(b.Runes)
	}
	b.Runes = append(b.Runes, 0)
	copy(b.Runes[b.Caret+1:], b.Runes[b.Caret:])
	b.Runes[b.Caret] = r
	b.Caret++
}

// Paste inserts sanitized single-line text at the caret (replacing all text if SelectAll is set).
func (b *TextBuffer) Paste(s string) {
	if b.SelectAll && s != "" {
		b.Clear()
	}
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

// Backspace removes the rune before the caret (or clears all if SelectAll is active).
func (b *TextBuffer) Backspace() {
	if b.SelectAll {
		b.Clear()
		return
	}
	if b.Caret <= 0 || len(b.Runes) == 0 {
		return
	}
	copy(b.Runes[b.Caret-1:], b.Runes[b.Caret:])
	b.Runes = b.Runes[:len(b.Runes)-1]
	b.Caret--
}

// DeleteForward removes the rune after the caret (or clears all if SelectAll is active).
func (b *TextBuffer) DeleteForward() {
	if b.SelectAll {
		b.Clear()
		return
	}
	if b.Caret < 0 || b.Caret >= len(b.Runes) {
		return
	}
	copy(b.Runes[b.Caret:], b.Runes[b.Caret+1:])
	b.Runes = b.Runes[:len(b.Runes)-1]
}

// MoveLeft moves the caret one rune left (or to start if SelectAll was active).
func (b *TextBuffer) MoveLeft() {
	if b.SelectAll {
		b.SelectAll = false
		b.Caret = 0
		return
	}
	if b.Caret > 0 {
		b.Caret--
	}
}

// MoveRight moves the caret one rune right (or to end if SelectAll was active).
func (b *TextBuffer) MoveRight() {
	if b.SelectAll {
		b.SelectAll = false
		b.Caret = len(b.Runes)
		return
	}
	if b.Caret < len(b.Runes) {
		b.Caret++
	}
}

// MoveHome moves the caret to the start of the buffer.
func (b *TextBuffer) MoveHome() {
	b.SelectAll = false
	b.Caret = 0
}

// MoveEnd moves the caret to the end of the buffer.
func (b *TextBuffer) MoveEnd() {
	b.SelectAll = false
	b.Caret = len(b.Runes)
}

func isWordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_'
}

// MoveWordLeft moves the caret one word left (macOS Option+Left).
func (b *TextBuffer) MoveWordLeft() {
	b.SelectAll = false
	for b.Caret > 0 && !isWordRune(b.Runes[b.Caret-1]) {
		b.Caret--
	}
	for b.Caret > 0 && isWordRune(b.Runes[b.Caret-1]) {
		b.Caret--
	}
}

// MoveWordRight moves the caret one word right (macOS Option+Right).
func (b *TextBuffer) MoveWordRight() {
	b.SelectAll = false
	n := len(b.Runes)
	for b.Caret < n && !isWordRune(b.Runes[b.Caret]) {
		b.Caret++
	}
	for b.Caret < n && isWordRune(b.Runes[b.Caret]) {
		b.Caret++
	}
}

// DeleteWordLeft deletes the word before the caret (macOS Option+Backspace / Ctrl+W).
func (b *TextBuffer) DeleteWordLeft() {
	if b.SelectAll {
		b.Clear()
		return
	}
	end := b.Caret
	if end <= 0 {
		return
	}
	b.MoveWordLeft()
	start := b.Caret
	copy(b.Runes[start:], b.Runes[end:])
	b.Runes = b.Runes[:len(b.Runes)-(end-start)]
}

// DeleteWordRight deletes the word after the caret (macOS Option+Delete).
func (b *TextBuffer) DeleteWordRight() {
	if b.SelectAll {
		b.Clear()
		return
	}
	start := b.Caret
	if start >= len(b.Runes) {
		return
	}
	b.MoveWordRight()
	end := b.Caret
	b.Caret = start
	copy(b.Runes[start:], b.Runes[end:])
	b.Runes = b.Runes[:len(b.Runes)-(end-start)]
}

// DeleteToStart deletes from the caret back to the beginning of the buffer (macOS Cmd+Backspace / Ctrl+U).
func (b *TextBuffer) DeleteToStart() {
	if b.SelectAll {
		b.Clear()
		return
	}
	if b.Caret <= 0 {
		return
	}
	copy(b.Runes, b.Runes[b.Caret:])
	b.Runes = b.Runes[:len(b.Runes)-b.Caret]
	b.Caret = 0
}

// DeleteToEnd deletes from the caret to the end of the buffer (Ctrl+K / Cmd+Delete).
func (b *TextBuffer) DeleteToEnd() {
	if b.SelectAll {
		b.Clear()
		return
	}
	if b.Caret < 0 || b.Caret >= len(b.Runes) {
		return
	}
	b.Runes = b.Runes[:b.Caret]
}

// ApplyKey applies a navigation, deletion, select-all, copy, or paste shortcut to the buffer.
// Returns (handled, copyText) where copyText is non-empty when the caller should write to the OS clipboard.
func (b *TextBuffer) ApplyKey(ev KeyEvent, clipboard string) (handled bool, copyText string) {
	switch ev.Code {
	case KeyLeft:
		switch {
		case ev.Cmd:
			b.MoveHome()
		case ev.Alt || ev.Ctrl:
			b.MoveWordLeft()
		default:
			b.MoveLeft()
		}
		return true, ""
	case KeyRight:
		switch {
		case ev.Cmd:
			b.MoveEnd()
		case ev.Alt || ev.Ctrl:
			b.MoveWordRight()
		default:
			b.MoveRight()
		}
		return true, ""
	case KeyUp, KeyHome, KeyLineStart:
		b.MoveHome()
		return true, ""
	case KeyDown, KeyEnd, KeyLineEnd:
		b.MoveEnd()
		return true, ""
	case KeyBackspace:
		switch {
		case ev.Cmd:
			b.DeleteToStart()
		case ev.Alt || ev.Ctrl:
			b.DeleteWordLeft()
		default:
			b.Backspace()
		}
		return true, ""
	case KeyDelete:
		switch {
		case ev.Cmd:
			b.DeleteToEnd()
		case ev.Alt || ev.Ctrl:
			b.DeleteWordRight()
		default:
			b.DeleteForward()
		}
		return true, ""
	case KeyPaste:
		b.Paste(clipboard)
		return true, ""
	case KeyCopy:
		if len(b.Runes) > 0 {
			return true, b.String()
		}
		return true, ""
	case KeySelectAll:
		if len(b.Runes) > 0 {
			b.SelectAll = true
			b.Caret = len(b.Runes)
		}
		return true, ""
	case KeyClearLine:
		b.DeleteToStart()
		return true, ""
	case KeyKillEnd:
		b.DeleteToEnd()
		return true, ""
	case KeyDelWord:
		b.DeleteWordLeft()
		return true, ""
	default:
		return false, ""
	}
}
