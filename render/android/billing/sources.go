// Package billing embeds the opt-in Google Play Billing adapter.
package billing

import "embed"

//go:embed *.java
var Sources embed.FS
