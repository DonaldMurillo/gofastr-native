package provision

import (
	"encoding/xml"
	"strings"
)

func XmlEscapeString(v string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(v))
	return b.String()
}
