// Package version holds gosqlpackage's version metadata, never hand-edited.
// It is set by -ldflags -X (scripts/build.sh, from the git tag); without that it
// comes from the build information the toolchain embeds.
package version

import "runtime/debug"

var Version = "(devel)"

func init() {
	if info, ok := debug.ReadBuildInfo(); ok && Version == "(devel)" && info.Main.Version != "" {
		Version = info.Main.Version
	}
}
