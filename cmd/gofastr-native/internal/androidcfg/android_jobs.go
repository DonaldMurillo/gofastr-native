package androidcfg

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"strings"

	"github.com/DonaldMurillo/gofastr-native/device/jobs"
)

type AndroidJobDeclaration struct {
	Name jobs.Name
	ID   int
}

func ParseAndroidBackgroundJobs(value string) ([]AndroidJobDeclaration, error) {
	if value == "" {
		return nil, nil
	}
	const maxJobs = 32
	names := strings.SplitN(value, ",", maxJobs+1)
	if len(names) > maxJobs {
		return nil, fmt.Errorf("--android-background-jobs accepts up to %d names", maxJobs)
	}
	var declarations []AndroidJobDeclaration
	owners := make(map[int]jobs.Name, len(names))
	for _, part := range names {
		name := jobs.Name(strings.TrimSpace(part))
		if err := name.Validate(); err != nil {
			return nil, fmt.Errorf("--android-background-jobs: %w", err)
		}
		// Reserve a positive range that excludes the legacy refresh job ID.
		// IDs stay stable across list reordering and app updates.
		hash := sha256.Sum256([]byte(name))
		id := int(binary.BigEndian.Uint32(hash[:4])&0x1fffffff | 0x40000000)
		if previous, exists := owners[id]; exists {
			if name == previous {
				return nil, fmt.Errorf("--android-background-jobs repeats %q", name)
			}
			return nil, fmt.Errorf("--android-background-jobs: %q and %q have the same Android job ID", previous, name)
		}
		owners[id] = name
		declarations = append(declarations, AndroidJobDeclaration{Name: name, ID: id})
	}
	return declarations, nil
}
