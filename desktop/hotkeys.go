//go:build windows

package main

import "strings"

const (
	hotkeyShowID    = 1
	hotkeyPaletteID = 2
	hotkeyDropID    = 3
	hotkeyAIID      = 4

	defaultShowHotkey    = "Ctrl+Alt+P"
	defaultPaletteHotkey = "Ctrl+Alt+K"
	defaultDropHotkey    = "Ctrl+F12"
	defaultAIHotkey      = "Ctrl+Alt+I"

	modShift = 0x0004
	modWin   = 0x0008
)

var procUnregisterHotKey = user32.NewProc("UnregisterHotKey")

// parseHotkey reads "Ctrl+Alt+K". Everyday keys need two modifiers so a shortcut
// can't take Ctrl+C from every other program; function keys need one.
func parseHotkey(text string) (mods, key uintptr, ok bool) {
	parts := strings.Split(text, "+")
	count := 0
	for _, part := range parts[:len(parts)-1] {
		var mod uintptr
		switch part {
		case "Ctrl":
			mod = modControl
		case "Alt":
			mod = modAlt
		case "Shift":
			mod = modShift
		case "Win":
			mod = modWin
		default:
			return 0, 0, false
		}
		if mods&mod != 0 {
			return 0, 0, false
		}
		mods |= mod
		count++
	}
	name := parts[len(parts)-1]
	needed := 2
	switch {
	case len(name) == 1 && (name[0] >= 'A' && name[0] <= 'Z' || name[0] >= '0' && name[0] <= '9'):
		key = uintptr(name[0])
	case name == "Space":
		key = 0x20
	case len(name) >= 2 && name[0] == 'F':
		number := 0
		for _, digit := range name[1:] {
			if digit < '0' || digit > '9' {
				return 0, 0, false
			}
			number = number*10 + int(digit-'0')
		}
		if number < 1 || number > 24 {
			return 0, 0, false
		}
		key = uintptr(0x70 + number - 1)
		needed = 1
	default:
		return 0, 0, false
	}
	if count < needed {
		return 0, 0, false
	}
	return mods, key, true
}

// workingShowHotkey is the show-or-hide shortcut when it is on and no other
// program holds it, else "" (so no text promises a key that does nothing).
func (a *App) workingShowHotkey() string {
	if !a.config.Hotkey {
		return ""
	}
	for _, failed := range a.hotkeyFailed {
		if failed == a.config.HotkeyShow {
			return ""
		}
	}
	return a.config.HotkeyShow
}

// applyHotkeys registers the shortcuts again. One another program already holds
// stays unavailable, and the settings say which, so another can be picked.
func (a *App) applyHotkeys() {
	a.unregisterHotkeys()
	a.hotkeyFailed = []string{}
	if !a.config.Hotkey {
		return
	}
	for _, entry := range []struct {
		id   uintptr
		text string
	}{{hotkeyShowID, a.config.HotkeyShow}, {hotkeyPaletteID, a.config.HotkeyPalette}, {hotkeyDropID, a.config.HotkeyDrop}, {hotkeyAIID, a.config.HotkeyAI}} {
		mods, key, ok := parseHotkey(entry.text)
		if !ok {
			continue
		}
		if done, _, err := procRegisterHotKey.Call(a.agent, entry.id, mods|modNoRepeat, key); done == 0 {
			logf("hotkey %s unavailable: %v", entry.text, err)
			a.hotkeyFailed = append(a.hotkeyFailed, entry.text)
		}
	}
}

func (a *App) unregisterHotkeys() {
	procUnregisterHotKey.Call(a.agent, hotkeyShowID)
	procUnregisterHotKey.Call(a.agent, hotkeyPaletteID)
	procUnregisterHotKey.Call(a.agent, hotkeyDropID)
	procUnregisterHotKey.Call(a.agent, hotkeyAIID)
}

// setHotkey keeps a valid shortcut that none of the others already use.
func (a *App) setHotkey(target *string, value any, others ...string) {
	text, _ := value.(string)
	_, _, ok := parseHotkey(text)
	for _, other := range others {
		ok = ok && text != other
	}
	if !ok {
		logf("hotkey %q refused", text)
		return
	}
	*target = text
	a.applyHotkeys()
}

// paletteReturn is where a search opened from another program goes back to when
// it ends without a choice.
type paletteReturn struct {
	window         uintptr
	hide, minimize bool
}

// quickPalette opens the search from anywhere. Pressed again over the client it
// closes, the same as Ctrl+K.
func (a *App) quickPalette() {
	if a.locked {
		return
	}
	main := a.primary()
	if main == nil || !main.ready {
		a.showMain()
		return
	}
	foreground, _, _ := procGetForegroundWindow.Call()
	if foreground == main.hwnd {
		main.emit(map[string]any{"t": "palette", "toggle": true})
		return
	}
	a.paletteBack = &paletteReturn{window: foreground, hide: !isVisible(main.hwnd), minimize: isIconic(main.hwnd)}
	a.showMain()
	main.emit(map[string]any{"t": "palette", "toggle": false})
}

// dropTerminal slides the drop-down terminal in from the top of the client,
// from anywhere. Pressed again over the client it slides away.
func (a *App) dropTerminal() {
	if a.locked {
		return
	}
	main := a.primary()
	if main == nil || !main.ready {
		a.showMain()
		return
	}
	foreground, _, _ := procGetForegroundWindow.Call()
	if foreground == main.hwnd {
		main.emit(map[string]any{"t": "dropTerminal", "toggle": true})
		return
	}
	a.showMain()
	main.emit(map[string]any{"t": "dropTerminal", "toggle": false})
}

func (a *App) paletteClosed(chosen bool) {
	back := a.paletteBack
	a.paletteBack = nil
	main := a.primary()
	if back == nil || chosen || main == nil {
		return
	}
	switch {
	case back.hide:
		main.hide()
	case back.minimize:
		procShowWindow.Call(main.hwnd, swMinimize)
	}
	if back.window != 0 {
		procSetForegroundWindow.Call(back.window)
	}
}
