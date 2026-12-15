package ui

import "strings"

type scrollState struct {
	ScrollY  float32
	ContentH float32
}

func (c *Context) getScrollState(id string) *scrollState {
	if c.scrollCache == nil {
		c.scrollCache = make(map[string]*scrollState)
	}
	st, ok := c.scrollCache[id]
	if !ok {
		st = &scrollState{}
		c.scrollCache[id] = st
	}
	return st
}

// ResetScroll resets cached scroll offsets for every ScrollBox whose ID starts with prefix
// (or all ScrollBoxes when prefix is empty).
func (c *Context) ResetScroll(prefix string) {
	if c == nil || len(c.scrollCache) == 0 {
		return
	}
	for id, st := range c.scrollCache {
		if prefix == "" || strings.HasPrefix(id, prefix) {
			st.ScrollY = 0
		}
	}
}

// ScrollBox renders an auto-measured vertical scrollable container inside viewport.
// Callers never maintain manual scrollY fields or hardcoded contentH constants: the exact
// height consumed by build(col) is measured every frame, cached by id, and used immediately
// for clamping and scrollbar thumb rendering.
func (c *Context) ScrollBox(id string, viewport Rect, gap float32, build func(col *VBox)) {
	st := c.getScrollState(id)

	// On the first frame before ContentH has been measured, reserve the scrollbar gutter
	// proactively so right-aligned controls/values never overlap the scrollbar on frame 1.
	prevH := st.ContentH
	if prevH <= 0 {
		prevH = viewport.H + 1
	}
	innerW, contentY := c.BeginScrollPane(viewport, &st.ScrollY, prevH)

	// Give the inner VBox generous vertical room + subtle inner top/bottom padding; scissor clips to viewport.
	colRect := R(viewport.X, contentY, innerW, 100000)
	col := c.VBox(colRect, gap)
	col.Space(4)
	if build != nil {
		build(&col)
	}

	// Capture exact content height (+ bottom breathing pad) and render scrollbar immediately.
	exactH := col.UsedHeight() + c.S(6)
	st.ContentH = exactH
	if maxScroll := exactH - viewport.H; maxScroll <= 0 {
		st.ScrollY = 0
	} else if st.ScrollY > maxScroll {
		st.ScrollY = maxScroll
	}
	c.EndScrollPane("scroll_"+id, viewport, &st.ScrollY, exactH)
}
