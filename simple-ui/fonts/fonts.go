// Package fonts embeds static Figtree TrueType faces (400, 500, 600, 700)
// as a fallback when Figtree is not installed on the host system.
package fonts

import _ "embed"

// Regular, Medium, SemiBold, and Bold hold static Figtree Latin TTF data.
var (
	//go:embed figtree-400.ttf
	Regular []byte
	//go:embed figtree-500.ttf
	Medium []byte
	//go:embed figtree-600.ttf
	SemiBold []byte
	//go:embed figtree-700.ttf
	Bold []byte
)

// All returns the embedded Figtree TTF byte slices in weight order.
func All() [][]byte {
	return [][]byte{Regular, Medium, SemiBold, Bold}
}
