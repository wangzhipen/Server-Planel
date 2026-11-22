//go:build windows

package edge

// Server Panel patch: calling DevTools protocol methods on a view (the AI
// browser drives a page with them: screenshots, real input, device
// emulation). The result arrives on the UI thread as the method's JSON.

import (
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

type _ICoreWebView2CallDevToolsProtocolMethodCompletedHandlerVtbl struct {
	_IUnknownVtbl
	Invoke ComProc
}

type iCoreWebView2CallDevToolsProtocolMethodCompletedHandler struct {
	vtbl *_ICoreWebView2CallDevToolsProtocolMethodCompletedHandlerVtbl
	done func(errorCode uintptr, result string)
}

// Handlers live here until their result comes, so the collector leaves them alone.
var (
	devToolsMu      sync.Mutex
	devToolsPending = map[*iCoreWebView2CallDevToolsProtocolMethodCompletedHandler]struct{}{}
)

func devToolsQueryInterface(this *iCoreWebView2CallDevToolsProtocolMethodCompletedHandler, refiid, object uintptr) uintptr {
	return 0
}

func devToolsAddRef(this *iCoreWebView2CallDevToolsProtocolMethodCompletedHandler) uintptr {
	return 1
}

func devToolsRelease(this *iCoreWebView2CallDevToolsProtocolMethodCompletedHandler) uintptr {
	return 1
}

func devToolsInvoke(this *iCoreWebView2CallDevToolsProtocolMethodCompletedHandler, errorCode uintptr, result *uint16) uintptr {
	devToolsMu.Lock()
	delete(devToolsPending, this)
	devToolsMu.Unlock()
	text := ""
	if result != nil {
		text = windows.UTF16PtrToString(result)
	}
	if this.done != nil {
		this.done(errorCode, text)
	}
	return 0
}

var devToolsHandlerFn = _ICoreWebView2CallDevToolsProtocolMethodCompletedHandlerVtbl{
	_IUnknownVtbl{
		NewComProc(devToolsQueryInterface),
		NewComProc(devToolsAddRef),
		NewComProc(devToolsRelease),
	},
	NewComProc(devToolsInvoke),
}

// CallDevToolsProtocolMethod runs one DevTools protocol method with its
// parameters as JSON; done gets the error code and the result's JSON on the
// UI thread. Call it on the UI thread.
func (e *Chromium) CallDevToolsProtocolMethod(method, params string, done func(errorCode uintptr, result string)) error {
	if e.webview == nil || e.shuttingDown {
		return windows.ERROR_INVALID_HANDLE
	}
	u16method, err := windows.UTF16PtrFromString(method)
	if err != nil {
		return err
	}
	if params == "" {
		params = "{}"
	}
	u16params, err := windows.UTF16PtrFromString(params)
	if err != nil {
		return err
	}
	handler := &iCoreWebView2CallDevToolsProtocolMethodCompletedHandler{vtbl: &devToolsHandlerFn, done: done}
	devToolsMu.Lock()
	devToolsPending[handler] = struct{}{}
	devToolsMu.Unlock()
	hr, _, _ := e.webview.vtbl.CallDevToolsProtocolMethod.Call(
		uintptr(unsafe.Pointer(e.webview)),
		uintptr(unsafe.Pointer(u16method)),
		uintptr(unsafe.Pointer(u16params)),
		uintptr(unsafe.Pointer(handler)),
	)
	if windows.Handle(hr) != windows.S_OK {
		devToolsMu.Lock()
		delete(devToolsPending, handler)
		devToolsMu.Unlock()
		return windows.Errno(hr)
	}
	return nil
}

// ExecuteScriptWithResult runs a script and gives its result as JSON to
// done on the UI thread. Call it on the UI thread.
func (e *Chromium) ExecuteScriptWithResult(script string, done func(errorCode uintptr, result string)) error {
	if e.webview == nil || e.shuttingDown {
		return windows.ERROR_INVALID_HANDLE
	}
	handler := newICoreWebView2ExecuteScriptCompletedHandler(&scriptResult{done: done})
	scriptMu.Lock()
	scriptPending[handler] = struct{}{}
	scriptMu.Unlock()
	if err := e.webview.ExecuteScript(script, handler); err != nil {
		scriptMu.Lock()
		delete(scriptPending, handler)
		scriptMu.Unlock()
		return err
	}
	return nil
}

var (
	scriptMu      sync.Mutex
	scriptPending = map[*iCoreWebView2ExecuteScriptCompletedHandler]struct{}{}
)

type scriptResult struct {
	done func(errorCode uintptr, result string)
}

func (s *scriptResult) QueryInterface(_, _ uintptr) uintptr { return 0 }
func (s *scriptResult) AddRef() uintptr                     { return 1 }
func (s *scriptResult) Release() uintptr                    { return 1 }

func (s *scriptResult) ExecuteScriptCompleted(errorCode uintptr, executedScript *uint16) uintptr {
	scriptMu.Lock()
	for handler := range scriptPending {
		if handler.impl == s {
			delete(scriptPending, handler)
			break
		}
	}
	scriptMu.Unlock()
	text := ""
	if executedScript != nil {
		text = windows.UTF16PtrToString(executedScript)
	}
	if s.done != nil {
		s.done(errorCode, text)
	}
	return 0
}

// Webview2 is the view's core object, for calls this package does not wrap.
func (e *Chromium) Webview2() *ICoreWebView2 { return e.webview }
