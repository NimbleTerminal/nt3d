// Copyright (c) 2026 Neomantra Corp.

package nt3dcamspec

import (
	_ "embed"
	"time"
)

// SchemaVersion is the supported camera_path specification version.
const SchemaVersion = 1

// MaxSpecBytes bounds a document's size (1 MiB), so that an untrusted one
// cannot exhaust memory.
const MaxSpecBytes = 1 << 20

// SchemaJSON holds the canonical Draft 2020-12 JSON Schema for camera_path v1.
//
//go:embed ntcamera.schema.json
var SchemaJSON []byte

// Duration represents a non-negative duration encoded as either a
// Go duration string ("12s", "500ms") or numeric seconds (12.0).
type Duration time.Duration

// EaseSpec represents an easing curve encoded as either a named preset string
// ("linear", "ease-in-out", "hold", ...) or a 4-element CSS cubic-bezier array
// [x1, y1, x2, y2].
type EaseSpec struct {
	Name   string      // Preset name when Bezier == nil.
	Bezier *[4]float64 // [x1, y1, x2, y2] when custom cubic-bezier is used.
}

// Document wraps a top-level `camera_path:` root object.
type Document struct {
	CameraPath CameraPath `json:"camera_path"`
}

// CameraPath is the serializable v1 representation of a declarative camera path.
// Angles (Roll, Lens.Fov) are in degrees; distances and positions are in meters.
type CameraPath struct {
	Version  int            `json:"version"`
	Name     string         `json:"name,omitempty"`
	Frame    string         `json:"frame,omitempty"`
	Origin   *GeoOriginSpec `json:"origin,omitempty"`
	Up       *[3]float64    `json:"up,omitempty"`
	Duration Duration       `json:"duration"`
	Loop     string         `json:"loop,omitempty"`
	Position PositionSpec   `json:"position"`
	Timing   *TimingSpec    `json:"timing,omitempty"`
	Look     []LookSpec     `json:"look,omitempty"`
	Roll     []ScalarKey    `json:"roll,omitempty"`
	Lens     *LensSpec      `json:"lens,omitempty"`
	Markers  []MarkerSpec   `json:"markers,omitempty"`
}

// GeoOriginSpec anchors an "enu" frame in WGS84 degrees and meters.
type GeoOriginSpec struct {
	Lat float64 `json:"lat"`
	Lon float64 `json:"lon"`
	Alt float64 `json:"alt,omitempty"`
}

// BezierKnotSpec describes one cubic Bezier anchor with either world-space
// handles (In, Out) or Hermite tangents (TangentIn, TangentOut).
type BezierKnotSpec struct {
	P          [3]float64  `json:"p"`
	In         *[3]float64 `json:"in,omitempty"`
	Out        *[3]float64 `json:"out,omitempty"`
	TangentIn  *[3]float64 `json:"tangent_in,omitempty"`
	TangentOut *[3]float64 `json:"tangent_out,omitempty"`
}

// PositionSpec describes the spatial curve in a CameraPath document.
type PositionSpec struct {
	Interp  string           `json:"interp,omitempty"`
	Closed  bool             `json:"closed,omitempty"`
	Points  [][3]float64     `json:"points,omitempty"`
	Knots   []BezierKnotSpec `json:"knots,omitempty"`
	Samples []any            `json:"samples,omitempty"` // Reserved for v2 GNSS/IMU poses.
}

// TimingSegmentSpec describes one segment in the timing track (`t -> s in [0,1]`).
type TimingSegmentSpec struct {
	To   float64   `json:"to"`
	Over Duration  `json:"over"`
	Ease *EaseSpec `json:"ease,omitempty"`
}

// TimingSpec accepts either a bare list of segments (`timing: [...]`) or an
// object `{start, segments}` in JSON. Without segments the path goes from Start
// to its end at constant speed.
type TimingSpec struct {
	Start    float64             `json:"start,omitempty"`
	Segments []TimingSegmentSpec `json:"segments,omitempty"`
}

// ScalarKey is a `{t, v, ease}` scalar keyframe in spec units (degrees for
// angles, meters for focus distance, millimeters for focal length).
type ScalarKey struct {
	T    Duration  `json:"t"`
	V    float64   `json:"v"`
	Ease *EaseSpec `json:"ease,omitempty"`
}

// QuatKey is a `{t, q: [x, y, z, w], ease}` quaternion keyframe.
type QuatKey struct {
	T    Duration   `json:"t"`
	Q    [4]float64 `json:"q"`
	Ease *EaseSpec  `json:"ease,omitempty"`
}

// LookSpec describes one segment in the orientation (`look`) track.
type LookSpec struct {
	Mode              string      `json:"mode"`
	From              Duration    `json:"from,omitempty"`
	Blend             Duration    `json:"blend,omitempty"`
	BlendEase         *EaseSpec   `json:"blend_ease,omitempty"`
	Target            string      `json:"target,omitempty"`
	Point             *[3]float64 `json:"point,omitempty"`
	Fallback          *[3]float64 `json:"fallback,omitempty"`
	ReverseWithMotion bool        `json:"reverse_with_motion,omitempty"`
	Level             bool        `json:"level,omitempty"`
	Interp            string      `json:"interp,omitempty"`
	Keys              []QuatKey   `json:"keys,omitempty"`
}

// LensSpec describes the optical track of a CameraPath.
// Near and Far accept either a static scalar (Near/Far) or keyframe arrays
// (NearKeys/FarKeys) in JSON.
type LensSpec struct {
	Fov          []ScalarKey `json:"fov,omitempty"`
	FocalLength  []ScalarKey `json:"focal_length,omitempty"`
	SensorHeight float64     `json:"sensor_height,omitempty"`
	FocusDist    []ScalarKey `json:"focus_dist,omitempty"`
	Aperture     []ScalarKey `json:"aperture,omitempty"`
	Near         float64     `json:"near,omitempty"`
	Far          float64     `json:"far,omitempty"`
	NearKeys     []ScalarKey `json:"-"`
	FarKeys      []ScalarKey `json:"-"`
}

// MarkerSpec names a synchronization timestamp on the camera path.
type MarkerSpec struct {
	Name string   `json:"name"`
	T    Duration `json:"t"`
}
