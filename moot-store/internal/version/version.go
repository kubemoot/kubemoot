// Package version holds the build's version. The release workflow stamps it at
// link time from the git tag; the file holds no version of its own.
package version

// Version is the build version; "dev" outside a release build.
var Version = "dev"
