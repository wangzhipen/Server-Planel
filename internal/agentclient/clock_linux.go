package agentclient

import "syscall"

// staUnsync is the kernel's STA_UNSYNC: nothing has set the clock right for
// a while. Time services clear it and the kernel sets it again when they stop.
const staUnsync = 0x40

// clockSynced asks the kernel (Modes 0 only reads); nil when it will not say.
func clockSynced() *bool {
	var state syscall.Timex
	if _, err := syscall.Adjtimex(&state); err != nil {
		return nil
	}
	synced := state.Status&staUnsync == 0
	return &synced
}
