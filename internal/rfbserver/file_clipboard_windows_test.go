//go:build windows

package rfbserver

import (
	"os"
	"os/exec"
	"reflect"
	"runtime"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

// A separate child process/window station owns this clipboard. The user's
// real clipboard is never opened or replaced by this native API test.
func TestNativeClipboardInIsolatedWindowStation(t *testing.T) {
	if os.Getenv("RFB_NATIVE_CLIPBOARD_TEST") != "1" {
		t.Skip("set RFB_NATIVE_CLIPBOARD_TEST=1")
	}
	if os.Getenv("RFB_CLIPBOARD_CHILD") != "1" {
		child := exec.Command(os.Args[0], "-test.run=^TestNativeClipboardInIsolatedWindowStation$", "-test.v")
		child.Env = append(os.Environ(), "RFB_CLIPBOARD_CHILD=1")
		output, err := child.CombinedOutput()
		if err != nil {
			t.Fatalf("native isolated clipboard: %v\n%s", err, output)
		}
		t.Log("native CF_HDROP and Unicode round trips passed in isolated station")
		return
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	getStation := user32.NewProc("GetProcessWindowStation")
	setStation := user32.NewProc("SetProcessWindowStation")
	closeStation := user32.NewProc("CloseWindowStation")
	original, _, _ := getStation.Call()
	station, _, err := user32.NewProc("CreateWindowStationW").Call(0, 0, 0x000f037f, 0)
	if station == 0 {
		t.Fatal("CreateWindowStation", err)
	}
	defer closeStation.Call(station)
	if ok, _, err := setStation.Call(station); ok == 0 {
		t.Fatal("SetProcessWindowStation", err)
	}
	defer setStation.Call(original)
	oldDesktop, _, _ := user32.NewProc("GetThreadDesktop").Call(uintptr(windows.GetCurrentThreadId()))
	name := windows.StringToUTF16Ptr("Default")
	desktop, _, err := user32.NewProc("CreateDesktopW").Call(uintptr(unsafe.Pointer(name)), 0, 0, 0, desktopAllRight, 0)
	if desktop == 0 {
		t.Fatal("CreateDesktop", err)
	}
	defer procCloseDesktop.Call(desktop)
	if ok, _, err := procSetThreadDesktop.Call(desktop); ok == 0 {
		t.Fatal("SetThreadDesktop", err)
	}
	defer procSetThreadDesktop.Call(oldDesktop)
	board := &gdiScreen{}
	want := []string{`D:\clipboard-native-test\文件 123.txt`, `D:\clipboard-native-test\second.bin`}
	if err := board.SetFilesClipboard(want); err != nil {
		t.Fatal(err)
	}
	got, err := board.FilesClipboard()
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("CF_HDROP mismatch %v", err)
	}
	text := "输入 123 Unicode ✓"
	board.SetClipboard(text)
	actual, _, ok := board.Clipboard()
	if !ok || actual != text {
		t.Fatal("Unicode clipboard round trip failed")
	}
}
