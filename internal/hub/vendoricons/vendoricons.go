// Package vendoricons holds the vendor icons the Nodes app shows: NeDi's img/oui set,
// named by the codes oui.IconCode returns (ubi.png, cis.png...).
package vendoricons

import "embed"

//go:embed oui/*.png
var FS embed.FS
