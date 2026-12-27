package windowcapture

import (
	"errors"
	"fmt"
	"image"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	d3d11        = windows.NewLazySystemDLL("d3d11.dll")
	createDevice = d3d11.NewProc("D3D11CreateDevice")
	wrapDevice   = d3d11.NewProc("CreateDirect3D11DeviceFromDXGIDevice")

	iidDxgiDevice     = iid("54ec77fa-1377-44e6-8c32-88fd5f44c84c")
	iidDirect3DDevice = iid("a37624ab-8d5f-4650-9d3e-9eae3d9bc670")
	iidDxgiAccess     = iid("a9b3d012-3df2-4ee3-b8d1-8695f457d3c1")
	iidTexture2D      = iid("6f15aaf2-d208-4e89-9ab4-489535d34f9c")
)

const (
	dxgiGetInterface      = 3 // IDirect3DDxgiInterfaceAccess
	deviceCreateTexture2D = 5
	deviceRemovedReason   = 39
	textureGetDevice      = 3
	textureGetDesc        = 10
	contextMap            = 14
	contextUnmap          = 15
	contextCopyRegion     = 46
)

// D3D11_TEXTURE2D_DESC, D3D11_BOX and D3D11_MAPPED_SUBRESOURCE.
type textureDesc struct {
	width, height, mips, arraySize, format uint32
	samples, quality                       uint32
	usage, bind, cpuAccess, misc           uint32
}

type textureBox struct {
	left, top, front, right, bottom, back uint32
}

type mappedResource struct {
	data                 *byte
	rowPitch, depthPitch uint32
}

// Only the stream owner calls the immediate context. The CPU texture is
// the size of the client, even when WGC includes the entire window frame.
type readback struct {
	device, context, winRT, staging *comObject
	crop                            image.Rectangle
	format                          uint32
	transfer                        *scRGBTransfer
}

// Keep the last reading across transient DisplayConfig failures on this
// stream. A new monitor gets a new readback and its own initial estimate.
func (r *readback) updateWhite(white float64, measured bool) {
	if !measured {
		if r.transfer != nil {
			return
		}
		white = 1
	}
	if r.transfer == nil || r.transfer.white != white {
		r.transfer = newScRGBTransfer(white)
	}
}

func (r *readback) close() {
	r.staging.release()
	r.winRT.close()
	r.context.release()
	r.device.release()
	*r = readback{}
}

func (r *readback) init(adapter *comObject, crop image.Rectangle, format uint32) error {
	r.crop, r.format = crop, format
	const (
		d3dDriverHardware = 1
		d3dDriverWarp     = 5
		d3dBGRASupport    = 0x20
		d3dSDKVersion     = 7
	)
	// Use the output's own adapter to avoid moving frames between GPUs.
	// D3D11 requires DRIVER_TYPE_UNKNOWN (0) with an explicit adapter.
	create := func(a *comObject, driver uintptr) uintptr {
		hr, _, _ := createDevice.Call(a.ptr(), driver, 0, d3dBGRASupport, 0, 0, d3dSDKVersion,
			uintptr(unsafe.Pointer(&r.device)), 0, uintptr(unsafe.Pointer(&r.context)))
		return hr
	}
	var hr uintptr
	if adapter != nil {
		hr = create(adapter, 0)
	}
	if adapter == nil || int32(hr) < 0 {
		hr = create(nil, d3dDriverHardware)
	}
	if int32(hr) < 0 {
		// WARP is the system software D3D11 device. It uses the same WGC target.
		hr = create(nil, d3dDriverWarp)
	}
	if err := checkHR("D3D11CreateDevice", hr); err != nil {
		return err
	}
	if r.device == nil || r.context == nil {
		return errors.New("D3D11CreateDevice returned no device or context")
	}
	dxgi, err := r.device.query(&iidDxgiDevice)
	if err != nil {
		return err
	}
	defer dxgi.release()
	var inspectable *comObject
	hr, _, _ = wrapDevice.Call(dxgi.ptr(), uintptr(unsafe.Pointer(&inspectable)))
	if _, err := objectResult("CreateDirect3D11DeviceFromDXGIDevice", hr, inspectable); err != nil {
		return err
	}
	defer inspectable.release()
	r.winRT, err = inspectable.query(&iidDirect3DDevice)
	if err != nil {
		return err
	}
	const staging, cpuRead = 3, 0x20000
	desc := textureDesc{
		width: uint32(crop.Dx()), height: uint32(crop.Dy()), mips: 1, arraySize: 1,
		format: format, samples: 1, usage: staging, cpuAccess: cpuRead,
	}
	hr, _, _ = syscall.SyscallN(r.device.vt[deviceCreateTexture2D], r.device.ptr(),
		uintptr(unsafe.Pointer(&desc)), 0, uintptr(unsafe.Pointer(&r.staging)))
	_, err = objectResult("CreateTexture2D(staging)", hr, r.staging)
	return err
}

func (r *readback) deviceStatus() error {
	hr, _, _ := syscall.SyscallN(r.device.vt[deviceRemovedReason], r.device.ptr())
	return checkHR("D3D11 device removed", hr)
}

func (r *readback) stage(frame *comObject) error {
	var surface *comObject
	hr, _, _ := syscall.SyscallN(frame.vt[frameSurface], frame.ptr(), uintptr(unsafe.Pointer(&surface)))
	if _, err := objectResult("Direct3D11CaptureFrame.Surface", hr, surface); err != nil {
		return err
	}
	defer surface.release()
	access, err := surface.query(&iidDxgiAccess)
	if err != nil {
		return err
	}
	defer access.release()
	var texture *comObject
	hr, _, _ = syscall.SyscallN(access.vt[dxgiGetInterface], access.ptr(), uintptr(unsafe.Pointer(&iidTexture2D)), uintptr(unsafe.Pointer(&texture)))
	if _, err := objectResult("GetInterface(ID3D11Texture2D)", hr, texture); err != nil {
		return err
	}
	defer texture.release()
	return r.copyRegion(texture)
}

func (r *readback) copyRegion(texture *comObject) error {
	// CopySubresourceRegion returns void, even on a mismatched or invalid
	// copy. Validate everything before risking the previous staging pixels.
	var owner *comObject
	syscall.SyscallN(texture.vt[textureGetDevice], texture.ptr(), uintptr(unsafe.Pointer(&owner)))
	defer owner.release()
	if owner != r.device {
		return errors.New("WGC surface belongs to a different D3D11 device")
	}
	var desc textureDesc
	syscall.SyscallN(texture.vt[textureGetDesc], texture.ptr(), uintptr(unsafe.Pointer(&desc)))
	if desc.format != r.format || desc.samples != 1 || desc.quality != 0 ||
		desc.width < uint32(r.crop.Max.X) || desc.height < uint32(r.crop.Max.Y) {
		return fmt.Errorf("unexpected WGC texture %dx%d format=%d samples=%d", desc.width, desc.height, desc.format, desc.samples)
	}
	box := textureBox{left: uint32(r.crop.Min.X), top: uint32(r.crop.Min.Y),
		right: uint32(r.crop.Max.X), bottom: uint32(r.crop.Max.Y), back: 1}
	syscall.SyscallN(r.context.vt[contextCopyRegion], r.context.ptr(), r.staging.ptr(),
		0, 0, 0, 0, texture.ptr(), 0, uintptr(unsafe.Pointer(&box)))
	return nil
}

// The WGC frame has already been returned to its pool. Map blocks only on
// the owned staging texture and never exposes a reusable buffer to the bot.
func (r *readback) image() (*image.RGBA, error) {
	var mapped mappedResource
	const mapRead = 1
	hr, _, _ := syscall.SyscallN(r.context.vt[contextMap], r.context.ptr(), r.staging.ptr(), 0, mapRead, 0,
		uintptr(unsafe.Pointer(&mapped)))
	if err := checkHR("ID3D11DeviceContext.Map", hr); err != nil {
		return nil, err
	}
	defer syscall.SyscallN(r.context.vt[contextUnmap], r.context.ptr(), r.staging.ptr(), 0)
	if mapped.data == nil {
		return nil, errors.New("empty D3D11 staging map")
	}
	size, pitch := r.crop.Size(), int(mapped.rowPitch)
	length, err := mappedLength(size, pitch, r.format)
	if err != nil {
		return nil, err
	}
	return decodeMapped(unsafe.Slice(mapped.data, length), size, pitch, r.format, r.transfer)
}
