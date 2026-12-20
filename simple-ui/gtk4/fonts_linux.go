//go:build linux

package gtk4

import (
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"github.com/dlcuy22/molow-simple/fonts"
	"github.com/ebitengine/purego"
)

const (
	fcMatchPattern = 0
	fcResultMatch  = 0
)

type fontFamilies struct {
	tab      string
	title    string
	artist   string
	small    string
	rowTitle string
}

func systemFigtreeFamilies() fontFamilies {
	const f = "Figtree, sans-serif"
	return fontFamilies{tab: f, title: f, artist: f, small: f, rowTitle: f}
}

func embeddedFigtreeFamilies() fontFamilies {
	const (
		base     = "Figtree, sans-serif"
		medium   = "Figtree Medium, sans-serif"
		semiBold = "Figtree SemiBold, sans-serif"
	)
	return fontFamilies{
		tab:      semiBold,
		title:    base,
		artist:   medium,
		small:    medium,
		rowTitle: semiBold,
	}
}

func fallbackSansFamilies() fontFamilies {
	const f = "sans-serif"
	return fontFamilies{tab: f, title: f, artist: f, small: f, rowTitle: f}
}

type fontconfigAPI struct {
	getCurrent        func() uintptr
	initLoad          func() uintptr
	appFontAddFile    func(cfg uintptr, file string) int32
	configSubstitute  func(cfg, pat uintptr, kind int32) int32
	defaultSubstitute func(pat uintptr)
	fontMatch         func(cfg, pat uintptr, res *int32) uintptr
	patternCreate     func() uintptr
	patternDestroy    func(pat uintptr)
	patternAddString  func(pat uintptr, obj, val string) int32
	patternGetString  func(pat uintptr, obj string, n int32, out **byte) int32
}

func openFontconfig() (*fontconfigAPI, error) {
	h, err := purego.Dlopen("libfontconfig.so.1", purego.RTLD_NOW|purego.RTLD_GLOBAL)
	if err != nil {
		return nil, err
	}
	fc := &fontconfigAPI{}
	purego.RegisterLibFunc(&fc.getCurrent, h, "FcConfigGetCurrent")
	purego.RegisterLibFunc(&fc.initLoad, h, "FcInitLoadConfigAndFonts")
	purego.RegisterLibFunc(&fc.appFontAddFile, h, "FcConfigAppFontAddFile")
	purego.RegisterLibFunc(&fc.configSubstitute, h, "FcConfigSubstitute")
	purego.RegisterLibFunc(&fc.defaultSubstitute, h, "FcDefaultSubstitute")
	purego.RegisterLibFunc(&fc.fontMatch, h, "FcFontMatch")
	purego.RegisterLibFunc(&fc.patternCreate, h, "FcPatternCreate")
	purego.RegisterLibFunc(&fc.patternDestroy, h, "FcPatternDestroy")
	purego.RegisterLibFunc(&fc.patternAddString, h, "FcPatternAddString")
	purego.RegisterLibFunc(&fc.patternGetString, h, "FcPatternGetString")
	return fc, nil
}

func (fc *fontconfigAPI) currentConfig() uintptr {
	cfg := fc.getCurrent()
	if cfg == 0 {
		cfg = fc.initLoad()
	}
	return cfg
}

func (fc *fontconfigAPI) hasSystemFamily(cfg uintptr, name string) bool {
	if cfg == 0 {
		return false
	}
	pat := fc.patternCreate()
	if pat == 0 {
		return false
	}
	defer fc.patternDestroy(pat)

	fc.patternAddString(pat, "family", name)
	fc.configSubstitute(cfg, pat, fcMatchPattern)
	fc.defaultSubstitute(pat)

	var res int32
	match := fc.fontMatch(cfg, pat, &res)
	if match == 0 {
		return false
	}
	defer fc.patternDestroy(match)

	if res != fcResultMatch {
		return false
	}
	for i := int32(0); ; i++ {
		var raw *byte
		if fc.patternGetString(match, "family", i, &raw) != fcResultMatch || raw == nil {
			break
		}
		if strings.EqualFold(goCString(raw), name) {
			return true
		}
	}
	return false
}

func goCString(p *byte) string {
	if p == nil {
		return ""
	}
	n := 0
	for *(*byte)(unsafe.Add(unsafe.Pointer(p), n)) != 0 {
		n++
	}
	return string(unsafe.Slice(p, n))
}

func resolveFigtreeFonts() (fontFamilies, func()) {
	noop := func() {}
	fc, err := openFontconfig()
	if err != nil {
		return fallbackSansFamilies(), noop
	}
	cfg := fc.currentConfig()
	if cfg == 0 {
		return fallbackSansFamilies(), noop
	}
	if fc.hasSystemFamily(cfg, "Figtree") {
		return systemFigtreeFamilies(), noop
	}

	dir, err := os.MkdirTemp("", "molow-simple-fonts-*")
	if err != nil {
		return fallbackSansFamilies(), noop
	}
	cleanup := func() { _ = os.RemoveAll(dir) }

	files := []struct {
		name string
		data []byte
	}{
		{"figtree-400.ttf", fonts.Regular},
		{"figtree-500.ttf", fonts.Medium},
		{"figtree-600.ttf", fonts.SemiBold},
		{"figtree-700.ttf", fonts.Bold},
	}
	loaded := 0
	for _, f := range files {
		path := filepath.Join(dir, f.name)
		if err := os.WriteFile(path, f.data, 0o600); err != nil {
			continue
		}
		if fc.appFontAddFile(cfg, path) != 0 {
			loaded++
		}
	}
	if loaded == 0 {
		cleanup()
		return fallbackSansFamilies(), noop
	}
	return embeddedFigtreeFamilies(), cleanup
}
