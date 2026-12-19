package apphost

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"

	"github.com/apv022/sol/sdk/go/sol"
)

// LoadBundleManifest applies the same capability defaults during review,
// installation and restart. Only exact legacy manifests inherit paired_ui.
// This does not establish release provenance or trust in a publisher.
func LoadBundleManifest(dir string) (*sol.Manifest, error) {
	raw, err := os.ReadFile(filepath.Join(dir, "app.json"))
	if err != nil {
		return nil, err
	}
	m, err := sol.ParseManifest(raw)
	if err == nil && legacyPairedUI[fmt.Sprintf("%x", sha256.Sum256(raw))] {
		m.PairedUI = true
	}
	return m, err
}

// Gitbox 0.3.0 and earlier 0.2.0 manifests already supported before the
// capability existed. Do not extend this list for new packages.
var legacyPairedUI = map[string]bool{
	"18282a5f40f64d55ec17f51ea1dd2e3903b77ae5e52dd9410773d865ca2bd9aa": true, // e8eb5cf
	"17f9c425368741a489bf4e9854c9c2a61bce4964071c4b7d581f98befb00bc9c": true, // 2ed5911
	"ba20b285c870aa4ddd8ab906768bb9732fc2fd7c92b03d0c32d202a469a2d491": true, // 981dd92
	"e40323550ea241b46cd955378cc0cdb63663b2e9acc04831f5c2892292d407c2": true, // e0281ac
	"f62876f746c4d273ba56faf06ccc73b87a916380634985229fbe82a9f41b3fd5": true, // 981c42f
	"ed6a1b31f4cdcebfc18379f942cefb2af46db73010441524160323402fb5ff53": true, // b4ec902
	"31d19d672a7f2108cc775424303cc8272fd7e9a630e22263b9f725c331aab56a": true, // 60750e9
	"add7f73c988bcaa5e5b9274b11e28fa591d60d875f69e33ea38f7e5d279680d5": true, // cf00c99
}
