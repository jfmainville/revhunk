package tui

import (
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

func TestWheelFilterDropsBacklogAndAllowsImmediateChanges(t *testing.T) {
	clock, previous := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC), now
	now = func() time.Time { return clock }
	defer func() { now = previous }()

	filter := &wheelFilter{}
	down := tea.MouseWheelMsg{X: 60, Y: 10, Button: tea.MouseWheelDown}
	up := tea.MouseWheelMsg{X: 60, Y: 10, Button: tea.MouseWheelUp}
	if got := filter.filter(nil, down); got != down {
		t.Fatalf("the first wheel event should pass through, got %v", got)
	}
	clock = clock.Add(100 * time.Millisecond)
	filter.renderedAt = clock
	for range 100 {
		if got := filter.filter(nil, down); got != nil {
			t.Fatalf("queued wheel event should be dropped after a slow render, got %v", got)
		}
	}
	if got := filter.filter(nil, up); got != up {
		t.Fatalf("reversing direction should take effect immediately, got %v", got)
	}
	moved := tea.MouseWheelMsg{X: 5, Y: 10, Button: tea.MouseWheelUp}
	if got := filter.filter(nil, moved); got != moved {
		t.Fatalf("scrolling a different pane should take effect immediately, got %v", got)
	}
	clock = clock.Add(time.Second / 60)
	if got := filter.filter(nil, moved); got != moved {
		t.Fatalf("sustained scrolling should resume on the next frame, got %v", got)
	}
	key := tea.KeyPressMsg{Code: 'j', Text: "j"}
	if got := filter.filter(nil, key); got != key {
		t.Fatalf("non-wheel input should not be filtered, got %v", got)
	}
}

func TestResponsiveMouseModelTracksRedrawsAndForwardsUpdates(t *testing.T) {
	clock, previous := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC), now
	now = func() time.Time { return clock }
	defer func() { now = previous }()

	wrapped, _ := WithResponsiveMouse(longModel(t))
	m := wrapped.(responsiveMouseModel)
	m.View()
	if !m.filter.renderedAt.Equal(clock) {
		t.Fatalf("render time = %v", m.filter.renderedAt)
	}
	down := tea.MouseWheelMsg{X: 60, Y: 10, Button: tea.MouseWheelDown}
	updated, cmd := m.Update(down)
	m = updated.(responsiveMouseModel)
	if cmd != nil || m.Model.(Model).offset != 3 {
		t.Fatalf("wheel update was not forwarded, offset=%d", m.Model.(Model).offset)
	}
	clock = clock.Add(100 * time.Millisecond)
	m.View()
	if got := m.filter.filter(m, down); got != down {
		t.Fatalf("the first wheel event should be accepted, got %v", got)
	}
	for range 100 {
		if msg := m.filter.filter(m, down); msg != nil {
			updated, _ = m.Update(msg)
			m = updated.(responsiveMouseModel)
		}
	}
	up := tea.MouseWheelMsg{X: 60, Y: 10, Button: tea.MouseWheelUp}
	updated, cmd = m.Update(m.filter.filter(m, up))
	m = updated.(responsiveMouseModel)
	if cmd != nil || m.Model.(Model).offset != 0 {
		t.Fatalf("reversal should take effect immediately, offset=%d", m.Model.(Model).offset)
	}
}
