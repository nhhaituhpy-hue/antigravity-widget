package main

import (
	"bytes"
	_ "embed"
	"image"
	"image/draw"
	_ "image/png"
	"unsafe"
)

//go:embed ui/icon_64.png
var embeddedIconPNG []byte

// createAppIcon decodes the embedded high-res transparent PNG into a Windows HICON
// for crisp rendering in the Taskbar, Alt+Tab switcher, and System Tray.
func createAppIcon() uintptr {
	img, _, err := image.Decode(bytes.NewReader(embeddedIconPNG))
	if err != nil {
		return 0
	}

	bounds := img.Bounds()
	w := bounds.Dx()
	h := bounds.Dy()
	if w <= 0 || h <= 0 {
		return 0
	}

	rgba := image.NewNRGBA(image.Rect(0, 0, w, h))
	draw.Draw(rgba, rgba.Bounds(), img, bounds.Min, draw.Src)

	pixels := make([]uint32, w*h)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			off := y*rgba.Stride + x*4
			r := uint32(rgba.Pix[off+0])
			g := uint32(rgba.Pix[off+1])
			b := uint32(rgba.Pix[off+2])
			a := uint32(rgba.Pix[off+3])
			// Top-down 32-bit BGRA for CreateDIBSection
			pixels[y*w+x] = (a << 24) | (r << 16) | (g << 8) | b
		}
	}

	type bitmapV5Header struct {
		BiSize          uint32
		BiWidth         int32
		BiHeight        int32
		BiPlanes        uint16
		BiBitCount      uint16
		BiCompression   uint32
		BiSizeImage     uint32
		BiXPelsPerMeter int32
		BiYPelsPerMeter int32
		BiClrUsed       uint32
		BiClrImportant  uint32
		BV5RedMask      uint32
		BV5GreenMask    uint32
		BV5BlueMask     uint32
		BV5AlphaMask    uint32
		BV5CSType       uint32
		BV5Endpoints    [9]int32
		BV5GammaRed     uint32
		BV5GammaGreen   uint32
		BV5GammaBlue    uint32
		BV5Intent       uint32
		BV5ProfileData  uint32
		BV5ProfileSize  uint32
		BV5Reserved     uint32
	}

	type iconInfo struct {
		FIcon    int32
		XHotspot uint32
		YHotspot uint32
		HbmMask  uintptr
		HbmColor uintptr
	}

	bi := bitmapV5Header{
		BiSize:        uint32(unsafe.Sizeof(bitmapV5Header{})),
		BiWidth:       int32(w),
		BiHeight:      -int32(h), // top-down
		BiPlanes:      1,
		BiBitCount:    32,
		BiCompression: 3, // BI_BITFIELDS
		BV5RedMask:    0x00FF0000,
		BV5GreenMask:  0x0000FF00,
		BV5BlueMask:   0x000000FF,
		BV5AlphaMask:  0xFF000000,
	}

	hdc, _, _ := procGetDC.Call(0)
	defer procReleaseDC.Call(0, hdc)

	var bits unsafe.Pointer
	hbmColor, _, _ := procCreateDIBSection.Call(
		hdc,
		uintptr(unsafe.Pointer(&bi)),
		0,
		uintptr(unsafe.Pointer(&bits)),
		0,
		0,
	)
	if hbmColor == 0 || bits == nil {
		return 0
	}
	defer procDeleteObject.Call(hbmColor)

	dst := unsafe.Slice((*uint32)(bits), w*h)
	copy(dst, pixels)

	hbmMask, _, _ := procCreateBitmap.Call(uintptr(w), uintptr(h), 1, 1, 0)
	if hbmMask == 0 {
		return 0
	}
	defer procDeleteObject.Call(hbmMask)

	ii := iconInfo{
		FIcon:    1,
		HbmMask:  hbmMask,
		HbmColor: hbmColor,
	}
	hicon, _, _ := procCreateIconIndirect.Call(uintptr(unsafe.Pointer(&ii)))
	return hicon
}
