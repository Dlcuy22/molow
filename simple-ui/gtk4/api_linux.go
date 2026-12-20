//go:build linux

// Package gtk4 implements the native Linux GTK4 + Cairo Simple UI backend
// using purego so molow-simple builds with CGO_ENABLED=0 and shares the
// system libraries already required by molow.
package gtk4

import (
	"fmt"
	"sync"

	"github.com/ebitengine/purego"
)

const (
	gApplicationNonUnique = 1 << 5
	gTypeBoolean          = 5 << 2

	gtkInterfaceColorSchemeDark = 2

	gSourceRemove = 0

	gtkEventControllerScrollVertical = 1 << 0
	gdkScrollUnitSurface             = 1

	gdkModifierControl = 1 << 2
	gdkModifierAlt     = 1 << 3
	gdkModifierSuper   = 1 << 26
	gdkModifierMeta    = 1 << 28

	gdkKeyLeft  = 0xff51
	gdkKeyUp    = 0xff52
	gdkKeyRight = 0xff53
	gdkKeyDown  = 0xff54

	cairoFormatARGB32 = 0
	cairoFilterGood   = 1

	pangoScale        = 1024
	pangoWeightNormal = 400
	pangoWeightMedium = 500
	pangoWeightSemi   = 600
	pangoWeightBold   = 700

	pangoAlignLeft   = 0
	pangoAlignCenter = 1
	pangoAlignRight  = 2

	pangoEllipsizeNone = 0
	pangoEllipsizeEnd  = 3
)

type gValue struct {
	gType uintptr
	data  [2]uint64
}

type gtkLibs struct {
	glib       uintptr
	gobject    uintptr
	gio        uintptr
	cairo      uintptr
	pango      uintptr
	pangoCairo uintptr
	gtk        uintptr

	gMainContextInvoke func(ctx, fn, data uintptr)
	gSetPrgname        func(prgname string)

	gSignalConnectData func(instance uintptr, signal string, handler, data, destroy uintptr, flags uint32) uint64
	gObjectUnref       func(obj uintptr)
	gObjectSetProperty func(obj uintptr, name string, value *gValue)
	gValueInit         func(value *gValue, gtype uintptr) uintptr
	gValueSetBoolean   func(value *gValue, v int32)
	gValueSetEnum      func(value *gValue, v int32)
	gValueUnset        func(value *gValue)

	gApplicationRun  func(app uintptr, argc int32, argv uintptr) int32
	gApplicationQuit func(app uintptr)

	gtkApplicationNew           func(appID string, flags uint32) uintptr
	gtkApplicationWindowNew     func(app uintptr) uintptr
	gtkWindowSetTitle           func(win uintptr, title string)
	gtkWindowSetDefaultSize     func(win uintptr, w, h int32)
	gtkWindowSetChild           func(win, child uintptr)
	gtkWindowSetDefaultIconName func(name string)
	gtkWindowPresent            func(win uintptr)
	gtkWindowClose              func(win uintptr)
	gtkSettingsGetDefault       func() uintptr
	gtkGetMinorVersion          func() uint32
	gtkInterfaceColorSchemeType func() uintptr

	gtkDrawingAreaNew         func() uintptr
	gtkDrawingAreaSetDrawFunc func(area, drawFunc, userData, destroy uintptr)
	gtkWidgetSetSizeRequest   func(widget uintptr, w, h int32)
	gtkWidgetQueueDraw        func(widget uintptr)
	gtkWidgetAddController    func(widget, ctrl uintptr)
	gtkWidgetSetCursor        func(widget, cursor uintptr)

	gtkEventControllerMotionNew func() uintptr
	gtkGestureClickNew          func() uintptr
	gtkGestureSingleSetButton   func(gesture uintptr, button uint32)
	gtkEventControllerScrollNew func(flags uint32) uintptr
	gtkEventControllerScrollGet func(scroll uintptr) int32
	gtkEventControllerKeyNew    func() uintptr

	gdkCursorNewFromName func(name string, fallback uintptr) uintptr
	gdkKeyvalToUnicode   func(keyval uint32) uint32

	cairoSave                      func(cr uintptr)
	cairoRestore                   func(cr uintptr)
	cairoSetSourceRGBA             func(cr uintptr, r, g, b, a float64)
	cairoRectangle                 func(cr uintptr, x, y, w, h float64)
	cairoNewPath                   func(cr uintptr)
	cairoMoveTo                    func(cr uintptr, x, y float64)
	cairoLineTo                    func(cr uintptr, x, y float64)
	cairoArc                       func(cr uintptr, xc, yc, radius, a1, a2 float64)
	cairoClosePath                 func(cr uintptr)
	cairoFill                      func(cr uintptr)
	cairoClip                      func(cr uintptr)
	cairoTranslate                 func(cr uintptr, tx, ty float64)
	cairoScale                     func(cr uintptr, sx, sy float64)
	cairoSetSourceSurface          func(cr, surface uintptr, x, y float64)
	cairoGetSource                 func(cr uintptr) uintptr
	cairoPatternSetFilter          func(pattern uintptr, filter int32)
	cairoImageSurfaceCreateForData func(data *byte, format, w, h, stride int32) uintptr
	cairoSurfaceDestroy            func(surface uintptr)

	pangoCairoCreateLayout func(cr uintptr) uintptr
	pangoCairoUpdateLayout func(cr, layout uintptr)
	pangoCairoShowLayout   func(cr, layout uintptr)

	pangoFontDescNew             func() uintptr
	pangoFontDescFree            func(desc uintptr)
	pangoFontDescSetFamily       func(desc uintptr, family string)
	pangoFontDescSetWeight       func(desc uintptr, weight int32)
	pangoFontDescSetAbsoluteSize func(desc uintptr, size float64)

	pangoLayoutSetFontDesc            func(layout, desc uintptr)
	pangoLayoutSetText                func(layout uintptr, text string, length int32)
	pangoLayoutSetSingleParagraphMode func(layout uintptr, setting int32)
	pangoLayoutSetWidth               func(layout uintptr, width int32)
	pangoLayoutSetEllipsize           func(layout uintptr, mode int32)
	pangoLayoutSetAlignment           func(layout uintptr, align int32)
	pangoLayoutGetPixelSize           func(layout uintptr, w, h *int32)
}

var (
	libsOnce sync.Once
	libsInst *gtkLibs
	libsErr  error
)

func loadLibs() (*gtkLibs, error) {
	libsOnce.Do(func() {
		libsInst, libsErr = openLibs()
	})
	return libsInst, libsErr
}

func openLibs() (*gtkLibs, error) {
	l := &gtkLibs{}
	open := func(name string) (uintptr, error) {
		h, err := purego.Dlopen(name, purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err != nil {
			return 0, fmt.Errorf("dlopen %s: %w", name, err)
		}
		return h, nil
	}

	var err error
	if l.glib, err = open("libglib-2.0.so.0"); err != nil {
		return nil, err
	}
	if l.gobject, err = open("libgobject-2.0.so.0"); err != nil {
		return nil, err
	}
	if l.gio, err = open("libgio-2.0.so.0"); err != nil {
		return nil, err
	}
	if l.cairo, err = open("libcairo.so.2"); err != nil {
		return nil, err
	}
	if l.pango, err = open("libpango-1.0.so.0"); err != nil {
		return nil, err
	}
	if l.pangoCairo, err = open("libpangocairo-1.0.so.0"); err != nil {
		return nil, err
	}
	if l.gtk, err = open("libgtk-4.so.1"); err != nil {
		return nil, err
	}

	purego.RegisterLibFunc(&l.gMainContextInvoke, l.glib, "g_main_context_invoke")
	purego.RegisterLibFunc(&l.gSetPrgname, l.glib, "g_set_prgname")

	purego.RegisterLibFunc(&l.gSignalConnectData, l.gobject, "g_signal_connect_data")
	purego.RegisterLibFunc(&l.gObjectUnref, l.gobject, "g_object_unref")
	purego.RegisterLibFunc(&l.gObjectSetProperty, l.gobject, "g_object_set_property")
	purego.RegisterLibFunc(&l.gValueInit, l.gobject, "g_value_init")
	purego.RegisterLibFunc(&l.gValueSetBoolean, l.gobject, "g_value_set_boolean")
	purego.RegisterLibFunc(&l.gValueSetEnum, l.gobject, "g_value_set_enum")
	purego.RegisterLibFunc(&l.gValueUnset, l.gobject, "g_value_unset")

	purego.RegisterLibFunc(&l.gApplicationRun, l.gio, "g_application_run")
	purego.RegisterLibFunc(&l.gApplicationQuit, l.gio, "g_application_quit")

	purego.RegisterLibFunc(&l.gtkApplicationNew, l.gtk, "gtk_application_new")
	purego.RegisterLibFunc(&l.gtkApplicationWindowNew, l.gtk, "gtk_application_window_new")
	purego.RegisterLibFunc(&l.gtkWindowSetTitle, l.gtk, "gtk_window_set_title")
	purego.RegisterLibFunc(&l.gtkWindowSetDefaultSize, l.gtk, "gtk_window_set_default_size")
	purego.RegisterLibFunc(&l.gtkWindowSetChild, l.gtk, "gtk_window_set_child")
	purego.RegisterLibFunc(&l.gtkWindowSetDefaultIconName, l.gtk, "gtk_window_set_default_icon_name")
	purego.RegisterLibFunc(&l.gtkWindowPresent, l.gtk, "gtk_window_present")
	purego.RegisterLibFunc(&l.gtkWindowClose, l.gtk, "gtk_window_close")
	purego.RegisterLibFunc(&l.gtkSettingsGetDefault, l.gtk, "gtk_settings_get_default")
	purego.RegisterLibFunc(&l.gtkGetMinorVersion, l.gtk, "gtk_get_minor_version")
	if sym, err := purego.Dlsym(l.gtk, "gtk_interface_color_scheme_get_type"); err == nil && sym != 0 {
		purego.RegisterFunc(&l.gtkInterfaceColorSchemeType, sym)
	}

	purego.RegisterLibFunc(&l.gtkDrawingAreaNew, l.gtk, "gtk_drawing_area_new")
	purego.RegisterLibFunc(&l.gtkDrawingAreaSetDrawFunc, l.gtk, "gtk_drawing_area_set_draw_func")
	purego.RegisterLibFunc(&l.gtkWidgetSetSizeRequest, l.gtk, "gtk_widget_set_size_request")
	purego.RegisterLibFunc(&l.gtkWidgetQueueDraw, l.gtk, "gtk_widget_queue_draw")
	purego.RegisterLibFunc(&l.gtkWidgetAddController, l.gtk, "gtk_widget_add_controller")
	purego.RegisterLibFunc(&l.gtkWidgetSetCursor, l.gtk, "gtk_widget_set_cursor")

	purego.RegisterLibFunc(&l.gtkEventControllerMotionNew, l.gtk, "gtk_event_controller_motion_new")
	purego.RegisterLibFunc(&l.gtkGestureClickNew, l.gtk, "gtk_gesture_click_new")
	purego.RegisterLibFunc(&l.gtkGestureSingleSetButton, l.gtk, "gtk_gesture_single_set_button")
	purego.RegisterLibFunc(&l.gtkEventControllerScrollNew, l.gtk, "gtk_event_controller_scroll_new")
	if sym, err := purego.Dlsym(l.gtk, "gtk_event_controller_scroll_get_unit"); err == nil && sym != 0 {
		purego.RegisterFunc(&l.gtkEventControllerScrollGet, sym)
	}
	purego.RegisterLibFunc(&l.gtkEventControllerKeyNew, l.gtk, "gtk_event_controller_key_new")

	purego.RegisterLibFunc(&l.gdkCursorNewFromName, l.gtk, "gdk_cursor_new_from_name")
	purego.RegisterLibFunc(&l.gdkKeyvalToUnicode, l.gtk, "gdk_keyval_to_unicode")

	purego.RegisterLibFunc(&l.cairoSave, l.cairo, "cairo_save")
	purego.RegisterLibFunc(&l.cairoRestore, l.cairo, "cairo_restore")
	purego.RegisterLibFunc(&l.cairoSetSourceRGBA, l.cairo, "cairo_set_source_rgba")
	purego.RegisterLibFunc(&l.cairoRectangle, l.cairo, "cairo_rectangle")
	purego.RegisterLibFunc(&l.cairoNewPath, l.cairo, "cairo_new_path")
	purego.RegisterLibFunc(&l.cairoMoveTo, l.cairo, "cairo_move_to")
	purego.RegisterLibFunc(&l.cairoLineTo, l.cairo, "cairo_line_to")
	purego.RegisterLibFunc(&l.cairoArc, l.cairo, "cairo_arc")
	purego.RegisterLibFunc(&l.cairoClosePath, l.cairo, "cairo_close_path")
	purego.RegisterLibFunc(&l.cairoFill, l.cairo, "cairo_fill")
	purego.RegisterLibFunc(&l.cairoClip, l.cairo, "cairo_clip")
	purego.RegisterLibFunc(&l.cairoTranslate, l.cairo, "cairo_translate")
	purego.RegisterLibFunc(&l.cairoScale, l.cairo, "cairo_scale")
	purego.RegisterLibFunc(&l.cairoSetSourceSurface, l.cairo, "cairo_set_source_surface")
	purego.RegisterLibFunc(&l.cairoGetSource, l.cairo, "cairo_get_source")
	purego.RegisterLibFunc(&l.cairoPatternSetFilter, l.cairo, "cairo_pattern_set_filter")
	purego.RegisterLibFunc(&l.cairoImageSurfaceCreateForData, l.cairo, "cairo_image_surface_create_for_data")
	purego.RegisterLibFunc(&l.cairoSurfaceDestroy, l.cairo, "cairo_surface_destroy")

	purego.RegisterLibFunc(&l.pangoCairoCreateLayout, l.pangoCairo, "pango_cairo_create_layout")
	purego.RegisterLibFunc(&l.pangoCairoUpdateLayout, l.pangoCairo, "pango_cairo_update_layout")
	purego.RegisterLibFunc(&l.pangoCairoShowLayout, l.pangoCairo, "pango_cairo_show_layout")

	purego.RegisterLibFunc(&l.pangoFontDescNew, l.pango, "pango_font_description_new")
	purego.RegisterLibFunc(&l.pangoFontDescFree, l.pango, "pango_font_description_free")
	purego.RegisterLibFunc(&l.pangoFontDescSetFamily, l.pango, "pango_font_description_set_family")
	purego.RegisterLibFunc(&l.pangoFontDescSetWeight, l.pango, "pango_font_description_set_weight")
	purego.RegisterLibFunc(&l.pangoFontDescSetAbsoluteSize, l.pango, "pango_font_description_set_absolute_size")

	purego.RegisterLibFunc(&l.pangoLayoutSetFontDesc, l.pango, "pango_layout_set_font_description")
	purego.RegisterLibFunc(&l.pangoLayoutSetText, l.pango, "pango_layout_set_text")
	purego.RegisterLibFunc(&l.pangoLayoutSetSingleParagraphMode, l.pango, "pango_layout_set_single_paragraph_mode")
	purego.RegisterLibFunc(&l.pangoLayoutSetWidth, l.pango, "pango_layout_set_width")
	purego.RegisterLibFunc(&l.pangoLayoutSetEllipsize, l.pango, "pango_layout_set_ellipsize")
	purego.RegisterLibFunc(&l.pangoLayoutSetAlignment, l.pango, "pango_layout_set_alignment")
	purego.RegisterLibFunc(&l.pangoLayoutGetPixelSize, l.pango, "pango_layout_get_pixel_size")

	return l, nil
}
