// Copyright (c) 2026 Neomantra Corp.

//go:build windows

package nt3dhost

import (
	"syscall"
	"time"
	"unsafe"
)

var (
	visUser32   = syscall.NewLazyDLL("user32.dll")
	visGDI32    = syscall.NewLazyDLL("gdi32.dll")
	visDwmAPI   = syscall.NewLazyDLL("dwmapi.dll")
	visKernel32 = syscall.NewLazyDLL("kernel32.dll")

	procFindWindowExW              = visUser32.NewProc("FindWindowExW")
	procGetWindowThreadProcessId   = visUser32.NewProc("GetWindowThreadProcessId")
	procIsWindow                   = visUser32.NewProc("IsWindow")
	procIsIconic                   = visUser32.NewProc("IsIconic")
	procIsWindowVisible            = visUser32.NewProc("IsWindowVisible")
	procGetWindow                  = visUser32.NewProc("GetWindow")
	procGetWindowRect              = visUser32.NewProc("GetWindowRect")
	procGetWindowLongPtrW          = visUser32.NewProc("GetWindowLongPtrW")
	procGetLayeredWindowAttributes = visUser32.NewProc("GetLayeredWindowAttributes")
	procGetSystemMetrics           = visUser32.NewProc("GetSystemMetrics")

	procCreateRectRgn = visGDI32.NewProc("CreateRectRgn")
	procSetRectRgn    = visGDI32.NewProc("SetRectRgn")
	procCombineRgn    = visGDI32.NewProc("CombineRgn")
	procDeleteObject  = visGDI32.NewProc("DeleteObject")

	procDwmGetWindowAttribute = visDwmAPI.NewProc("DwmGetWindowAttribute")
	procGetCurrentThreadId    = visKernel32.NewProc("GetCurrentThreadId")
)

const (
	gwHWNDPrev                  = 3
	gwlExStyle                  = ^uintptr(19) // GWL_EXSTYLE (-20)
	wsExTransparent             = 0x00000020
	wsExLayered                 = 0x00080000
	lwaColorKey                 = 0x00000001
	lwaAlpha                    = 0x00000002
	dwmwaExtendedFrameBounds    = 9
	dwmwaCloaked                = 14
	rgnDiff                     = 4
	nullRegion                  = 1
	smXVirtualScreen            = 76
	smYVirtualScreen            = 77
	smCXVirtualScreen           = 78
	smCYVirtualScreen           = 79
	win32OcclusionCheckInterval = 50 * time.Millisecond
)

type win32Rect struct {
	Left, Top, Right, Bottom int32
}

type windowVisibility struct {
	hwnd         uintptr
	classUTF16   []uint16
	lastCheck    time.Time
	lastOccluded bool
}

func (v *windowVisibility) resolveHWND() uintptr {
	if v.hwnd != 0 {
		r, _, _ := procIsWindow.Call(v.hwnd)
		if r != 0 {
			return v.hwnd
		}
		v.hwnd = 0
	}
	if v.classUTF16 == nil {
		s, err := syscall.UTF16FromString("GoGPUWindow")
		if err != nil {
			return 0
		}
		v.classUTF16 = s
	}
	curTID, _, _ := procGetCurrentThreadId.Call()
	var prev uintptr
	for range 64 {
		w, _, _ := procFindWindowExW.Call(0, prev, uintptr(unsafe.Pointer(&v.classUTF16[0])), 0)
		if w == 0 {
			break
		}
		tid, _, _ := procGetWindowThreadProcessId.Call(w, 0)
		if tid == curTID {
			v.hwnd = w
			return w
		}
		prev = w
	}
	return 0
}

func win32WindowCloaked(hwnd uintptr) bool {
	if procDwmGetWindowAttribute.Find() != nil {
		return false
	}
	var cloaked uint32
	hr, _, _ := procDwmGetWindowAttribute.Call(hwnd, dwmwaCloaked, uintptr(unsafe.Pointer(&cloaked)), unsafe.Sizeof(cloaked))
	return hr == 0 && cloaked != 0
}

func win32VisibleBounds(hwnd uintptr) (win32Rect, bool) {
	var r win32Rect
	if procDwmGetWindowAttribute.Find() == nil {
		hr, _, _ := procDwmGetWindowAttribute.Call(hwnd, dwmwaExtendedFrameBounds, uintptr(unsafe.Pointer(&r)), unsafe.Sizeof(r))
		if hr == 0 && r.Right > r.Left && r.Bottom > r.Top {
			return r, true
		}
	}
	ok, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&r)))
	return r, ok != 0 && r.Right > r.Left && r.Bottom > r.Top
}

func win32OpaqueWindow(hwnd uintptr) bool {
	if procGetWindowLongPtrW.Find() != nil {
		return true
	}
	ex, _, _ := procGetWindowLongPtrW.Call(hwnd, gwlExStyle)
	if ex&wsExTransparent != 0 {
		return false
	}
	if ex&wsExLayered != 0 {
		if procGetLayeredWindowAttributes.Find() != nil {
			return false
		}
		var key uint32
		var alpha byte
		var flags uint32
		ok, _, _ := procGetLayeredWindowAttributes.Call(hwnd, uintptr(unsafe.Pointer(&key)), uintptr(unsafe.Pointer(&alpha)), uintptr(unsafe.Pointer(&flags)))
		if ok == 0 {
			return false
		}
		if flags&lwaColorKey != 0 {
			return false
		}
		if flags&lwaAlpha != 0 && alpha < 255 {
			return false
		}
	}
	return true
}

func win32FullyCovered(hwnd uintptr) bool {
	target, ok := win32VisibleBounds(hwnd)
	if !ok {
		return true
	}
	vx, _, _ := procGetSystemMetrics.Call(smXVirtualScreen)
	vy, _, _ := procGetSystemMetrics.Call(smYVirtualScreen)
	vw, _, _ := procGetSystemMetrics.Call(smCXVirtualScreen)
	vh, _, _ := procGetSystemMetrics.Call(smCYVirtualScreen)
	if int32(vw) > 0 && int32(vh) > 0 {
		sx0, sy0 := int32(vx), int32(vy)
		sx1, sy1 := sx0+int32(vw), sy0+int32(vh)
		if target.Left < sx0 {
			target.Left = sx0
		}
		if target.Top < sy0 {
			target.Top = sy0
		}
		if target.Right > sx1 {
			target.Right = sx1
		}
		if target.Bottom > sy1 {
			target.Bottom = sy1
		}
		if target.Right <= target.Left || target.Bottom <= target.Top {
			return true
		}
	}
	accum, _, _ := procCreateRectRgn.Call(uintptr(target.Left), uintptr(target.Top), uintptr(target.Right), uintptr(target.Bottom))
	if accum == 0 {
		return false
	}
	defer procDeleteObject.Call(accum)
	tmp, _, _ := procCreateRectRgn.Call(0, 0, 0, 0)
	if tmp == 0 {
		return false
	}
	defer procDeleteObject.Call(tmp)

	above := hwnd
	for range 256 {
		next, _, _ := procGetWindow.Call(above, gwHWNDPrev)
		if next == 0 {
			break
		}
		above = next
		if vis, _, _ := procIsWindowVisible.Call(above); vis == 0 {
			continue
		}
		if iconic, _, _ := procIsIconic.Call(above); iconic != 0 {
			continue
		}
		if win32WindowCloaked(above) || !win32OpaqueWindow(above) {
			continue
		}
		r, ok := win32VisibleBounds(above)
		if !ok || r.Right <= target.Left || r.Left >= target.Right || r.Bottom <= target.Top || r.Top >= target.Bottom {
			continue
		}
		procSetRectRgn.Call(tmp, uintptr(r.Left), uintptr(r.Top), uintptr(r.Right), uintptr(r.Bottom))
		kind, _, _ := procCombineRgn.Call(accum, accum, tmp, rgnDiff)
		if kind == nullRegion {
			return true
		}
	}
	return false
}

func (v *windowVisibility) hidden(sized bool) bool {
	hwnd := v.resolveHWND()
	if hwnd == 0 {
		return false
	}
	if iconic, _, _ := procIsIconic.Call(hwnd); iconic != 0 {
		v.lastOccluded = true
		return true
	}
	if vis, _, _ := procIsWindowVisible.Call(hwnd); vis == 0 {
		v.lastOccluded = true
		return true
	}
	if win32WindowCloaked(hwnd) {
		v.lastOccluded = true
		return true
	}
	if !sized {
		v.lastOccluded = false
		return false
	}
	now := time.Now()
	if !v.lastCheck.IsZero() && now.Sub(v.lastCheck) < win32OcclusionCheckInterval {
		return v.lastOccluded
	}
	v.lastCheck = now
	v.lastOccluded = win32FullyCovered(hwnd)
	return v.lastOccluded
}
