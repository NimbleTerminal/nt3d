// Copyright (c) 2026 Neomantra Corp.

//go:build darwin && !ios

package nt3dhost

import (
	"unsafe"

	"github.com/go-webgpu/goffi/ffi"
	"github.com/go-webgpu/goffi/types"
)

// nsWindowOcclusionStateVisible is AppKit's NSWindowOcclusionStateVisible (1 << 1).
// When cleared on -[NSWindow occlusionState], no part of the window is visible
// on screen (minimized, hidden, on another Space, or completely covered).
const nsWindowOcclusionStateVisible uintptr = 1 << 1

func darwinWindowStateHidden(appHidden, winMiniaturized, winVisible bool, occlusion uintptr, sized bool) bool {
	if appHidden || winMiniaturized || !winVisible {
		return true
	}
	if sized && (occlusion&nsWindowOcclusionStateVisible) == 0 {
		return true
	}
	return false
}

type windowVisibility struct {
	inited bool
	err    error

	libobjc         unsafe.Pointer
	objcGetClass    unsafe.Pointer
	selRegisterName unsafe.Pointer
	objcMsgSend     unsafe.Pointer

	cifPtr1  types.CallInterface
	cifPtr2  types.CallInterface
	cifPtr3  types.CallInterface
	cifBool2 types.CallInterface
	cifBool3 types.CallInterface

	clsNSApp     uintptr
	clsGoGPUView uintptr

	selSharedApp      uintptr
	selWindows        uintptr
	selCount          uintptr
	selObjectAtIndex  uintptr
	selContentView    uintptr
	selIsKindOfClass  uintptr
	selIsHidden       uintptr
	selIsMiniaturized uintptr
	selIsVisible      uintptr
	selOcclusionState uintptr

	nsWindow uintptr
}

func (v *windowVisibility) init() error {
	if v.inited {
		return v.err
	}
	v.inited = true
	v.libobjc, v.err = ffi.LoadLibrary("/usr/lib/libobjc.A.dylib")
	if v.err != nil {
		return v.err
	}
	if _, err := ffi.LoadLibrary("/System/Library/Frameworks/AppKit.framework/AppKit"); err != nil {
		v.err = err
		return err
	}
	if v.objcGetClass, v.err = ffi.GetSymbol(v.libobjc, "objc_getClass"); v.err != nil {
		return v.err
	}
	if v.selRegisterName, v.err = ffi.GetSymbol(v.libobjc, "sel_registerName"); v.err != nil {
		return v.err
	}
	if v.objcMsgSend, v.err = ffi.GetSymbol(v.libobjc, "objc_msgSend"); v.err != nil {
		return v.err
	}
	ptr := types.PointerTypeDescriptor
	u8 := types.UInt8TypeDescriptor
	for _, prep := range []struct {
		cif  *types.CallInterface
		ret  *types.TypeDescriptor
		args []*types.TypeDescriptor
	}{
		{&v.cifPtr1, ptr, []*types.TypeDescriptor{ptr}},
		{&v.cifPtr2, ptr, []*types.TypeDescriptor{ptr, ptr}},
		{&v.cifPtr3, ptr, []*types.TypeDescriptor{ptr, ptr, ptr}},
		{&v.cifBool2, u8, []*types.TypeDescriptor{ptr, ptr}},
		{&v.cifBool3, u8, []*types.TypeDescriptor{ptr, ptr, ptr}},
	} {
		if err := ffi.PrepareCallInterface(prep.cif, types.DefaultCall, prep.ret, prep.args); err != nil {
			v.err = err
			return err
		}
	}
	v.clsNSApp = v.getClass("NSApplication")
	v.selSharedApp = v.registerSel("sharedApplication")
	v.selWindows = v.registerSel("windows")
	v.selCount = v.registerSel("count")
	v.selObjectAtIndex = v.registerSel("objectAtIndex:")
	v.selContentView = v.registerSel("contentView")
	v.selIsKindOfClass = v.registerSel("isKindOfClass:")
	v.selIsHidden = v.registerSel("isHidden")
	v.selIsMiniaturized = v.registerSel("isMiniaturized")
	v.selIsVisible = v.registerSel("isVisible")
	v.selOcclusionState = v.registerSel("occlusionState")
	return nil
}

func (v *windowVisibility) getClass(name string) uintptr {
	cname := append([]byte(name), 0)
	arg := unsafe.Pointer(&cname[0])
	var out uintptr
	if _, err := ffi.CallFunction(&v.cifPtr1, v.objcGetClass, unsafe.Pointer(&out), []unsafe.Pointer{unsafe.Pointer(&arg)}); err != nil {
		return 0
	}
	return out
}

func (v *windowVisibility) registerSel(name string) uintptr {
	cname := append([]byte(name), 0)
	arg := unsafe.Pointer(&cname[0])
	var out uintptr
	if _, err := ffi.CallFunction(&v.cifPtr1, v.selRegisterName, unsafe.Pointer(&out), []unsafe.Pointer{unsafe.Pointer(&arg)}); err != nil {
		return 0
	}
	return out
}

func (v *windowVisibility) sendPtr2(self, sel uintptr) uintptr {
	if self == 0 || sel == 0 {
		return 0
	}
	var out uintptr
	a0, a1 := self, sel
	if _, err := ffi.CallFunction(&v.cifPtr2, v.objcMsgSend, unsafe.Pointer(&out), []unsafe.Pointer{unsafe.Pointer(&a0), unsafe.Pointer(&a1)}); err != nil {
		return 0
	}
	return out
}

func (v *windowVisibility) sendPtr3(self, sel, arg uintptr) uintptr {
	if self == 0 || sel == 0 {
		return 0
	}
	var out uintptr
	a0, a1, a2 := self, sel, arg
	if _, err := ffi.CallFunction(&v.cifPtr3, v.objcMsgSend, unsafe.Pointer(&out), []unsafe.Pointer{unsafe.Pointer(&a0), unsafe.Pointer(&a1), unsafe.Pointer(&a2)}); err != nil {
		return 0
	}
	return out
}

func (v *windowVisibility) sendBool2(self, sel uintptr) bool {
	if self == 0 || sel == 0 {
		return false
	}
	var out uint8
	a0, a1 := self, sel
	if _, err := ffi.CallFunction(&v.cifBool2, v.objcMsgSend, unsafe.Pointer(&out), []unsafe.Pointer{unsafe.Pointer(&a0), unsafe.Pointer(&a1)}); err != nil {
		return false
	}
	return out != 0
}

func (v *windowVisibility) sendBool3(self, sel, arg uintptr) bool {
	if self == 0 || sel == 0 {
		return false
	}
	var out uint8
	a0, a1, a2 := self, sel, arg
	if _, err := ffi.CallFunction(&v.cifBool3, v.objcMsgSend, unsafe.Pointer(&out), []unsafe.Pointer{unsafe.Pointer(&a0), unsafe.Pointer(&a1), unsafe.Pointer(&a2)}); err != nil {
		return false
	}
	return out != 0
}

func (v *windowVisibility) resolveWindow(nsApp uintptr) uintptr {
	windows := v.sendPtr2(nsApp, v.selWindows)
	if windows == 0 {
		v.nsWindow = 0
		return 0
	}
	n := v.sendPtr2(windows, v.selCount)
	if n == 0 {
		v.nsWindow = 0
		return 0
	}
	if v.nsWindow != 0 {
		for i := range n {
			if v.sendPtr3(windows, v.selObjectAtIndex, i) == v.nsWindow {
				return v.nsWindow
			}
		}
		v.nsWindow = 0
	}
	if v.clsGoGPUView == 0 {
		v.clsGoGPUView = v.getClass("GoGPUView")
	}
	if v.clsGoGPUView != 0 {
		for i := range n {
			w := v.sendPtr3(windows, v.selObjectAtIndex, i)
			if w == 0 {
				continue
			}
			cv := v.sendPtr2(w, v.selContentView)
			if cv != 0 && v.sendBool3(cv, v.selIsKindOfClass, v.clsGoGPUView) {
				v.nsWindow = w
				return w
			}
		}
	}
	if n == 1 {
		v.nsWindow = v.sendPtr3(windows, v.selObjectAtIndex, 0)
		return v.nsWindow
	}
	return 0
}

func (v *windowVisibility) hidden(sized bool) bool {
	if err := v.init(); err != nil || v.clsNSApp == 0 {
		return false
	}
	nsApp := v.sendPtr2(v.clsNSApp, v.selSharedApp)
	if nsApp == 0 {
		return false
	}
	win := v.resolveWindow(nsApp)
	if win == 0 {
		return false
	}
	appHidden := v.sendBool2(nsApp, v.selIsHidden)
	miniaturized := v.sendBool2(win, v.selIsMiniaturized)
	visible := v.sendBool2(win, v.selIsVisible)
	occlusion := v.sendPtr2(win, v.selOcclusionState)
	return darwinWindowStateHidden(appHidden, miniaturized, visible, occlusion, sized)
}
