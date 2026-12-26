// Package beszel provides core application constants and version information
// which are used throughout the application.
package beszel

import "github.com/blang/semver"

const (
	// Version is the current version of the application. Songololo (fork) releases are
	// numbered on from the Beszel code they are based on; hub and agent share the number,
	// and the hub's feature checks (MinVersion* below) compare against it.
	Version = "0.56.1"
	// AppName is the name of the application.
	AppName = "beszel"
)

// MinVersionCbor is the minimum supported version for CBOR compatibility.
var MinVersionCbor = semver.MustParse("0.12.0")

// MinVersionAgentResponse is the minimum supported version for AgentResponse compatibility.
var MinVersionAgentResponse = semver.MustParse("0.13.0")

// MinVersionZfsData is the minimum agent version that supports ZFS detail requests.
var MinVersionZfsData = semver.MustParse("0.18.9")

// MinVersionNetworkMonitors is the minimum agent version that supports network monitor sync.
var MinVersionNetworkMonitors = semver.MustParse("0.20.0")

// MinVersionMonitorIPVersion is the minimum agent version that honors a monitor's IP version.
var MinVersionMonitorIPVersion = semver.MustParse("0.22.0")

// MinVersionMqtt is the first agent that probes MQTT brokers (fork addition).
var MinVersionMqtt = semver.MustParse("0.29.0")

// MinVersionSpeedtest is the first agent that runs internet speed tests (fork addition).
var MinVersionSpeedtest = semver.MustParse("0.30.0")

// MinVersionTrace is the first agent that traces routes with trippy (fork addition).
var MinVersionTrace = semver.MustParse("0.46.0")

// MinVersionPing is the first agent with the continuous ping (fork addition).
var MinVersionPing = semver.MustParse("0.47.0")

// MinVersionPerf is the first agent with the performance test (fork addition).
var MinVersionPerf = semver.MustParse("0.48.0")

// MinVersionRoutes is the first agent that reads routing tables (fork addition).
var MinVersionRoutes = semver.MustParse("0.49.0")

// MinVersionPublicIP is the first agent that looks up its public address (fork addition).
var MinVersionPublicIP = semver.MustParse("0.51.0")

// MinVersionCameras is the first agent that reads cameras for the IOT app (fork addition).
var MinVersionCameras = semver.MustParse("0.43.0")
