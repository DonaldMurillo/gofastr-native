package windows

import (
	"bytes"
	"encoding/binary"
	"fmt"
)

// Manifest is the application manifest the renderer needs: common
// controls version 6 (visual styles, list view empty markup) and
// per-monitor DPI awareness. cmd/gofastr-native links it into the
// executable as a resource.
const Manifest = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<assembly xmlns="urn:schemas-microsoft-com:asm.v1" manifestVersion="1.0" xmlns:asmv3="urn:schemas-microsoft-com:asm.v3">
  <dependency>
    <dependentAssembly>
      <assemblyIdentity type="win32" name="Microsoft.Windows.Common-Controls" version="6.0.0.0" processorArchitecture="*" publicKeyToken="6595b64144ccf1df" language="*"/>
    </dependentAssembly>
  </dependency>
  <asmv3:application>
    <asmv3:windowsSettings>
      <dpiAware xmlns="http://schemas.microsoft.com/SMI/2005/WindowsSettings">true/pm</dpiAware>
      <dpiAwareness xmlns="http://schemas.microsoft.com/SMI/2016/WindowsSettings">PerMonitorV2, PerMonitor</dpiAwareness>
    </asmv3:windowsSettings>
  </asmv3:application>
  <trustInfo xmlns="urn:schemas-microsoft-com:asm.v3">
    <security>
      <requestedPrivileges>
        <requestedExecutionLevel level="asInvoker" uiAccess="false"/>
      </requestedPrivileges>
    </security>
  </trustInfo>
  <compatibility xmlns="urn:schemas-microsoft-com:compatibility.v1">
    <application>
      <supportedOS Id="{8e0f7a12-bfb3-4fe8-b9a5-48fd50a15a9a}"/>
    </application>
  </compatibility>
</assembly>
`

// COFF machine types and the relocation each uses for an image-relative
// 32-bit address.
var coffMachines = map[string]struct {
	machine, relocation uint16
}{
	"386":   {0x014c, 0x0007}, // IMAGE_REL_I386_DIR32NB
	"amd64": {0x8664, 0x0003}, // IMAGE_REL_AMD64_ADDR32NB
	"arm64": {0xaa64, 0x0002}, // IMAGE_REL_ARM64_ADDR32NB
}

// ManifestResource returns a COFF object (a .syso file for the Go linker)
// holding manifest as resource RT_MANIFEST, ID 1, for goarch.
func ManifestResource(goarch string, manifest []byte) ([]byte, error) {
	target, ok := coffMachines[goarch]
	if !ok {
		return nil, fmt.Errorf("no Windows resource format for GOARCH=%s", goarch)
	}
	const (
		rtManifest  = 24
		manifestID  = 1
		languageUS  = 0x0409
		subdirFlag  = 0x80000000
		dataEntryAt = 72
		dataAt      = 88
	)
	// The .rsrc section: three one-entry directories (type, name, language),
	// one data entry, then the manifest bytes.
	var section bytes.Buffer
	directory := func(id, target uint32) {
		// Characteristics, TimeDateStamp, Major/MinorVersion, 0 named and 1 ID entry.
		write(&section, uint32(0), uint32(0), uint16(0), uint16(0), uint16(0), uint16(1))
		write(&section, id, target)
	}
	directory(rtManifest, subdirFlag|24)
	directory(manifestID, subdirFlag|48)
	directory(languageUS, dataEntryAt)
	// OffsetToData is image-relative; the relocation adds the section's
	// address to the offset written here.
	write(&section, uint32(dataAt), uint32(len(manifest)), uint32(0), uint32(0))
	section.Write(manifest)
	for section.Len()%8 != 0 {
		section.WriteByte(0)
	}

	const fileHeader, sectionHeader, relocationSize = 20, 40, 10
	raw := uint32(fileHeader + sectionHeader)
	relocations := raw + uint32(section.Len())
	symbols := relocations + relocationSize
	var out bytes.Buffer
	write(&out, target.machine, uint16(1), uint32(0), symbols, uint32(1), uint16(0), uint16(0))
	write(&out, [8]byte{'.', 'r', 's', 'r', 'c'}, uint32(0), uint32(0), uint32(section.Len()), raw, relocations, uint32(0), uint16(1), uint16(0), uint32(0x40000040)) // INITIALIZED_DATA | MEM_READ
	out.Write(section.Bytes())
	write(&out, uint32(dataEntryAt), uint32(0), target.relocation)
	// Symbol 0: the section itself, static, in section 1.
	write(&out, [8]byte{'.', 'r', 's', 'r', 'c'}, uint32(0), int16(1), uint16(0), uint8(3), uint8(0))
	write(&out, uint32(4)) // empty string table
	return out.Bytes(), nil
}

func write(buffer *bytes.Buffer, values ...any) {
	for _, value := range values {
		_ = binary.Write(buffer, binary.LittleEndian, value)
	}
}
