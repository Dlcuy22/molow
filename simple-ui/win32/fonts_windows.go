//go:build windows

package win32

import (
	"runtime"
	"sync"
	"syscall"
	"unsafe"

	"github.com/dlcuy22/molow-simple/fonts"
)

type fontSpec struct {
	family string
	weight int32
}

type fontFamilies struct {
	tab      fontSpec
	title    fontSpec
	artist   fontSpec
	small    fontSpec
	rowTitle fontSpec
}

func segoeFallbackFamilies() fontFamilies {
	return fontFamilies{
		tab:      fontSpec{"Segoe UI", fwSemiBold},
		title:    fontSpec{"Segoe UI", fwBold},
		artist:   fontSpec{"Segoe UI", fwNormal},
		small:    fontSpec{"Segoe UI", fwNormal},
		rowTitle: fontSpec{"Segoe UI", fwMedium},
	}
}

type logFontW struct {
	height         int32
	width          int32
	escapement     int32
	orientation    int32
	weight         int32
	italic         byte
	underline      byte
	strikeOut      byte
	charSet        byte
	outPrecision   byte
	clipPrecision  byte
	quality        byte
	pitchAndFamily byte
	faceName       [32]uint16
}

var (
	enumFontOnce  sync.Once
	enumFontCB    uintptr
	fontEnumFound bool
)

func getEnumFontCallback() uintptr {
	enumFontOnce.Do(func() {
		enumFontCB = syscall.NewCallback(func(_, _ uintptr, _ uint32, _ uintptr) uintptr {
			fontEnumFound = true
			return 0
		})
	})
	return enumFontCB
}

func hasSystemFont(name string) bool {
	hdc, _, _ := pCreateCompatibleDC.Call(0)
	if hdc == 0 {
		return false
	}
	defer pDeleteDC.Call(hdc)

	u16, err := syscall.UTF16FromString(name)
	if err != nil {
		return false
	}
	var lf logFontW
	lf.charSet = 1 // DEFAULT_CHARSET
	copy(lf.faceName[:], u16)

	fontEnumFound = false
	pEnumFontFamiliesExW.Call(hdc, uintptr(unsafe.Pointer(&lf)), getEnumFontCallback(), 0, 0)
	return fontEnumFound
}

func addMemFont(data []byte) uintptr {
	if len(data) == 0 {
		return 0
	}
	var installed uint32
	h, _, _ := pAddFontMemResourceEx.Call(
		uintptr(unsafe.Pointer(&data[0])),
		uintptr(len(data)),
		0,
		uintptr(unsafe.Pointer(&installed)),
	)
	runtime.KeepAlive(data)
	return h
}

func resolveFigtreeFonts() (fontFamilies, func()) {
	noop := func() {}
	if hasSystemFont("Figtree") {
		rowTitle := fontSpec{"Figtree", fwMedium}
		if hasSystemFont("Figtree Medium") {
			rowTitle = fontSpec{"Figtree Medium", fwNormal}
		}
		tab := fontSpec{"Figtree", fwSemiBold}
		if hasSystemFont("Figtree SemiBold") {
			tab = fontSpec{"Figtree SemiBold", fwNormal}
		}
		return fontFamilies{
			tab:      tab,
			title:    fontSpec{"Figtree", fwBold},
			artist:   fontSpec{"Figtree", fwNormal},
			small:    fontSpec{"Figtree", fwNormal},
			rowTitle: rowTitle,
		}, noop
	}

	hRegular := addMemFont(fonts.Regular)
	hMedium := addMemFont(fonts.Medium)
	hSemiBold := addMemFont(fonts.SemiBold)
	hBold := addMemFont(fonts.Bold)

	handles := []uintptr{hRegular, hMedium, hSemiBold, hBold}
	cleanup := func() {
		for _, h := range handles {
			if h != 0 {
				pRemoveFontMemResourceEx.Call(h)
			}
		}
	}

	if hRegular == 0 && hMedium == 0 && hSemiBold == 0 && hBold == 0 {
		return segoeFallbackFamilies(), noop
	}

	base := "Figtree"
	if hRegular == 0 && hBold == 0 {
		base = "Segoe UI"
	}
	tab := fontSpec{base, fwSemiBold}
	if hSemiBold != 0 {
		tab = fontSpec{"Figtree SemiBold", fwNormal}
	}
	rowTitle := fontSpec{base, fwMedium}
	if hMedium != 0 {
		rowTitle = fontSpec{"Figtree Medium", fwNormal}
	}
	return fontFamilies{
		tab:      tab,
		title:    fontSpec{base, fwBold},
		artist:   fontSpec{base, fwNormal},
		small:    fontSpec{base, fwNormal},
		rowTitle: rowTitle,
	}, cleanup
}
