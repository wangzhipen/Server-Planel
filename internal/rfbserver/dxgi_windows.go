//go:build windows

package rfbserver

import (
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	d3d11DLL = windows.NewLazySystemDLL("d3d11.dll")
	dxgiDLL  = windows.NewLazySystemDLL("dxgi.dll")

	procD3D11CreateDevice  = d3d11DLL.NewProc("D3D11CreateDevice")
	procCreateDXGIFactory1 = dxgiDLL.NewProc("CreateDXGIFactory1")
)

const (
	d3dDriverTypeUnknown   = 0
	d3d11SDKVersion        = 7
	d3d11UsageStaging      = 3
	d3d11CPUAccessRead     = 0x20000
	d3d11MapRead           = 1
	dxgiFormatB8G8R8A8UNrm = 87

	dxgiErrWaitTimeout = 0x887A0027
)

var (
	iidIDXGIFactory1   = windows.GUID{Data1: 0x770aae78, Data2: 0xf26f, Data3: 0x4dba, Data4: [8]byte{0xa8, 0x29, 0x25, 0x3c, 0x83, 0xd1, 0xb3, 0x87}}
	iidIDXGIOutput1    = windows.GUID{Data1: 0x00cddea8, Data2: 0x939b, Data3: 0x4b83, Data4: [8]byte{0xa3, 0x40, 0xa6, 0x85, 0x22, 0x66, 0x66, 0xcc}}
	iidID3D11Texture2D = windows.GUID{Data1: 0x6f15aaf2, Data2: 0xd208, Data3: 0x4e89, Data4: [8]byte{0x9a, 0xb4, 0x48, 0x95, 0x35, 0xd3, 0x4f, 0x9c}}
)

type dxgiOutputDesc struct {
	DeviceName         [32]uint16
	DesktopCoordinates winRect
	AttachedToDesktop  int32
	Rotation           uint32
	Monitor            uintptr
}

type dxgiOutduplFrameInfo struct {
	LastPresentTime           int64
	LastMouseUpdateTime       int64
	AccumulatedFrames         uint32
	RectsCoalesced            int32
	ProtectedContentMaskedOut int32
	PointerX                  int32
	PointerY                  int32
	PointerVisible            int32
	TotalMetadataBufferSize   uint32
	PointerShapeBufferSize    uint32
}

type d3d11Texture2DDesc struct {
	Width          uint32
	Height         uint32
	MipLevels      uint32
	ArraySize      uint32
	Format         uint32
	SampleCount    uint32
	SampleQuality  uint32
	Usage          uint32
	BindFlags      uint32
	CPUAccessFlags uint32
	MiscFlags      uint32
}

type d3d11MappedSubresource struct {
	Data       uintptr
	RowPitch   uint32
	DepthPitch uint32
}

// comMethod resolves the n-th method pointer from a COM object's vtable.
func comMethod(obj uintptr, slot uintptr) uintptr {
	vtbl := *(*uintptr)(unsafe.Pointer(obj))
	return *(*uintptr)(unsafe.Pointer(vtbl + slot*unsafe.Sizeof(uintptr(0))))
}

func comRelease(obj uintptr) {
	if obj == 0 {
		return
	}
	_, _, _ = syscall.SyscallN(comMethod(obj, 2), obj)
}

func comQueryInterface(obj uintptr, iid *windows.GUID) (uintptr, bool) {
	var out uintptr
	hr, _, _ := syscall.SyscallN(comMethod(obj, 0), obj, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&out)))
	return out, int32(hr) >= 0 && out != 0
}

// dxgiDuplicator captures a single Windows monitor via DXGI Desktop Duplication
// (zero CGO, pure COM vtables). It reports unchanged frames without copying
// pixels on DXGI_ERROR_WAIT_TIMEOUT, and fails cleanly back to GDI BitBlt on
// UAC/Winlogon desktops, HDR formats, or mode changes.
type dxgiDuplicator struct {
	device  uintptr
	context uintptr
	dupl    uintptr
	staging uintptr
	originX int
	originY int
	width   int
	height  int
}

func newDXGIDuplicator(originX, originY, width, height int) *dxgiDuplicator {
	if unsafe.Sizeof(uintptr(0)) != 8 {
		return nil
	}
	if procD3D11CreateDevice.Find() != nil || procCreateDXGIFactory1.Find() != nil {
		return nil
	}
	var factory uintptr
	hr, _, _ := procCreateDXGIFactory1.Call(uintptr(unsafe.Pointer(&iidIDXGIFactory1)), uintptr(unsafe.Pointer(&factory)))
	if int32(hr) < 0 || factory == 0 {
		return nil
	}
	defer comRelease(factory)

	// Walk every adapter and output to find the exact monitor matching
	// (originX, originY, width, height) so hybrid-GPU laptops bind the device
	// to the adapter that actually drives the monitor.
	var matchedAdapter, matchedOutput uintptr
	for adapterIdx := uintptr(0); ; adapterIdx++ {
		var adapter uintptr
		// IDXGIFactory1::EnumAdapters1 is vtable slot 12.
		hr, _, _ = syscall.SyscallN(comMethod(factory, 12), factory, adapterIdx, uintptr(unsafe.Pointer(&adapter)))
		if int32(hr) < 0 || adapter == 0 {
			break
		}
		for outputIdx := uintptr(0); ; outputIdx++ {
			var output uintptr
			// IDXGIAdapter::EnumOutputs is vtable slot 7.
			hr, _, _ = syscall.SyscallN(comMethod(adapter, 7), adapter, outputIdx, uintptr(unsafe.Pointer(&output)))
			if int32(hr) < 0 || output == 0 {
				break
			}
			var desc dxgiOutputDesc
			// IDXGIOutput::GetDesc is vtable slot 7.
			hr, _, _ = syscall.SyscallN(comMethod(output, 7), output, uintptr(unsafe.Pointer(&desc)))
			if int32(hr) >= 0 && desc.AttachedToDesktop != 0 {
				ow := int(desc.DesktopCoordinates.Right - desc.DesktopCoordinates.Left)
				oh := int(desc.DesktopCoordinates.Bottom - desc.DesktopCoordinates.Top)
				if int(desc.DesktopCoordinates.Left) == originX && int(desc.DesktopCoordinates.Top) == originY && ow == width && oh == height {
					matchedAdapter = adapter
					matchedOutput = output
					break
				}
			}
			comRelease(output)
		}
		if matchedOutput != 0 {
			break
		}
		comRelease(adapter)
	}
	if matchedAdapter == 0 || matchedOutput == 0 {
		return nil
	}
	defer comRelease(matchedAdapter)
	defer comRelease(matchedOutput)

	output1, ok := comQueryInterface(matchedOutput, &iidIDXGIOutput1)
	if !ok {
		return nil
	}
	defer comRelease(output1)

	var device, ctx uintptr
	var featureLevel uint32
	hr, _, _ = procD3D11CreateDevice.Call(
		matchedAdapter,
		d3dDriverTypeUnknown,
		0,
		0,
		0,
		0,
		d3d11SDKVersion,
		uintptr(unsafe.Pointer(&device)),
		uintptr(unsafe.Pointer(&featureLevel)),
		uintptr(unsafe.Pointer(&ctx)),
	)
	if int32(hr) < 0 || device == 0 || ctx == 0 {
		comRelease(device)
		comRelease(ctx)
		return nil
	}

	var dupl uintptr
	// IDXGIOutput1::DuplicateOutput is vtable slot 22.
	hr, _, _ = syscall.SyscallN(comMethod(output1, 22), output1, device, uintptr(unsafe.Pointer(&dupl)))
	if int32(hr) < 0 || dupl == 0 {
		comRelease(ctx)
		comRelease(device)
		return nil
	}

	return &dxgiDuplicator{
		device:  device,
		context: ctx,
		dupl:    dupl,
		originX: originX,
		originY: originY,
		width:   width,
		height:  height,
	}
}

func (d *dxgiDuplicator) matches(originX, originY, width, height int) bool {
	return d != nil && d.originX == originX && d.originY == originY && d.width == width && d.height == height
}

// Acquire captures the latest desktop frame into dst (BGRA, width*height*4).
// Returns (changed=false, ok=true) when the desktop has not changed since the
// last frame, or (false, false) when the duplicator lost access and must fall
// back to GDI BitBlt.
func (d *dxgiDuplicator) Acquire(dst []byte) (changed bool, ok bool) {
	if d == nil || d.dupl == 0 || len(dst) < d.width*d.height*4 {
		return false, false
	}
	var info dxgiOutduplFrameInfo
	var resource uintptr
	// IDXGIOutputDuplication::AcquireNextFrame is vtable slot 8.
	hr, _, _ := syscall.SyscallN(comMethod(d.dupl, 8), d.dupl, 0, uintptr(unsafe.Pointer(&info)), uintptr(unsafe.Pointer(&resource)))
	if uint32(hr) == dxgiErrWaitTimeout {
		return false, true
	}
	if int32(hr) < 0 || resource == 0 {
		return false, false
	}
	// IDXGIOutputDuplication::ReleaseFrame is vtable slot 14.
	defer syscall.SyscallN(comMethod(d.dupl, 14), d.dupl)
	defer comRelease(resource)

	tex, ok := comQueryInterface(resource, &iidID3D11Texture2D)
	if !ok {
		return false, false
	}
	defer comRelease(tex)

	var desc d3d11Texture2DDesc
	// ID3D11Texture2D::GetDesc is vtable slot 10.
	_, _, _ = syscall.SyscallN(comMethod(tex, 10), tex, uintptr(unsafe.Pointer(&desc)))
	if int(desc.Width) != d.width || int(desc.Height) != d.height || desc.Format != dxgiFormatB8G8R8A8UNrm {
		return false, false
	}

	if d.staging == 0 {
		stagingDesc := d3d11Texture2DDesc{
			Width:          desc.Width,
			Height:         desc.Height,
			MipLevels:      1,
			ArraySize:      1,
			Format:         desc.Format,
			SampleCount:    1,
			Usage:          d3d11UsageStaging,
			CPUAccessFlags: d3d11CPUAccessRead,
		}
		// ID3D11Device::CreateTexture2D is vtable slot 5.
		hr, _, _ = syscall.SyscallN(comMethod(d.device, 5), d.device, uintptr(unsafe.Pointer(&stagingDesc)), 0, uintptr(unsafe.Pointer(&d.staging)))
		if int32(hr) < 0 || d.staging == 0 {
			return false, false
		}
	}

	// ID3D11DeviceContext::CopyResource is vtable slot 47.
	_, _, _ = syscall.SyscallN(comMethod(d.context, 47), d.context, d.staging, tex)

	var mapped d3d11MappedSubresource
	// ID3D11DeviceContext::Map is vtable slot 14.
	hr, _, _ = syscall.SyscallN(comMethod(d.context, 14), d.context, d.staging, 0, d3d11MapRead, 0, uintptr(unsafe.Pointer(&mapped)))
	if int32(hr) < 0 || mapped.Data == 0 {
		return false, false
	}
	// ID3D11DeviceContext::Unmap is vtable slot 15.
	defer syscall.SyscallN(comMethod(d.context, 15), d.context, d.staging, 0)

	rowBytes := d.width * 4
	pitch := int(mapped.RowPitch)
	if pitch < rowBytes {
		return false, false
	}
	src := unsafe.Slice((*byte)(unsafe.Pointer(mapped.Data)), pitch*d.height)
	if pitch == rowBytes {
		copy(dst[:rowBytes*d.height], src[:rowBytes*d.height])
	} else {
		for y := 0; y < d.height; y++ {
			copy(dst[y*rowBytes:(y+1)*rowBytes], src[y*pitch:y*pitch+rowBytes])
		}
	}
	return true, true
}

func (d *dxgiDuplicator) Close() {
	if d == nil {
		return
	}
	comRelease(d.staging)
	comRelease(d.dupl)
	comRelease(d.context)
	comRelease(d.device)
	d.staging, d.dupl, d.context, d.device = 0, 0, 0, 0
}
