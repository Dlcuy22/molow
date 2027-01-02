//go:build windows

package backend

import (
	"encoding/binary"
	"log/slog"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	comctl32Inst           = windows.NewLazySystemDLL("comctl32.dll")
	procTaskDialogIndirect = comctl32Inst.NewProc("TaskDialogIndirect")
	procMessageBoxW        = user32Inst.NewProc("MessageBoxW")
)

const (
	tdIDCancel       int32 = 2
	tdIDStartNew     int32 = 100
	tdIDOpenExisting int32 = 101

	tdfAllowDialogCancellation uint32 = 0x0008
	tdInformationIcon          uintptr = 0xFFFD // MAKEINTRESOURCEW(-3)

	mbYesNoCancel  uintptr = 0x00000003
	mbIconQuestion uintptr = 0x00000020
	mbDefButton1   uintptr = 0x00000000
	mbSetFore      uintptr = 0x00010000
	mbTopMost      uintptr = 0x00040000
	idYes          uintptr = 6
	idNo           uintptr = 7
)

func putPtr(dst []byte, off int, v uintptr) int {
	if unsafe.Sizeof(uintptr(0)) == 8 {
		binary.LittleEndian.PutUint64(dst[off:], uint64(v))
		return off + 8
	}
	binary.LittleEndian.PutUint32(dst[off:], uint32(v))
	return off + 4
}

func putU32(dst []byte, off int, v uint32) int {
	binary.LittleEndian.PutUint32(dst[off:], v)
	return off + 4
}

// packTaskDialogButton encodes a packed(1) TASKDIALOG_BUTTON struct.
func packTaskDialogButton(id int32, text *uint16) []byte {
	ptrSize := int(unsafe.Sizeof(uintptr(0)))
	b := make([]byte, 4+ptrSize)
	off := putU32(b, 0, uint32(id))
	putPtr(b, off, uintptr(unsafe.Pointer(text)))
	return b
}

// packTaskDialogConfig encodes a packed(1) TASKDIALOGCONFIG struct.
func packTaskDialogConfig(title, content *uint16, buttons []byte, btnCount uint32, defaultBtn int32, flags uint32, icon uintptr) []byte {
	ptrSize := int(unsafe.Sizeof(uintptr(0)))
	// 4 (cbSize) + 2*ptr (hwnd, hInst) + 4 (flags) + 4 (commonButtons)
	// + 4*ptr (title, mainIcon, mainInstr, content) + 4 (cButtons) + ptr (pButtons)
	// + 4 (nDefaultButton) + 4 (cRadioButtons) + ptr (pRadioButtons) + 4 (nDefaultRadio)
	// + 6*ptr (verif, expInfo, expCtrl, colCtrl, footerIcon, footer)
	// + 2*ptr (callback, data) + 4 (cxWidth)
	size := 4 + 2*ptrSize + 4 + 4 + 4*ptrSize + 4 + ptrSize + 4 + 4 + ptrSize + 4 + 6*ptrSize + 2*ptrSize + 4
	b := make([]byte, size)
	off := 0
	off = putU32(b, off, uint32(size)) // cbSize
	off = putPtr(b, off, 0)             // hwndParent
	off = putPtr(b, off, 0)             // hInstance
	off = putU32(b, off, flags)         // dwFlags
	off = putU32(b, off, 0)             // dwCommonButtons
	off = putPtr(b, off, uintptr(unsafe.Pointer(title)))
	off = putPtr(b, off, icon)          // pszMainIcon
	off = putPtr(b, off, 0)             // pszMainInstruction
	off = putPtr(b, off, uintptr(unsafe.Pointer(content)))
	off = putU32(b, off, btnCount)
	off = putPtr(b, off, uintptr(unsafe.Pointer(&buttons[0])))
	off = putU32(b, off, uint32(defaultBtn))
	// Remaining fields stay zero.
	return b
}

func promptDoubleInstance() instanceAction {
	if err := procTaskDialogIndirect.Find(); err == nil {
		titlePtr, err1 := windows.UTF16PtrFromString(instancePromptTitle)
		msgPtr, err2 := windows.UTF16PtrFromString(instancePromptMessage)
		cancelPtr, err3 := windows.UTF16PtrFromString(instanceBtnCancel)
		startPtr, err4 := windows.UTF16PtrFromString(instanceBtnStartNew)
		openPtr, err5 := windows.UTF16PtrFromString(instanceBtnOpenExist)
		if err1 == nil && err2 == nil && err3 == nil && err4 == nil && err5 == nil {
			var btns []byte
			btns = append(btns, packTaskDialogButton(tdIDCancel, cancelPtr)...)
			btns = append(btns, packTaskDialogButton(tdIDStartNew, startPtr)...)
			btns = append(btns, packTaskDialogButton(tdIDOpenExisting, openPtr)...)

			cfg := packTaskDialogConfig(
				titlePtr,
				msgPtr,
				btns,
				3,
				tdIDOpenExisting,
				tdfAllowDialogCancellation,
				tdInformationIcon,
			)
			var chosen int32
			hr, _, _ := procTaskDialogIndirect.Call(
				uintptr(unsafe.Pointer(&cfg[0])),
				uintptr(unsafe.Pointer(&chosen)),
				0,
				0,
			)
			runtime.KeepAlive(titlePtr)
			runtime.KeepAlive(msgPtr)
			runtime.KeepAlive(cancelPtr)
			runtime.KeepAlive(startPtr)
			runtime.KeepAlive(openPtr)
			runtime.KeepAlive(btns)
			runtime.KeepAlive(cfg)
			if hr == 0 {
				switch chosen {
				case tdIDOpenExisting:
					return instanceActionOpenExisting
				case tdIDStartNew:
					return instanceActionStartNew
				default:
					return instanceActionCancel
				}
			}
			slog.Warn("instance: TaskDialogIndirect failed, falling back to MessageBoxW", "hr", hr)
		}
	}

	// Fallback if comctl32 v6 TaskDialogIndirect is unavailable (e.g. unmanifested go run).
	titlePtr, _ := windows.UTF16PtrFromString(instancePromptTitle)
	msgPtr, _ := windows.UTF16PtrFromString(
		instancePromptMessage + "\n\nYes: Open Existing\nNo: Start new\nCancel: Cancel",
	)
	res, _, _ := procMessageBoxW.Call(
		0,
		uintptr(unsafe.Pointer(msgPtr)),
		uintptr(unsafe.Pointer(titlePtr)),
		mbYesNoCancel|mbIconQuestion|mbDefButton1|mbSetFore|mbTopMost,
	)
	switch res {
	case idYes:
		return instanceActionOpenExisting
	case idNo:
		return instanceActionStartNew
	default:
		return instanceActionCancel
	}
}
