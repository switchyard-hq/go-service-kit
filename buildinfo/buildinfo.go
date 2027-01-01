// Package buildinfo tells which build of a service is running.
package buildinfo

import "runtime/debug"

// unknown is the version of a binary built outside a checkout, as tests are.
const unknown = "dev"

// Version is the VCS revision the binary was built from, or "dev".
func Version() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return unknown
	}
	return revision(info.Settings)
}

func revision(settings []debug.BuildSetting) string {
	for _, setting := range settings {
		if setting.Key == "vcs.revision" {
			return setting.Value
		}
	}
	return unknown
}
