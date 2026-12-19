//go:build windows

package rfbserver

import (
	"sort"
	"syscall"
	"unsafe"
)

var (
	procEnumDisplayMonitors = user32.NewProc("EnumDisplayMonitors")
	procGetMonitorInfoW     = user32.NewProc("GetMonitorInfoW")
)

const monitorInfoPrimary = 0x1

type winRect struct {
	Left, Top, Right, Bottom int32
}

type winMonitorInfo struct {
	Size    uint32
	Monitor winRect
	Work    winRect
	Flags   uint32
}

// enumMonitors returns active display monitors sorted stably with the primary
// monitor first, then left-to-right and top-to-bottom.
func enumMonitors() []DisplayInfo {
	if procEnumDisplayMonitors.Find() != nil || procGetMonitorInfoW.Find() != nil {
		return nil
	}
	var out []DisplayInfo
	cb := syscall.NewCallback(func(hMonitor, hdc uintptr, rectPtr uintptr, lparam uintptr) uintptr {
		info := winMonitorInfo{Size: uint32(unsafe.Sizeof(winMonitorInfo{}))}
		if ok, _, _ := procGetMonitorInfoW.Call(hMonitor, uintptr(unsafe.Pointer(&info))); ok != 0 {
			w := int(info.Monitor.Right - info.Monitor.Left)
			h := int(info.Monitor.Bottom - info.Monitor.Top)
			if w > 0 && h > 0 {
				out = append(out, DisplayInfo{
					X:       int(info.Monitor.Left),
					Y:       int(info.Monitor.Top),
					Width:   w,
					Height:  h,
					Primary: info.Flags&monitorInfoPrimary != 0,
				})
			}
		}
		return 1
	})
	_, _, _ = procEnumDisplayMonitors.Call(0, 0, cb, 0)
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Primary != out[j].Primary {
			return out[i].Primary
		}
		if out[i].X != out[j].X {
			return out[i].X < out[j].X
		}
		return out[i].Y < out[j].Y
	})
	for i := range out {
		out[i].Index = i
	}
	return out
}

func (s *gdiScreen) Displays() []DisplayInfo {
	return enumMonitors()
}

func (s *gdiScreen) ActiveDisplay() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.activeDisplay
}

func (s *gdiScreen) SelectDisplay(index int) int {
	displays := enumMonitors()
	s.mu.Lock()
	defer s.mu.Unlock()
	if index < 0 || index >= len(displays) {
		index = -1
	}
	if s.activeDisplay != index {
		s.activeDisplay = index
		s.closeDXGI()
		s.dxgiLast = nil
	}
	return s.activeDisplay
}
