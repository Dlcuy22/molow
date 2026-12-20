//go:build linux

package gtk4

import (
	"encoding/binary"
	"image"
	"image/color"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/dlcuy22/molow-simple/core"
	"github.com/dlcuy22/molow-simple/fonts"
	"github.com/ebitengine/purego"
)

func TestEncodeARGB32PremultipliedAndCropped(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 4, 2))
	for y := range 2 {
		for x := range 4 {
			img.SetNRGBA(x, y, color.NRGBA{R: 0x10, G: 0x20, B: 0x30, A: 0xff})
		}
	}
	// Center square crop of 4x2 selects columns 1..2.
	img.SetNRGBA(1, 0, color.NRGBA{R: 0xff, G: 0x80, B: 0x00, A: 0x80})

	pix, w, h := encodeARGB32(img)
	if w != 2 || h != 2 {
		t.Fatalf("got dimensions %dx%d, want 2x2", w, h)
	}
	if len(pix) != 2*2*4 {
		t.Fatalf("got len %d, want 16", len(pix))
	}

	got := binary.NativeEndian.Uint32(pix[:4])
	r, g, b, a := img.At(1, 0).RGBA()
	want := (a>>8)<<24 | (r>>8)<<16 | (g>>8)<<8 | (b >> 8)
	if got != want {
		t.Fatalf("pixel (0,0) = 0x%08x, want 0x%08x", got, want)
	}

	if emptyPix, ew, eh := encodeARGB32(nil); emptyPix != nil || ew != 0 || eh != 0 {
		t.Fatalf("expected empty output for nil image, got len=%d %dx%d", len(emptyPix), ew, eh)
	}
}

func TestScrollDeltaNotches(t *testing.T) {
	if got := scrollDeltaNotches(1.0, gtkScrollUnitWheel); got != -1.0 {
		t.Fatalf("wheel down = %v, want -1.0", got)
	}
	if got := scrollDeltaNotches(-2.0, gtkScrollUnitWheel); got != 2.0 {
		t.Fatalf("wheel up = %v, want 2.0", got)
	}
	if got := scrollDeltaNotches(48.0, gdkScrollUnitSurface); math.Abs(got+1.0) > 1e-9 {
		t.Fatalf("surface scroll down 48px = %v, want -1.0", got)
	}
}

func TestMapKeyvalAndModifiers(t *testing.T) {
	cases := []struct {
		keyval uint32
		want   core.Key
		ok     bool
	}{
		{gdkKeyLeft, core.KeySeekBack, true},
		{gdkKeyRight, core.KeySeekForward, true},
		{gdkKeyUp, core.KeyVolumeUp, true},
		{gdkKeyDown, core.KeyVolumeDown, true},
		{0x020, 0, false},
	}
	for _, tc := range cases {
		got, ok := mapKeyval(tc.keyval)
		if ok != tc.ok || got != tc.want {
			t.Fatalf("mapKeyval(0x%x) = (%v, %v), want (%v, %v)", tc.keyval, got, ok, tc.want, tc.ok)
		}
	}

	if hasCommandModifier(0) {
		t.Fatal("expected no command modifier for state 0")
	}
	for _, mod := range []uint32{gdkModifierControl, gdkModifierAlt, gdkModifierSuper, gdkModifierMeta} {
		if !hasCommandModifier(mod) {
			t.Fatalf("expected command modifier for mask 0x%x", mod)
		}
	}
}

func TestResolveFigtreeAndEmbeddedAppFonts(t *testing.T) {
	families, cleanup := resolveFigtreeFonts()
	defer cleanup()
	if families.title != "Figtree, sans-serif" {
		t.Fatalf("got title family %q, want %q", families.title, "Figtree, sans-serif")
	}

	fc, err := openFontconfig()
	if err != nil {
		t.Fatalf("openFontconfig: %v", err)
	}
	h, err := purego.Dlopen("libfontconfig.so.1", purego.RTLD_NOW|purego.RTLD_GLOBAL)
	if err != nil {
		t.Fatalf("dlopen fontconfig: %v", err)
	}
	var configCreate func() uintptr
	var configDestroy func(uintptr)
	purego.RegisterLibFunc(&configCreate, h, "FcConfigCreate")
	purego.RegisterLibFunc(&configDestroy, h, "FcConfigDestroy")

	// Empty FcConfig has no system fonts, exercising the embedded TTF path.
	cfg := configCreate()
	if cfg == 0 {
		t.Fatal("FcConfigCreate returned nil")
	}
	defer configDestroy(cfg)

	if fc.hasSystemFamily(cfg, "Figtree") {
		t.Fatal("empty FcConfig unexpectedly reported system Figtree")
	}

	dir := t.TempDir()
	for i, data := range fonts.All() {
		p := filepath.Join(dir, "figtree-"+string(rune('0'+i))+".ttf")
		if err := os.WriteFile(p, data, 0o600); err != nil {
			t.Fatal(err)
		}
		if fc.appFontAddFile(cfg, p) == 0 {
			t.Fatalf("FcConfigAppFontAddFile failed for %s", p)
		}
	}

	for _, name := range []string{"Figtree", "Figtree Medium", "Figtree SemiBold"} {
		if !fc.hasSystemFamily(cfg, name) {
			t.Fatalf("embedded Figtree family %q not found in isolated FcConfig", name)
		}
	}
}
