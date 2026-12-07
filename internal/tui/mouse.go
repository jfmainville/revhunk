package tui

import (
	"time"

	tea "charm.land/bubbletea/v2"
)

type wheelFilter struct {
	last       tea.MouseWheelMsg
	renderedAt time.Time
	seen       bool
}

func (f *wheelFilter) filter(_ tea.Model, msg tea.Msg) tea.Msg {
	wheel, ok := msg.(tea.MouseWheelMsg)
	if !ok || (wheel.Button != tea.MouseWheelUp && wheel.Button != tea.MouseWheelDown) {
		return msg
	}
	if f.seen && wheel == f.last && !f.renderedAt.IsZero() && now().Sub(f.renderedAt) < time.Second/60 {
		return nil
	}
	f.last, f.seen = wheel, true
	return msg
}

type responsiveMouseModel struct {
	tea.Model
	filter *wheelFilter
}

func (m responsiveMouseModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	m.Model, cmd = m.Model.Update(msg)
	return m, cmd
}

func (m responsiveMouseModel) View() tea.View {
	view := m.Model.View()
	m.filter.renderedAt = now()
	return view
}

func WithResponsiveMouse(model tea.Model) (tea.Model, tea.ProgramOption) {
	filter := &wheelFilter{}
	return responsiveMouseModel{Model: model, filter: filter}, tea.WithFilter(filter.filter)
}
