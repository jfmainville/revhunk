package tui

import (
	"strings"
	"testing"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"

	"github.com/jfmainville/revhunk/internal/review"
)

func TestConfigNameIsKebabCase(t *testing.T) {
	for field, want := range map[string]string{"OpenURL": "open-url", "EditPR": "edit-pr", "ChangeBase": "change-base", "NextFocus": "next-focus", "InnerChange": "inner-change"} {
		if got := configName(field); got != want {
			t.Errorf("configName(%q) = %q, want %q", field, got, want)
		}
	}
}

func TestOverrideReplacesKeysAndDisablesOnEmptyList(t *testing.T) {
	k := defaultKeys("space")
	if err := k.override(map[string][]string{"next-focus": {"ctrl+right"}, "quit": {}}); err != nil {
		t.Fatalf("override() error = %v", err)
	}
	if !is("ctrl+right", k.NextFocus) || is("tab", k.NextFocus) {
		t.Fatal("override should replace the default keys")
	}
	if is("q", k.Quit) || k.Quit.Enabled() {
		t.Fatal("an empty list should disable the binding")
	}
}

func TestOverrideSupportsLegacyTabAndAgentKeys(t *testing.T) {
	k := defaultKeys("space")
	if !is("P", k.PromptAnyAgent) || !is("p", k.AgentPrompt) {
		t.Fatalf("prompt bindings = global %v, selected %v", k.PromptAnyAgent.Keys(), k.AgentPrompt.Keys())
	}
	if err := k.override(map[string][]string{
		"sessions-tab":  {"A1"},
		"agent-tab":     {"R"},
		"pulls-tab":     {"P1"},
		"session-input": {"I"},
	}); err != nil {
		t.Fatalf("override() error = %v", err)
	}
	if !is("A1", k.AgentsTab) || !is("R", k.ReviewTab) || !is("P1", k.PullRequestTab) || !is("I", k.AgentPrompt) {
		t.Fatalf("legacy aliases not applied: agents=%v review=%v pulls=%v prompt=%v", k.AgentsTab.Keys(), k.ReviewTab.Keys(), k.PullRequestTab.Keys(), k.AgentPrompt.Keys())
	}
	if err := k.override(map[string][]string{"session-tree": {"T"}}); err == nil {
		t.Fatal("removed session binding should no longer be accepted")
	}
}

func TestOverrideReachesOperatorKeys(t *testing.T) {
	k := defaultKeys("space")
	if err := k.override(map[string][]string{"ops.inner-change": {"c p"}}); err != nil {
		t.Fatalf("override() error = %v", err)
	}
	if !is("c p", k.Ops.InnerChange) || is("c i w", k.Ops.InnerChange) {
		t.Fatal("override should reach operator bindings")
	}
}

func TestOverrideRejectsUnknownBinding(t *testing.T) {
	k := defaultKeys("space")
	if err := k.override(map[string][]string{"nope": {"x"}}); err == nil || !strings.Contains(err.Error(), "nope") {
		t.Fatalf("override() error = %v, want unknown binding nope", err)
	}
}

func TestWithKeysAppliesOverridesToModel(t *testing.T) {
	m, err := New(nil, ".", "main").WithKeys(map[string][]string{"quit": {"x"}})
	if err != nil || !is("x", m.keys.Quit) || is("q", m.keys.Quit) {
		t.Fatalf("WithKeys() = %v, quit keys %v", err, m.keys.Quit.Keys())
	}
	if _, err := New(nil, ".", "main").WithKeys(map[string][]string{"nope": {"x"}}); err == nil {
		t.Fatal("WithKeys() should reject an unknown binding")
	}
}

func TestIsMatchesOnlyEnabledBindings(t *testing.T) {
	b := bind("j", "down")
	if !is("j", b) || !is("down", b) || is("k", b) {
		t.Fatal("is should match exactly the bound keys")
	}
	b.SetEnabled(false)
	if is("j", b) {
		t.Fatal("disabled bindings should not match")
	}
}

func TestPrefixAndRest(t *testing.T) {
	k := defaultKeys("space")
	for _, p := range []string{"g", "d", "D", "]", "["} {
		if !k.isPrefix(p) {
			t.Errorf("%q should start a sequence", p)
		}
	}
	for _, p := range []string{"j", "c", "gg", ""} {
		if k.isPrefix(p) {
			t.Errorf("%q should not start a sequence", p)
		}
	}
	if again, ok := rest(k.DeleteAll, "D"); !ok || again != "D" {
		t.Fatalf("rest = %q %v", again, ok)
	}
	if _, ok := rest(k.DeleteAll, "d"); ok {
		t.Fatal("d does not start DD")
	}
	off := bind("x y")
	off.SetEnabled(false)
	if _, ok := rest(off, "x"); ok {
		t.Fatal("disabled sequences should not count as prefixes")
	}
}

func TestHelpListsOneCommandPerLineAndOmitsVimNavigation(t *testing.T) {
	k := defaultKeys("space")
	documented := map[string]bool{}
	for _, section := range k.helpSections() {
		for _, item := range section.hints {
			if len(item.keys) > 1 {
				t.Errorf("help row %q combines multiple commands", item.desc)
			}
			for _, binding := range item.keys {
				for _, seq := range binding.Keys() {
					documented[seq] = true
				}
			}
		}
	}
	for _, binding := range []key.Binding{k.WindowLeft, k.WindowDown, k.WindowUp, k.WindowRight, k.Down, k.Up, k.Top, k.Bottom, k.HalfDown, k.HalfUp, k.PageDown, k.PageUp, k.NextFile, k.PrevFile, k.NextChange, k.PrevChange, k.NextMatch, k.PrevMatch, k.CharLeft, k.CharRight, k.WordNext, k.WordPrev, k.BigWordNext, k.BigWordPrev, k.LineStart, k.FirstNonBlank, k.LineEnd} {
		if documented[strings.Join(binding.Keys(), ",")] {
			t.Errorf("standard navigation binding %q should be omitted from help", binding.Keys())
		}
	}
}

func TestHintText(t *testing.T) {
	k := defaultKeys("space")
	pair := hint{keys: []key.Binding{k.Down, k.Up}}
	if got := pair.text(false); got != "j k" {
		t.Fatalf("short = %q", got)
	}
	if got := pair.text(true); got != "j ↓ k ↑" {
		t.Fatalf("all = %q", got)
	}
	for b, want := range map[*key.Binding]string{&k.Top: "gg", &k.Save: "C-s", &k.Open: "⏎", &k.PrevFocus: "S-tab", &k.PageDown: "pgdn"} {
		if got := label(*b); got != want {
			t.Errorf("label = %q, want %q", got, want)
		}
	}
	if got := (hint{label: "click"}).text(true); got != "click" {
		t.Fatalf("explicit label = %q", got)
	}
	if got := (hint{keys: []key.Binding{bind()}}).text(false); got != "" {
		t.Fatalf("unbound = %q", got)
	}
}

func TestEveryBindingIsDocumented(t *testing.T) {
	k := defaultKeys("space")
	documented := map[string]bool{}
	for _, sec := range k.helpSections() {
		for _, h := range sec.hints {
			for _, b := range h.keys {
				documented[strings.Join(b.Keys(), ",")] = true
			}
		}
	}
	for _, list := range [][]hint{k.listHints(), k.mainHints(), k.rangeHints(), k.editorHints("insert")} {
		for _, h := range list {
			for _, b := range h.keys {
				documented[strings.Join(b.Keys(), ",")] = true
			}
		}
	}
	hidden := map[string]bool{
		"ctrl+c": true, "esc,?,q": true, "shift+tab": true, "backspace": true,
		"N": true, "ctrl+t": true, "ctrl+n": true, "d": true, "ctrl+x": true,
		"ctrl+w h": true, "ctrl+w j": true, "ctrl+w k": true, "ctrl+w l": true,
		"j,down": true, "k,up": true, "g g": true, "G": true, "ctrl+d": true, "ctrl+u": true, "pgdown": true, "pgup,b": true,
		"f,] f": true, "F,[ f": true, "h,}": true, "H,{": true, "n,ctrl+n": true, "N,ctrl+p": true,
		"h,left": true, "l,right": true, "w": true, "b": true, "e": true, "W": true, "B": true, "0": true, "^": true, "$": true,
		"j": true, "i": true, "a": true, "I": true, "A": true, "o": true, "O": true, "v": true, "V": true, "X": true, "p": true, "P": true,
		"c i w": true, "c w": true, "d i w": true, "d w": true, "c $": true, "d $": true, "c 0,c ^": true, "d 0,d ^": true, "c e": true, "d e": true, "c c": true, "y y": true, "u": true, "ctrl+r": true,
	}
	for _, b := range k.all() {
		if keys := strings.Join(b.Keys(), ","); !documented[keys] && !hidden[keys] {
			t.Errorf("binding %q is missing from the help or hints", keys)
		}
	}
}

func TestReboundKeysDriveBehaviorAndLabels(t *testing.T) {
	m, st := loaded(t)
	m.keys.Down = bind("J")
	m.keys.Help = bind("H1")
	m.keys.DeleteAll = bind("z z")
	m, _ = press(t, m, "l")

	if m, _ = press(t, m, "j"); m.cursor != 0 {
		t.Fatal("the old key should do nothing once rebound")
	}
	if m, _ = press(t, m, "J"); m.cursor != 1 {
		t.Fatalf("the new key should move, cursor=%d", m.cursor)
	}
	out := screen(m)
	if !strings.Contains(out, "H1 help") {
		t.Fatalf("labels should follow the binding:\n%s", out)
	}

	st.comments = []review.Comment{{ID: "a", Path: "README.md", Body: "x"}}
	m.comments = st.comments
	m, _ = press(t, m, "z")
	if !strings.Contains(m.warning, "press z again") {
		t.Fatalf("warning = %q", m.warning)
	}
	m, cmd := press(t, m, "z")
	if m = run(t, m, cmd); len(st.comments) != 0 {
		t.Fatal("the rebound sequence should delete every comment")
	}
	if m, _ = press(t, m, "D", "D"); m.prefix != "" || m.notice != "" {
		t.Fatal("the old sequence should no longer start a prefix")
	}

	m.keys.Newline = bind("ctrl+j")
	m, _ = press(t, m, "J", "c")
	if !m.editing {
		t.Fatal("editor should open")
	}
	m = typeText(t, m, "a")
	m, _ = press(t, m, "enter")
	if m.editor.area.Value() != "a" {
		t.Fatalf("enter should no longer insert a newline: %q", m.editor.area.Value())
	}
	m = update(t, m, tea.KeyPressMsg{Code: 'j', Mod: tea.ModCtrl})
	if m.editor.area.Value() != "a\n" {
		t.Fatalf("the rebound newline key should insert one: %q", m.editor.area.Value())
	}
}

func TestExplorerLabelShowsTheLeader(t *testing.T) {
	if got := label(defaultKeys("space").Explorer); got != "SPC e" {
		t.Fatalf("label = %q", got)
	}
	if got := label(defaultKeys(",").Explorer); got != ",e" {
		t.Fatalf("label = %q", got)
	}
}
