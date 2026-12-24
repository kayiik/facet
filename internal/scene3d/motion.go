package scene3d

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"
)

// Motion bake import and inspection (facet#126, milestone M3.2).
//
// BoneDry 0.2.0 (pinned by facet#123) bakes and retargets human motion
// to glTF: `bonedry eval` exports a binary .glb whose nodes are flat,
// world-space, per-frame translations/rotations, while the prepared
// fixture rigs (#121) are hierarchical .gltf with sparse keys. This
// file is the one importer both shapes pass through: it parses either,
// samples a clip pose at any time deterministically (shuffled replay
// gives identical poses), and inspects the exported clip — duration,
// root motion, bone mapping against the prepared skeleton, joint
// limits and contact residuals — flagging a wrong skeleton or a
// truncated clip instead of playing it silently.
//
// BoneDry's biped convention differs from the fixture's: lateral is
// glTF Z (thigh_L at z=-0.11) and forward is +X, where the fixture
// puts lateral on X and forward on +Z; its root is "pelvis", not
// "hips", arms are "upper_arm_*", and it has no neck/hand/toe (it
// adds tail_*). Retargeting therefore needs the source axis-rotated
// into BoneDry convention first (fixtures/motion-bake/generate.py);
// without that the bake is rotated 90 degrees and inspection shows
// the plant foot half a metre from where the prepared clip puts it.
//
// A retargeted bake also inherits the prepared clip's stylised
// contact: the #121 kick plant foot floats ~0.13 m and drifts ~0.07 m,
// and BoneDry's foot_lock does not ground it. ContactLock is the
// disclosed correction Facet applies on import: a per-sample root
// offset that pins the contact joint's horizontal position and rests
// its height on the ground, with the residual before and after both
// reported. It moves the root, never the pose.

// Vec3 is a position in meters, glTF right-handed Y-up.
type Vec3 [3]float64

// Quat is a rotation quaternion (x, y, z, w).
type Quat [4]float64

// Pose is one joint's world transform at a sampled time.
type Pose struct {
	Position Vec3
	Rotation Quat
}

type motionNode struct {
	name     string
	parent   int
	restT    Vec3
	restR    Quat
	children []int
}

type motionChannel struct {
	node  int
	path  string // "translation" or "rotation"
	times []float64
	vecs  []Vec3 // translation keys
	quats []Quat // rotation keys
}

type motionClip struct {
	name     string
	channels []motionChannel
	duration float64
	keys     int // most keys on any channel
}

// Motion is a parsed glTF/GLB rig with its animation clips.
type Motion struct {
	nodes  []motionNode
	byName map[string]int
	clips  map[string]*motionClip
	order  []string
}

type gltfFile struct {
	Nodes []struct {
		Name        string          `json:"name"`
		Translation []float64       `json:"translation"`
		Rotation    []float64       `json:"rotation"`
		Scale       []float64       `json:"scale"`
		Matrix      json.RawMessage `json:"matrix"`
		Children    []int           `json:"children"`
	} `json:"nodes"`
	Animations []struct {
		Name     string `json:"name"`
		Channels []struct {
			Sampler int `json:"sampler"`
			Target  struct {
				Node int    `json:"node"`
				Path string `json:"path"`
			} `json:"target"`
		} `json:"channels"`
		Samplers []struct {
			Input         int    `json:"input"`
			Output        int    `json:"output"`
			Interpolation string `json:"interpolation"`
		} `json:"samplers"`
	} `json:"animations"`
	Meshes []struct {
		Primitives []struct {
			Attributes map[string]int   `json:"attributes"`
			Indices    *int             `json:"indices"`
			Targets    []map[string]int `json:"targets"`
		} `json:"primitives"`
	} `json:"meshes"`
	Skins []struct {
		InverseBindMatrices *int `json:"inverseBindMatrices"`
	} `json:"skins"`
	Images []struct {
		BufferView *int `json:"bufferView"`
	} `json:"images"`
	Accessors []struct {
		BufferView    int    `json:"bufferView"`
		ByteOffset    int    `json:"byteOffset"`
		ComponentType int    `json:"componentType"`
		Count         int    `json:"count"`
		Type          string `json:"type"`
	} `json:"accessors"`
	BufferViews []struct {
		Buffer     int `json:"buffer"`
		ByteOffset int `json:"byteOffset"`
		ByteLength int `json:"byteLength"`
		ByteStride int `json:"byteStride"`
	} `json:"bufferViews"`
	Buffers []struct {
		URI        string `json:"uri"`
		ByteLength int    `json:"byteLength"`
	} `json:"buffers"`
}

// rigidScaleTolerance is the shared identity tolerance for node
// scale in a rigid bake: components within this distance of 1 are
// float32 export noise (observed up to ~2e-6), bounding the error
// ignoring them can cause to ~1e-5 m at shot distances, while any
// scale that could actually move a measurement refuses.
const rigidScaleTolerance = 1e-4

// rigidScaleIsIdentity reports whether a node's declared scale is
// identity under the shared rigid-bake policy. An absent scale is
// identity in glTF; a present one must have exactly three components,
// each within rigidScaleTolerance of 1.
func rigidScaleIsIdentity(scale []float64) bool {
	if len(scale) == 0 {
		return true
	}
	if len(scale) != 3 {
		return false
	}
	for _, s := range scale {
		if math.Abs(s-1) > rigidScaleTolerance {
			return false
		}
	}
	return true
}

// rigidMatrixRefused reports whether a node declares a matrix transform.
// Any matrix key refuses, including an explicit identity matrix: the
// rigid subset composes translation/rotation only, and both ParseMotion
// and CheckRigidBake must give the same verdict on it.
func rigidMatrixRefused(matrix json.RawMessage) bool {
	return len(matrix) > 0
}

// ParseMotion parses a motion bake: binary GLB (what BoneDry exports)
// or text glTF with an embedded data-URI buffer (what the repo
// commits, so the fixture stays reviewable text). External buffer
// URIs are refused: a bake Facet inspects must be self-contained.
func ParseMotion(data []byte) (*Motion, error) {
	var doc []byte
	var bin []byte
	if len(data) >= 12 && string(data[:4]) == "glTF" {
		if binary.LittleEndian.Uint32(data[4:8]) != 2 {
			return nil, fmt.Errorf("motion: unsupported GLB version %d", binary.LittleEndian.Uint32(data[4:8]))
		}
		off := 12
		for off+8 <= len(data) {
			length := int(binary.LittleEndian.Uint32(data[off : off+4]))
			kind := string(data[off+4 : off+8])
			if off+8+length > len(data) {
				return nil, fmt.Errorf("motion: truncated GLB chunk %q", kind)
			}
			switch kind {
			case "JSON":
				doc = data[off+8 : off+8+length]
			case "BIN\x00":
				bin = data[off+8 : off+8+length]
			}
			off += 8 + length
		}
		if doc == nil {
			return nil, fmt.Errorf("motion: GLB has no JSON chunk")
		}
	} else {
		doc = data
	}
	var g gltfFile
	if err := json.Unmarshal(doc, &g); err != nil {
		return nil, fmt.Errorf("motion: invalid glTF: %w", err)
	}
	// Shared rigid-bake policy (one verdict for the #126 bake, the
	// #168 contact measurement and scene inspection): Sample composes
	// translation/rotation only, so anything it cannot evaluate must
	// refuse explicitly rather than silently report unscaled world
	// positions. Node scale counts as identity iff every component is
	// within rigidScaleTolerance of 1 (float32 export noise; the
	// private #127 bake carries up to ~2e-6); beyond that, matrix
	// nodes, animated scale and non-LINEAR interpolation all refuse.
	// CheckRigidBake applies the same helper at measurement entry, so
	// no two routes give opposite verdicts on the same bake.
	for _, n := range g.Nodes {
		if !rigidScaleIsIdentity(n.Scale) {
			return nil, fmt.Errorf("motion: node %q has nonidentity scale %v; rigid baked inputs only", n.Name, n.Scale)
		}
		if rigidMatrixRefused(n.Matrix) {
			return nil, fmt.Errorf("motion: node %q uses a matrix transform; rigid baked inputs only", n.Name)
		}
	}
	for _, anim := range g.Animations {
		for _, s := range anim.Samplers {
			if s.Interpolation != "" && s.Interpolation != "LINEAR" {
				return nil, fmt.Errorf("motion: clip %q uses %s interpolation; LINEAR only", anim.Name, s.Interpolation)
			}
		}
		for _, ch := range anim.Channels {
			if ch.Target.Path == "scale" {
				return nil, fmt.Errorf("motion: clip %q animates scale; rigid baked inputs only", anim.Name)
			}
		}
	}
	if bin == nil {
		if len(g.Buffers) == 0 || g.Buffers[0].URI == "" {
			return nil, fmt.Errorf("motion: glTF buffer is not embedded")
		}
		uri := g.Buffers[0].URI
		comma := strings.Index(uri, ",")
		if !strings.HasPrefix(uri, "data:") || comma < 0 || !strings.Contains(uri[:comma], ";base64") {
			return nil, fmt.Errorf("motion: external buffer URI %q refused; bake must be self-contained", uri)
		}
		decoded, err := base64.StdEncoding.DecodeString(uri[comma+1:])
		if err != nil {
			return nil, fmt.Errorf("motion: embedded buffer: %w", err)
		}
		bin = decoded
	}
	accessor := func(idx int) ([][]float64, error) {
		if idx < 0 || idx >= len(g.Accessors) {
			return nil, fmt.Errorf("motion: accessor %d out of range", idx)
		}
		a := g.Accessors[idx]
		if a.BufferView < 0 || a.BufferView >= len(g.BufferViews) {
			return nil, fmt.Errorf("motion: bufferView %d out of range", a.BufferView)
		}
		bv := g.BufferViews[a.BufferView]
		comp := map[string]int{"SCALAR": 1, "VEC2": 2, "VEC3": 3, "VEC4": 4}[a.Type]
		if comp == 0 {
			return nil, fmt.Errorf("motion: accessor type %q unsupported", a.Type)
		}
		if a.ComponentType != 5126 {
			return nil, fmt.Errorf("motion: accessor componentType %d unsupported, want float32", a.ComponentType)
		}
		stride := bv.ByteStride
		if stride == 0 {
			stride = 4 * comp
		}
		out := make([][]float64, a.Count)
		for k := 0; k < a.Count; k++ {
			base := bv.ByteOffset + a.ByteOffset + k*stride
			if base+4*comp > len(bin) {
				return nil, fmt.Errorf("motion: accessor %d overruns buffer", idx)
			}
			row := make([]float64, comp)
			for c := 0; c < comp; c++ {
				row[c] = float64(math.Float32frombits(binary.LittleEndian.Uint32(bin[base+4*c:])))
			}
			out[k] = row
		}
		return out, nil
	}

	m := &Motion{byName: map[string]int{}, clips: map[string]*motionClip{}}
	for i, n := range g.Nodes {
		node := motionNode{name: n.Name, parent: -1, restR: Quat{0, 0, 0, 1}, children: n.Children}
		if len(n.Translation) == 3 {
			node.restT = Vec3{n.Translation[0], n.Translation[1], n.Translation[2]}
		}
		if len(n.Rotation) == 4 {
			node.restR = Quat{n.Rotation[0], n.Rotation[1], n.Rotation[2], n.Rotation[3]}
		}
		m.nodes = append(m.nodes, node)
		if n.Name != "" {
			if _, dup := m.byName[n.Name]; dup {
				return nil, fmt.Errorf("motion: duplicate node name %q", n.Name)
			}
			m.byName[n.Name] = i
		}
	}
	for i, n := range g.Nodes {
		for _, c := range n.Children {
			if c < 0 || c >= len(m.nodes) {
				return nil, fmt.Errorf("motion: node %d child %d out of range", i, c)
			}
			m.nodes[c].parent = i
		}
	}
	for _, anim := range g.Animations {
		clip := &motionClip{name: anim.Name}
		for _, ch := range anim.Channels {
			if ch.Sampler < 0 || ch.Sampler >= len(anim.Samplers) {
				return nil, fmt.Errorf("motion: clip %q sampler out of range", anim.Name)
			}
			if ch.Target.Node < 0 || ch.Target.Node >= len(m.nodes) {
				return nil, fmt.Errorf("motion: clip %q target node out of range", anim.Name)
			}
			s := anim.Samplers[ch.Sampler]
			times, err := accessor(s.Input)
			if err != nil {
				return nil, err
			}
			values, err := accessor(s.Output)
			if err != nil {
				return nil, err
			}
			if len(times) != len(values) || len(times) == 0 {
				return nil, fmt.Errorf("motion: clip %q channel on %q has %d times, %d values",
					anim.Name, m.nodes[ch.Target.Node].name, len(times), len(values))
			}
			mc := motionChannel{node: ch.Target.Node, path: ch.Target.Path}
			for k := range times {
				mc.times = append(mc.times, times[k][0])
				switch ch.Target.Path {
				case "translation":
					if len(values[k]) != 3 {
						return nil, fmt.Errorf("motion: clip %q translation key is not VEC3", anim.Name)
					}
					mc.vecs = append(mc.vecs, Vec3{values[k][0], values[k][1], values[k][2]})
				case "rotation":
					if len(values[k]) != 4 {
						return nil, fmt.Errorf("motion: clip %q rotation key is not VEC4", anim.Name)
					}
					mc.quats = append(mc.quats, Quat{values[k][0], values[k][1], values[k][2], values[k][3]})
				default:
					return nil, fmt.Errorf("motion: clip %q channel path %q unsupported", anim.Name, ch.Target.Path)
				}
			}
			if last := mc.times[len(mc.times)-1]; last > clip.duration {
				clip.duration = last
			}
			if len(mc.times) > clip.keys {
				clip.keys = len(mc.times)
			}
			clip.channels = append(clip.channels, mc)
		}
		m.clips[anim.Name] = clip
		m.order = append(m.order, anim.Name)
	}
	return m, nil
}

// Clips lists clip names in file order.
func (m *Motion) Clips() []string { return append([]string(nil), m.order...) }

// Joints lists named node (bone) names in file order.
func (m *Motion) Joints() []string {
	var out []string
	for _, n := range m.nodes {
		if n.name != "" {
			out = append(out, n.name)
		}
	}
	return out
}

// Duration is the clip's last key time in seconds.
func (m *Motion) Duration(clip string) (float64, error) {
	c, err := m.clip(clip)
	if err != nil {
		return 0, err
	}
	return c.duration, nil
}

func (m *Motion) clip(name string) (*motionClip, error) {
	c, ok := m.clips[name]
	if !ok {
		return nil, fmt.Errorf("motion: no clip %q (have %s)", name, strings.Join(m.order, ", "))
	}
	return c, nil
}

func quatMul(a, b Quat) Quat {
	return Quat{
		a[3]*b[0] + a[0]*b[3] + a[1]*b[2] - a[2]*b[1],
		a[3]*b[1] - a[0]*b[2] + a[1]*b[3] + a[2]*b[0],
		a[3]*b[2] + a[0]*b[1] - a[1]*b[0] + a[2]*b[3],
		a[3]*b[3] - a[0]*b[0] - a[1]*b[1] - a[2]*b[2],
	}
}

func quatRotate(q Quat, v Vec3) Vec3 {
	r := quatMul(q, quatMul(Quat{v[0], v[1], v[2], 0}, Quat{-q[0], -q[1], -q[2], q[3]}))
	return Vec3{r[0], r[1], r[2]}
}

func slerp(a, b Quat, f float64) Quat {
	dot := a[0]*b[0] + a[1]*b[1] + a[2]*b[2] + a[3]*b[3]
	if dot < 0 {
		b = Quat{-b[0], -b[1], -b[2], -b[3]}
		dot = -dot
	}
	var out Quat
	if dot > 0.9995 {
		for i := 0; i < 4; i++ {
			out[i] = a[i] + f*(b[i]-a[i])
		}
	} else {
		theta := math.Acos(math.Min(1, dot))
		sin := math.Sin(theta)
		wa, wb := math.Sin((1-f)*theta)/sin, math.Sin(f*theta)/sin
		for i := 0; i < 4; i++ {
			out[i] = wa*a[i] + wb*b[i]
		}
	}
	n := math.Sqrt(out[0]*out[0] + out[1]*out[1] + out[2]*out[2] + out[3]*out[3])
	if n == 0 {
		return Quat{0, 0, 0, 1}
	}
	for i := 0; i < 4; i++ {
		out[i] /= n
	}
	return out
}

// Sample returns world poses by joint name at time t (clamped to the
// clip). It is a pure function of t: replaying at shuffled times
// yields poses identical to sequential replay.
func (m *Motion) Sample(clip string, t float64) (map[string]Pose, error) {
	c, err := m.clip(clip)
	if err != nil {
		return nil, err
	}
	local := make([]Pose, len(m.nodes))
	for i, n := range m.nodes {
		local[i] = Pose{Position: n.restT, Rotation: n.restR}
	}
	for _, ch := range c.channels {
		k := sort.Search(len(ch.times), func(i int) bool { return ch.times[i] > t }) - 1
		switch {
		case k < 0:
			k = 0
			if ch.path == "translation" {
				local[ch.node].Position = ch.vecs[0]
			} else {
				local[ch.node].Rotation = ch.quats[0]
			}
		case k >= len(ch.times)-1:
			if ch.path == "translation" {
				local[ch.node].Position = ch.vecs[len(ch.vecs)-1]
			} else {
				local[ch.node].Rotation = ch.quats[len(ch.quats)-1]
			}
		default:
			f := (t - ch.times[k]) / (ch.times[k+1] - ch.times[k])
			if ch.path == "translation" {
				var v Vec3
				for a := 0; a < 3; a++ {
					v[a] = ch.vecs[k][a] + f*(ch.vecs[k+1][a]-ch.vecs[k][a])
				}
				local[ch.node].Position = v
			} else {
				local[ch.node].Rotation = slerp(ch.quats[k], ch.quats[k+1], f)
			}
		}
	}
	world := make([]Pose, len(m.nodes))
	done := make([]bool, len(m.nodes))
	var solve func(i int) Pose
	solve = func(i int) Pose {
		if done[i] {
			return world[i]
		}
		done[i] = true
		if p := m.nodes[i].parent; p >= 0 {
			parent := solve(p)
			off := quatRotate(parent.Rotation, local[i].Position)
			world[i] = Pose{
				Position: Vec3{parent.Position[0] + off[0], parent.Position[1] + off[1], parent.Position[2] + off[2]},
				Rotation: quatMul(parent.Rotation, local[i].Rotation),
			}
		} else {
			world[i] = local[i]
		}
		return world[i]
	}
	out := map[string]Pose{}
	for i, n := range m.nodes {
		pose := solve(i)
		if n.name != "" {
			out[n.name] = pose
		}
	}
	return out, nil
}

// BoneAliases maps prepared-fixture bone names to the names BoneDry's
// biped exports, where they differ. Unlisted names map to themselves.
var BoneAliases = map[string]string{
	"hips":       "pelvis",
	"upperArm_L": "upper_arm_L",
	"upperArm_R": "upper_arm_R",
}

// JointLimitsDeg is the largest excursion from its first key, in
// degrees, a human joint may reach before it is flagged.
// Keyed by canonical (prepared-fixture) bone name prefix.
var JointLimitsDeg = map[string]float64{
	"hips": 60, "pelvis": 60, "spine": 60, "chest": 60, "neck": 70,
	"head": 70, "upperArm": 180, "upper_arm": 180, "forearm": 160,
	"hand": 90, "thigh": 130, "shin": 150, "foot": 70, "toe": 70,
}

func jointLimit(name string) (float64, bool) {
	base := strings.TrimSuffix(strings.TrimSuffix(name, "_L"), "_R")
	limit, ok := JointLimitsDeg[base]
	return limit, ok
}

// InspectOptions names what a clip is checked against.
type InspectOptions struct {
	// ExpectedDuration, when > 0, flags a clip whose last key falls
	// short of it as truncated.
	ExpectedDuration float64
	// ExpectedBones are canonical bone names the skeleton must
	// provide (through BoneAliases); any missing flags a wrong
	// skeleton. Bones present but not expected are reported, not
	// flagged (BoneDry adds tail_*).
	ExpectedBones []string
	// ContactJoint is the planted joint whose residual is measured
	// over [ContactStart, ContactEnd] seconds.
	ContactJoint string
	ContactStart float64
	ContactEnd   float64
	// GroundY is the contact joint's resting height: separation is
	// measured from it, so a foot whose origin sits 0.05 m above the
	// sole passes at GroundY 0.05.
	GroundY float64
	// Tolerance is the contact tolerance in meters for both drift
	// and separation; exceeding it flags the clip.
	Tolerance float64
	// Samples is how many poses inspection samples across the clip.
	Samples int
}

// MotionReport is the inspection evidence for one clip.
type MotionReport struct {
	Clip     string
	Duration float64
	Keys     int
	Root     string
	// RootRange is the root joint's world travel per axis, meters.
	RootRange Vec3
	// BoneMap is canonical name -> bake name for expected bones found.
	BoneMap map[string]string
	// MissingBones / ExtraBones are canonical names not found and
	// bake names not expected.
	MissingBones []string
	ExtraBones   []string
	// JointAngleDeg is each animated joint's largest rotation away
	// from its first key across the clip, degrees, by bake name.
	// Excursion, not from-rest: rest conventions differ between the
	// prepared rig (identity) and a BoneDry bake (thigh rest is
	// ~180 degrees), so from-rest angles are not comparable.
	JointAngleDeg map[string]float64
	// ContactDrift is the contact joint's largest horizontal move
	// from its contact-start position, meters over the contact
	// window. ContactSeparation is the signed height above GroundY
	// with the largest absolute value over the window, so a foot
	// pushed below its target reports a negative gap instead of
	// hiding behind a maximum against zero. ContactSamples is how
	// many contact times were actually measured; it is zero only
	// when a flag explains why no measurement was possible.
	ContactDrift      float64
	ContactSeparation float64
	ContactSamples    int
	Flags             []string
}

// OK reports whether inspection raised no flag.
func (r *MotionReport) OK() bool { return len(r.Flags) == 0 }

func (m *Motion) rootName() string {
	for _, want := range []string{"pelvis", "hips"} {
		if _, ok := m.byName[want]; ok {
			return want
		}
	}
	return ""
}

// dedupeTimes drops sorted times within a nanosecond of the previous
// kept time, so declared endpoints that coincide with regular samples
// are measured once.
func dedupeTimes(times []float64) []float64 {
	out := times[:0]
	for _, t := range times {
		if len(out) == 0 || t-out[len(out)-1] > 1e-9 {
			out = append(out, t)
		}
	}
	return out
}

// Inspect checks one clip against opts. Flags name the failure in
// plain terms: truncated clip, wrong skeleton, joint over its limit,
// contact residual over tolerance.
func (m *Motion) Inspect(clip string, opts InspectOptions) (*MotionReport, error) {
	c, err := m.clip(clip)
	if err != nil {
		return nil, err
	}
	if opts.Samples < 2 {
		opts.Samples = 31
	}
	r := &MotionReport{
		Clip: clip, Duration: c.duration, Keys: c.keys, Root: m.rootName(),
		BoneMap: map[string]string{}, JointAngleDeg: map[string]float64{},
	}
	if opts.ExpectedDuration > 0 && c.duration < opts.ExpectedDuration-1e-6 {
		r.Flags = append(r.Flags, fmt.Sprintf("truncated clip: last key at %.3fs, want %.3fs", c.duration, opts.ExpectedDuration))
	}
	expected := map[string]bool{}
	for _, bone := range opts.ExpectedBones {
		// The prepared skeleton names itself; a BoneDry bake names
		// the alias. Either satisfies the canonical bone.
		bake := bone
		if _, ok := m.byName[bake]; !ok {
			if alias, ok := BoneAliases[bone]; ok {
				bake = alias
			}
		}
		expected[bone] = true
		expected[bake] = true
		if _, ok := m.byName[bake]; ok {
			r.BoneMap[bone] = bake
		} else {
			r.MissingBones = append(r.MissingBones, bone)
		}
	}
	if len(r.MissingBones) > 0 {
		r.Flags = append(r.Flags, "wrong skeleton: missing "+strings.Join(r.MissingBones, ", "))
	}
	for _, name := range m.Joints() {
		if len(opts.ExpectedBones) > 0 && !expected[name] {
			r.ExtraBones = append(r.ExtraBones, name)
		}
	}
	sort.Strings(r.MissingBones)
	sort.Strings(r.ExtraBones)

	// Sample the clip once; root travel and joint angles read the
	// same poses a player would show.
	var rootMin, rootMax Vec3
	for i := 0; i < opts.Samples; i++ {
		t := c.duration * float64(i) / float64(opts.Samples-1)
		poses, err := m.Sample(clip, t)
		if err != nil {
			return nil, err
		}
		if root, ok := poses[r.Root]; ok {
			if i == 0 {
				rootMin, rootMax = root.Position, root.Position
			}
			for a := 0; a < 3; a++ {
				rootMin[a] = math.Min(rootMin[a], root.Position[a])
				rootMax[a] = math.Max(rootMax[a], root.Position[a])
			}
		}
	}
	// Contact residual. The marker and the declared window are
	// validated before any sampling, and the declared start and end
	// times are always measured, so a contact window that falls
	// between the regular sample times (or a marker that does not
	// exist) can never pass by being skipped. A window that cannot
	// be measured flags explicitly instead.
	if opts.ContactJoint != "" {
		measurable := true
		if _, ok := m.byName[opts.ContactJoint]; !ok {
			r.Flags = append(r.Flags, "contact joint "+opts.ContactJoint+" not in skeleton")
			measurable = false
		}
		if math.IsNaN(opts.ContactStart) || math.IsNaN(opts.ContactEnd) ||
			math.IsInf(opts.ContactStart, 0) || math.IsInf(opts.ContactEnd, 0) ||
			opts.ContactStart < -1e-9 || opts.ContactEnd < opts.ContactStart-1e-9 ||
			opts.ContactEnd > c.duration+1e-9 {
			r.Flags = append(r.Flags, fmt.Sprintf(
				"contact window [%.3f, %.3f]s outside clip [0, %.3f]s; no contact measurement",
				opts.ContactStart, opts.ContactEnd, c.duration))
			measurable = false
		}
		if measurable {
			times := []float64{opts.ContactStart, opts.ContactEnd}
			for i := 0; i < opts.Samples; i++ {
				t := c.duration * float64(i) / float64(opts.Samples-1)
				if t >= opts.ContactStart-1e-9 && t <= opts.ContactEnd+1e-9 {
					times = append(times, t)
				}
			}
			sort.Float64s(times)
			times = dedupeTimes(times)
			var anchor *Vec3
			for _, t := range times {
				if t < 0 {
					t = 0
				}
				if t > c.duration {
					t = c.duration
				}
				poses, err := m.Sample(clip, t)
				if err != nil {
					return nil, err
				}
				pose, ok := poses[opts.ContactJoint]
				if !ok {
					r.Flags = append(r.Flags, "contact joint "+opts.ContactJoint+" not in skeleton")
					anchor = nil
					r.ContactSamples = 0
					break
				}
				if anchor == nil {
					p := pose.Position
					anchor = &p
				}
				drift := math.Hypot(pose.Position[0]-anchor[0], pose.Position[2]-anchor[2])
				r.ContactDrift = math.Max(r.ContactDrift, drift)
				sep := pose.Position[1] - opts.GroundY
				if r.ContactSamples == 0 || math.Abs(sep) > math.Abs(r.ContactSeparation) {
					r.ContactSeparation = sep
				}
				r.ContactSamples++
			}
			if r.ContactSamples == 0 && len(r.Flags) == 0 {
				r.Flags = append(r.Flags, "contact window contains no measurable sample")
			}
		}
	}
	for a := 0; a < 3; a++ {
		r.RootRange[a] = rootMax[a] - rootMin[a]
	}
	// Local joint excursion, measured on the channel keys away from
	// the first key, is the limit that matters; world swing would
	// flag a shin for its thigh's motion.
	local := map[string]float64{}
	for _, ch := range c.channels {
		if ch.path != "rotation" || len(ch.quats) == 0 {
			continue
		}
		name := m.nodes[ch.node].name
		first := ch.quats[0]
		for _, q := range ch.quats {
			rel := quatMul(Quat{-first[0], -first[1], -first[2], first[3]}, q)
			angle := 2 * math.Acos(math.Min(1, math.Abs(rel[3]))) * 180 / math.Pi
			if angle > local[name] {
				local[name] = angle
			}
		}
	}
	r.JointAngleDeg = local
	names := make([]string, 0, len(local))
	for name := range local {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if limit, ok := jointLimit(name); ok && local[name] > limit {
			r.Flags = append(r.Flags, fmt.Sprintf("joint %s excursion %.0f degrees, limit %.0f", name, local[name], limit))
		}
	}
	if opts.ContactJoint != "" && opts.Tolerance > 0 {
		if r.ContactDrift > opts.Tolerance {
			r.Flags = append(r.Flags, fmt.Sprintf("contact drift %.3fm over %.3fm tolerance", r.ContactDrift, opts.Tolerance))
		}
		if math.Abs(r.ContactSeparation) > opts.Tolerance {
			r.Flags = append(r.Flags, fmt.Sprintf("contact separation %+.3fm outside ±%.3fm tolerance", r.ContactSeparation, opts.Tolerance))
		}
	}
	return r, nil
}

// ContactLock returns, per sample time, the root offset that pins the
// contact joint horizontally at its contact-start position and rests
// its height at groundY. Applying the offset to every sampled pose
// position is the import correction; the pose itself is untouched.
// It also returns the largest offset magnitude, the root travel the
// correction introduces.
func (m *Motion) ContactLock(clip, joint string, start, end, groundY float64, samples int) (times []float64, offsets []Vec3, maxOffset float64, err error) {
	c, err := m.clip(clip)
	if err != nil {
		return nil, nil, 0, err
	}
	if samples < 2 {
		samples = 31
	}
	var anchor *Vec3
	for i := 0; i < samples; i++ {
		t := c.duration * float64(i) / float64(samples-1)
		poses, err := m.Sample(clip, t)
		if err != nil {
			return nil, nil, 0, err
		}
		pose, ok := poses[joint]
		if !ok {
			return nil, nil, 0, fmt.Errorf("motion: contact joint %q not in skeleton", joint)
		}
		if anchor == nil && t >= start-1e-9 {
			p := pose.Position
			anchor = &p
		}
		var off Vec3
		if anchor != nil && t <= end+1e-9 {
			off = Vec3{anchor[0] - pose.Position[0], groundY - pose.Position[1], anchor[2] - pose.Position[2]}
		}
		times = append(times, t)
		offsets = append(offsets, off)
		maxOffset = math.Max(maxOffset, math.Sqrt(off[0]*off[0]+off[1]*off[1]+off[2]*off[2]))
	}
	return times, offsets, maxOffset, nil
}

// Comparison is the side-by-side evidence for a prepared clip and its
// retargeted bake.
type Comparison struct {
	Prepared   *MotionReport
	Retargeted *MotionReport
	// DurationDelta is retargeted minus prepared duration, seconds.
	DurationDelta float64
	// FootTravel is each clip's kicking-foot path length, meters,
	// sampled across the clip: the retarget must preserve the action,
	// not just the duration.
	PreparedFootTravel   float64
	RetargetedFootTravel float64
}

func (m *Motion) footTravel(clip, joint string, samples int) (float64, error) {
	c, err := m.clip(clip)
	if err != nil {
		return 0, err
	}
	var prev *Vec3
	travel := 0.0
	for i := 0; i < samples; i++ {
		t := c.duration * float64(i) / float64(samples-1)
		poses, err := m.Sample(clip, t)
		if err != nil {
			return 0, err
		}
		pose, ok := poses[joint]
		if !ok {
			return 0, fmt.Errorf("motion: joint %q not in skeleton", joint)
		}
		if prev != nil {
			dx, dy, dz := pose.Position[0]-prev[0], pose.Position[1]-prev[1], pose.Position[2]-prev[2]
			travel += math.Sqrt(dx*dx + dy*dy + dz*dz)
		}
		p := pose.Position
		prev = &p
	}
	return travel, nil
}

// CompareMotion inspects both clips and measures whether the
// retarget preserved duration and kicking-foot travel.
func CompareMotion(prepared *Motion, preparedClip string, retargeted *Motion, retargetedClip, kickingFoot string, opts InspectOptions) (*Comparison, error) {
	prep, err := prepared.Inspect(preparedClip, opts)
	if err != nil {
		return nil, err
	}
	ret, err := retargeted.Inspect(retargetedClip, opts)
	if err != nil {
		return nil, err
	}
	cmp := &Comparison{Prepared: prep, Retargeted: ret, DurationDelta: ret.Duration - prep.Duration}
	if cmp.PreparedFootTravel, err = prepared.footTravel(preparedClip, kickingFoot, 31); err != nil {
		return nil, err
	}
	if cmp.RetargetedFootTravel, err = retargeted.footTravel(retargetedClip, kickingFoot, 31); err != nil {
		return nil, err
	}
	return cmp, nil
}
