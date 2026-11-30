package media

import "strings"

const (
	DefaultMaxRawBytes  = 5 * 1024 * 1024 // 5 MiB
	DefaultMaxDimension = 8192
	DefaultMaxPixels    = int64(36_000_000) // 36 MP
)

// Profile defines image processing constraints and WebP compression targets.
type Profile struct {
	Name            string
	MaxRawBytes     int
	MaxDimension    int
	MaxPixels       int64
	MaxDim          int
	TargetBytes     int
	MaxBytes        int
	InitialQuality  float32
	FallbackQuality float32
}

var (
	// ProfilePhoto is the default profile for task/meal photos (1080px, 150 KB target, 200 KB max).
	ProfilePhoto = Profile{
		Name:            "photo",
		MaxRawBytes:     DefaultMaxRawBytes,
		MaxDimension:    DefaultMaxDimension,
		MaxPixels:       DefaultMaxPixels,
		MaxDim:          1080,
		TargetBytes:     153_600,
		MaxBytes:        204_800,
		InitialQuality:  75,
		FallbackQuality: 68,
	}

	// ProfileFoto is an alias of ProfilePhoto using the Portuguese profile name.
	ProfileFoto = Profile{
		Name:            "foto",
		MaxRawBytes:     DefaultMaxRawBytes,
		MaxDimension:    DefaultMaxDimension,
		MaxPixels:       DefaultMaxPixels,
		MaxDim:          1080,
		TargetBytes:     153_600,
		MaxBytes:        204_800,
		InitialQuality:  75,
		FallbackQuality: 68,
	}

	// ProfileLabel is used for higher-detail documents/labels (1440px, 250 KB max).
	ProfileLabel = Profile{
		Name:            "label",
		MaxRawBytes:     DefaultMaxRawBytes,
		MaxDimension:    DefaultMaxDimension,
		MaxPixels:       DefaultMaxPixels,
		MaxDim:          1440,
		TargetBytes:     256_000,
		MaxBytes:        256_000,
		InitialQuality:  80,
		FallbackQuality: 68,
	}
)

// ProfileByName resolves a standard profile by name.
func ProfileByName(name string) (Profile, bool) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "photo", "meal":
		return ProfilePhoto, true
	case "foto":
		return ProfileFoto, true
	case "label", "doc":
		return ProfileLabel, true
	default:
		return Profile{}, false
	}
}
