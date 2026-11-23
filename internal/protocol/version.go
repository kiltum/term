package protocol

import (
	"fmt"
	"slices"
	"strings"
)

// Protocol versions implemented by this package.
const (
	// MajorVersion is the incompatible-framing version. Peers must agree on
	// the major version to connect.
	MajorVersion uint16 = 1
	// MinorVersion is the newest additive version implemented here.
	MinorVersion uint16 = 4
)

// Feature names from the baseline registry in docs/design/CORE-PROTOCOL.md. An
// unknown name is never an error; it is simply absent from the negotiated set.
const (
	// FeatureObserverClient marks support for observer attach mode.
	FeatureObserverClient = "observer-client"
	// FeatureSessionConfig marks CreateSessionEx: per-session worker config.
	// Version 2 adds GET_SESSION_CONFIG/SESSION_CONFIG so clients and agents
	// read the resolved config instead of re-parsing a config file.
	FeatureSessionConfig = "session-config"
	// FeatureInlineImages marks EventImage inline-image payloads.
	FeatureInlineImages = "inline-images"
	// FeatureSessionMetadata marks session titles, directories, previews and
	// display-name changes: LIST_SESSION_META, SESSION_META_LIST,
	// SESSION_RENAMED and RENAME_SESSION.
	FeatureSessionMetadata = "session-metadata"
	// FeatureProgramStatus marks OSC 7501 program-status events and listings.
	FeatureProgramStatus = "program-status"
	// FeatureSessionDelete gates DELETE_SESSION, the force-kill used by the
	// session picker. It removes a session and its processes even when another
	// client controls it.
	FeatureSessionDelete = "session-delete"
	// FeatureSharedSession gates shared attachments: multiple input-capable
	// clients per session, AttachInput/AttachInteractive modes and per-client
	// view state. See ADR 0021.
	FeatureSharedSession = "shared-session"
	// FeatureCoreHandoff gates graceful core handoff: handoff control messages
	// and worker quiesce/adopt (ADR 0020).
	FeatureCoreHandoff = "core-handoff"
	// FeatureAgentStatus marks support for agent status fields and events.
	FeatureAgentStatus = "agent-status"
	// FeatureFileTransfer marks support for transfer commands and data frames.
	FeatureFileTransfer = "file-transfer"
	// FeatureRemoteAttach marks support for an authenticated remote handshake.
	FeatureRemoteAttach = "remote-attach"
)

// Default limits advertised by a peer that has no reason to choose others.
const (
	// defaultMaxRowsPerFrame bounds row blocks in a snapshot frame.
	defaultMaxRowsPerFrame uint16 = 64
	// defaultMaxSnapshotBytes bounds a complete pane snapshot across frames.
	defaultMaxSnapshotBytes uint32 = 64 << 20
	// defaultMaxImageBytes matches the inline-image cap used by vt.
	defaultMaxImageBytes uint32 = 32 << 20
)

// Feature is one named capability with an additive version. A feature name
// identifies a contract; an incompatible change uses a new name or a new major
// version.
type Feature struct {
	// Name is the lowercase kebab-case feature name.
	Name string
	// Version is the additive version of the named contract.
	Version uint16
}

// Limits describes what a peer can receive. Each side sends its own limits in
// the handshake and must respect the values the peer sent.
type Limits struct {
	// MaxFrame is the largest accepted frame payload_len, including the
	// four-byte type header.
	MaxFrame uint32
	// MaxRowsPerFrame is the largest row block a snapshot frame may carry.
	MaxRowsPerFrame uint16
	// MaxSnapshotBytes bounds a complete pane snapshot across frames.
	MaxSnapshotBytes uint32
	// MaxImageBytes bounds one inline image payload.
	MaxImageBytes uint32
	// ImageFormats is a bit set of accepted image formats; zero means the
	// protocol baseline only.
	ImageFormats uint32
}

// DefaultLimits returns the limits this package advertises unless a caller
// chooses otherwise.
func DefaultLimits() Limits {
	return Limits{
		MaxFrame:         MaxFrame,
		MaxRowsPerFrame:  defaultMaxRowsPerFrame,
		MaxSnapshotBytes: defaultMaxSnapshotBytes,
		MaxImageBytes:    defaultMaxImageBytes,
		ImageFormats:     0,
	}
}

// Advertisement is one peer's version and feature list, the input to
// [Negotiate]. [Hello] and [HelloOK] both convert to it.
type Advertisement struct {
	// Major is the peer's protocol major version.
	Major uint16
	// Minor is the peer's protocol minor version.
	Minor uint16
	// Features is the peer's advertised feature list. Unknown names are
	// ignored during negotiation.
	Features []Feature
}

// Negotiated is the common protocol version and feature intersection produced
// by [Negotiate]. Features is sorted by name for deterministic output.
type Negotiated struct {
	// Major is the shared major version.
	Major uint16
	// Minor is the lower of the two advertised minor versions.
	Minor uint16
	// Features holds every name both peers advertised, with the lower of the
	// two versions.
	Features []Feature
}

// Negotiate computes the common protocol version and the feature intersection
// for a client and a core. The major versions must match; otherwise the
// returned error wraps [ErrMajorMismatch]. The effective minor is informational:
// optional behavior is gated by the returned feature set, not by the minor.
//
// Unknown feature names are ignored. When a peer advertises the same name more
// than once, the lowest version wins.
func Negotiate(client, core Advertisement) (Negotiated, error) {
	if client.Major != core.Major {
		return Negotiated{}, fmt.Errorf("%w: client major %d, core major %d", ErrMajorMismatch, client.Major, core.Major)
	}

	minor := client.Minor
	if core.Minor < minor {
		minor = core.Minor
	}

	clientFeatures := foldFeatures(client.Features)
	coreFeatures := foldFeatures(core.Features)

	common := make([]Feature, 0, len(clientFeatures))
	for name, version := range clientFeatures {
		peerVersion, ok := coreFeatures[name]
		if !ok {
			continue
		}
		if peerVersion < version {
			version = peerVersion
		}
		common = append(common, Feature{Name: name, Version: version})
	}
	slices.SortFunc(common, func(a, b Feature) int {
		return strings.Compare(a.Name, b.Name)
	})

	return Negotiated{Major: client.Major, Minor: minor, Features: common}, nil
}

// Has reports whether the negotiated feature set contains name.
func (n Negotiated) Has(name string) bool {
	_, ok := n.FeatureVersion(name)
	return ok
}

// FeatureVersion returns the negotiated version of name and whether the feature
// was agreed.
func (n Negotiated) FeatureVersion(name string) (uint16, bool) {
	for _, feature := range n.Features {
		if feature.Name == name {
			return feature.Version, true
		}
	}
	return 0, false
}

// Advertisement returns the handshake fields used for negotiation.
func (h *Hello) Advertisement() Advertisement {
	return Advertisement{Major: h.Major, Minor: h.Minor, Features: h.Features}
}

// Advertisement returns the handshake fields used for negotiation.
func (h *HelloOK) Advertisement() Advertisement {
	return Advertisement{Major: h.Major, Minor: h.Minor, Features: h.Features}
}

// foldFeatures maps each advertised name to its lowest version. Empty names are
// ignored; a decoded handshake rejects them, but the helper is also reachable
// from hand-built values.
func foldFeatures(features []Feature) map[string]uint16 {
	folded := make(map[string]uint16, len(features))
	for _, feature := range features {
		if feature.Name == "" {
			continue
		}
		if version, ok := folded[feature.Name]; !ok || feature.Version < version {
			folded[feature.Name] = feature.Version
		}
	}
	return folded
}
