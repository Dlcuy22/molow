package backend

// Version is the application's semantic version. It is the source of truth for
// release builds: build/config.yml repeats it for the packagers, and each git
// tag marks a release, so the two must move together.
const Version = "0.10.0"

// BuildVersion is the full version stamped at build time (for example
// "0.10.0-dev.42"), set by CI via -ldflags -X. It stays empty in local and
// dev builds, where EffectiveVersion falls back to Version and the updater
// stays off.
var BuildVersion string

// BuildCommit is the full commit SHA stamped alongside BuildVersion.
var BuildCommit string

// EffectiveVersion returns the running build's version identity.
func EffectiveVersion() string {
	if BuildVersion != "" {
		return BuildVersion
	}

	return Version
}
