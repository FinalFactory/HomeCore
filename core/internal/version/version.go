// Package version holds the Core release identifier reported by the API.
package version

// AppVersion is the Core release. Release builds may override it at link time:
//
//	go build -ldflags "-X github.com/homecore/homecore/core/internal/version.AppVersion=1.2.3"
var AppVersion = "0.3.2"
