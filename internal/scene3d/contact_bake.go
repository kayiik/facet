package scene3d

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"
)

// Baking the contact correction into the delivered action (facet#126
// follow-up). ContactLock alone returns offsets a caller must add to
// measured poses; nothing travelled to the player, so the played
// clip still slid 0.057 m. BakeContactLock writes the same correction
// into the action file itself: every topmost animated node's
// translation keys gain the per-key root offset, so any player
// consuming the corrected glTF/GLB plays the pinned contact with no
// side channel. The source bytes are never mutated; the corrected
// file is a new byte slice, and the report measures both files by
// re-parsing and sampling them — never by adding offsets in the
// measurement.
//
// "Topmost" is the set of animated nodes with no animated ancestor:
// in a hierarchical rig that is the root joint alone, in BoneDry's
// flat world-space bake it is every joint (all siblings under an
// unanimated scene root). Shifting exactly those nodes by the world
// offset moves the whole skeleton once — shifting descendants too
// would compound, and shifting a common ancestor of mesh and joints
// would cancel out in skinning. The offset is converted into each
// node's parent space with the parent's world rotation at that key
// time. A topmost animated node without a translation channel is
// refused rather than silently left uncorrected, as are scale
// channels and non-LINEAR interpolation, which this bake does not
// model.

// ContactBakeOptions names the correction to bake.
type ContactBakeOptions struct {
	// Clip and Joint name the action and the planted joint.
	Clip  string
	Joint string
	// Start and End bound the contact window in seconds. The joint
	// is pinned horizontally at its Start position and rested at
	// GroundY inside the window; keys outside it are untouched, so
	// a window that does not cover the whole clip leaves a step at
	// its edges by design — the caller owns that choice.
	Start   float64
	End     float64
	GroundY float64
	// Samples is how many poses the before/after measurement takes
	// across the clip (default 31: frames 0-30 at 30 fps for a 1 s
	// clip). Drift and separation are measured over the window.
	Samples int
}

// ContactBakeReport is the evidence for one baked correction,
// measured on the source and on the re-parsed corrected file.
type ContactBakeReport struct {
	Clip  string
	Joint string
	// CorrectedNodes are the node names whose translation keys were
	// shifted; Keys is the most keys shifted on any one channel.
	CorrectedNodes []string
	Keys           int
	// MaxOffset is the largest root offset magnitude baked in, the
	// root travel the correction introduces.
	MaxOffset float64
	// Raw/Corrected drift is the joint's largest horizontal move
	// from its window-start position; separation is signed height
	// above GroundY, reported as the min/max over the window so a
	// foot pushed under the ground cannot hide behind a max.
	RawDrift, CorrectedDrift           float64
	RawSeparationMin, RawSeparationMax float64
	CorrectedSeparationMin             float64
	CorrectedSeparationMax             float64
	SourceSHA256, CorrectedSHA256      string
}

// contactMeasure samples m across the clip and reports the joint's
// drift and signed separation over the contact window.
func contactMeasure(m *Motion, opts ContactBakeOptions) (drift, sepMin, sepMax float64, err error) {
	c, err := m.clip(opts.Clip)
	if err != nil {
		return 0, 0, 0, err
	}
	samples := opts.Samples
	if samples < 2 {
		samples = 31
	}
	// The declared window start and end are always measured, so a
	// window falling between regular sample times is measured at
	// its own times instead of being skipped.
	times := []float64{opts.Start, opts.End}
	for i := 0; i < samples; i++ {
		t := c.duration * float64(i) / float64(samples-1)
		if t >= opts.Start-1e-9 && t <= opts.End+1e-9 {
			times = append(times, t)
		}
	}
	sort.Float64s(times)
	times = dedupeTimes(times)
	var anchor *Vec3
	sepMin, sepMax = math.Inf(1), math.Inf(-1)
	for _, t := range times {
		poses, err := m.Sample(opts.Clip, t)
		if err != nil {
			return 0, 0, 0, err
		}
		pose, ok := poses[opts.Joint]
		if !ok {
			return 0, 0, 0, fmt.Errorf("motion: contact joint %q not in skeleton", opts.Joint)
		}
		if anchor == nil {
			p := pose.Position
			anchor = &p
		}
		drift = math.Max(drift, math.Hypot(pose.Position[0]-anchor[0], pose.Position[2]-anchor[2]))
		sep := pose.Position[1] - opts.GroundY
		sepMin = math.Min(sepMin, sep)
		sepMax = math.Max(sepMax, sep)
	}
	if anchor == nil {
		return 0, 0, 0, fmt.Errorf("motion: contact window [%v,%v] contains no sample of clip %q", opts.Start, opts.End, opts.Clip)
	}
	return drift, sepMin, sepMax, nil
}

// worldRotation returns node i's world rotation at time t, following
// the same local-pose rules as Sample.
func (m *Motion) worldRotation(c *motionClip, node int, t float64) Quat {
	// Reuse Sample for named nodes; for an unnamed parent, walk the
	// chain directly.
	if name := m.nodes[node].name; name != "" {
		if poses, err := m.Sample(c.name, t); err == nil {
			return poses[name].Rotation
		}
	}
	local := m.nodes[node].restR
	for _, ch := range c.channels {
		if ch.node == node && ch.path == "rotation" {
			local = sampleQuat(ch, t)
		}
	}
	if p := m.nodes[node].parent; p >= 0 {
		return quatMul(m.worldRotation(c, p, t), local)
	}
	return local
}

func sampleQuat(ch motionChannel, t float64) Quat {
	if t <= ch.times[0] {
		return ch.quats[0]
	}
	last := len(ch.times) - 1
	if t >= ch.times[last] {
		return ch.quats[last]
	}
	k := 0
	for k < last-1 && ch.times[k+1] <= t {
		k++
	}
	f := (t - ch.times[k]) / (ch.times[k+1] - ch.times[k])
	return slerp(ch.quats[k], ch.quats[k+1], f)
}

// BakeContactLock returns a copy of the glTF/GLB in data with the
// contact correction baked into the clip's translation keys, plus
// the measured before/after report. data is not mutated. Only the
// embedded buffer's translation-key floats change; every other JSON
// field and buffer byte is preserved.
func BakeContactLock(data []byte, opts ContactBakeOptions) ([]byte, *ContactBakeReport, error) {
	if opts.Clip == "" || opts.Joint == "" {
		return nil, nil, fmt.Errorf("motion: contact bake needs a clip and a joint")
	}
	if opts.End < opts.Start {
		return nil, nil, fmt.Errorf("motion: contact window [%v,%v] is empty", opts.Start, opts.End)
	}
	m, err := ParseMotion(data)
	if err != nil {
		return nil, nil, err
	}
	c, err := m.clip(opts.Clip)
	if err != nil {
		return nil, nil, err
	}
	if _, ok := m.byName[opts.Joint]; !ok {
		return nil, nil, fmt.Errorf("motion: contact joint %q not in skeleton", opts.Joint)
	}
	report := &ContactBakeReport{Clip: opts.Clip, Joint: opts.Joint}
	sum := sha256.Sum256(data)
	report.SourceSHA256 = hex.EncodeToString(sum[:])
	if report.RawDrift, report.RawSeparationMin, report.RawSeparationMax, err = contactMeasure(m, opts); err != nil {
		return nil, nil, err
	}

	// Anchor: the joint's world position at the window start.
	poses, err := m.Sample(opts.Clip, opts.Start)
	if err != nil {
		return nil, nil, err
	}
	anchor := poses[opts.Joint].Position
	offsetAt := func(t float64) (Vec3, error) {
		if t < opts.Start-1e-9 || t > opts.End+1e-9 {
			return Vec3{}, nil
		}
		poses, err := m.Sample(opts.Clip, t)
		if err != nil {
			return Vec3{}, err
		}
		foot := poses[opts.Joint].Position
		return Vec3{anchor[0] - foot[0], opts.GroundY - foot[1], anchor[2] - foot[2]}, nil
	}

	// Topmost animated nodes: animated, with no animated ancestor.
	animated := map[int]bool{}
	for _, ch := range c.channels {
		animated[ch.node] = true
	}
	topmost := map[int]bool{}
	for node := range animated {
		top := true
		for p := m.nodes[node].parent; p >= 0; p = m.nodes[p].parent {
			if animated[p] {
				top = false
				break
			}
		}
		if top {
			topmost[node] = true
		}
	}

	// Split the document from its buffer, preserving the JSON.
	doc, bin, isGLB, err := splitMotion(data)
	if err != nil {
		return nil, nil, err
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(doc, &raw); err != nil {
		return nil, nil, fmt.Errorf("motion: invalid glTF: %w", err)
	}
	var g gltfFile
	if err := json.Unmarshal(doc, &g); err != nil {
		return nil, nil, fmt.Errorf("motion: invalid glTF: %w", err)
	}
	// Locate the clip's channels in document order so accessor
	// indices line up with the parsed channels.
	animIdx := -1
	for i, anim := range g.Animations {
		if anim.Name == opts.Clip {
			animIdx = i
			break
		}
	}
	if animIdx < 0 {
		return nil, nil, fmt.Errorf("motion: no clip %q in document", opts.Clip)
	}
	anim := g.Animations[animIdx]
	if len(anim.Channels) != len(c.channels) {
		return nil, nil, fmt.Errorf("motion: clip %q channel count changed between parses", opts.Clip)
	}

	// Refuse aliased outputs before altering any bytes: if a sampler
	// output accessor this bake will write is shared by index, by
	// actual byte range (including another accessor descriptor over
	// the same bytes, strided/offset windows, input-time accessors,
	// or other referenced data), writing it would silently mutate
	// data this clip does not own.
	written := map[int]int{}      // output accessor -> channel index in clip
	ownerSampler := map[int]int{} // output accessor -> sampler index in clip
	var writtenOrder []int
	for i, ch := range c.channels {
		if !topmost[ch.node] || ch.path != "translation" {
			continue
		}
		if i >= len(anim.Channels) {
			return nil, nil, fmt.Errorf("motion: clip %q channel count mismatch", opts.Clip)
		}
		samplerIdx := anim.Channels[i].Sampler
		if samplerIdx < 0 || samplerIdx >= len(anim.Samplers) {
			return nil, nil, fmt.Errorf("motion: clip %q channel %d sampler %d out of range", opts.Clip, i, samplerIdx)
		}
		out := anim.Samplers[samplerIdx].Output
		if _, dup := written[out]; dup {
			return nil, nil, fmt.Errorf("motion: clip %q writes output accessor %d from more than one channel; refusing ambiguous aliased data", opts.Clip, out)
		}
		written[out] = i
		ownerSampler[out] = samplerIdx
		writtenOrder = append(writtenOrder, out)
	}
	if err := checkContactBakeIsolation(&g, animIdx, written, ownerSampler, writtenOrder); err != nil {
		return nil, nil, err
	}

	newBin := append([]byte(nil), bin...)
	shifted := map[int]bool{}
	for i, ch := range c.channels {
		docCh := anim.Channels[i]
		if docCh.Target.Node != ch.node || docCh.Target.Path != ch.path {
			return nil, nil, fmt.Errorf("motion: clip %q channel %d mismatch between parses", opts.Clip, i)
		}
		if interp := anim.Samplers[docCh.Sampler].Interpolation; interp != "" && interp != "LINEAR" {
			return nil, nil, fmt.Errorf("motion: clip %q channel on %q uses %s interpolation; contact bake models LINEAR only", opts.Clip, m.nodes[ch.node].name, interp)
		}
		if !topmost[ch.node] || ch.path != "translation" {
			continue
		}
		out := anim.Samplers[docCh.Sampler].Output
		if out < 0 || out >= len(g.Accessors) {
			return nil, nil, fmt.Errorf("motion: accessor %d out of range", out)
		}
		acc := g.Accessors[out]
		if acc.BufferView < 0 || acc.BufferView >= len(g.BufferViews) {
			return nil, nil, fmt.Errorf("motion: bufferView %d out of range", acc.BufferView)
		}
		bv := g.BufferViews[acc.BufferView]
		if bv.Buffer != 0 {
			return nil, nil, fmt.Errorf("motion: translation accessor %d is not in the embedded buffer", out)
		}
		stride := bv.ByteStride
		if stride == 0 {
			stride = 12
		}
		parent := m.nodes[ch.node].parent
		for k, t := range ch.times {
			off, err := offsetAt(t)
			if err != nil {
				return nil, nil, err
			}
			if off == (Vec3{}) {
				continue
			}
			report.MaxOffset = math.Max(report.MaxOffset,
				math.Sqrt(off[0]*off[0]+off[1]*off[1]+off[2]*off[2]))
			// Convert the world offset into the node's parent space.
			local := off
			if parent >= 0 {
				rot := m.worldRotation(c, parent, t)
				local = quatRotate(Quat{-rot[0], -rot[1], -rot[2], rot[3]}, off)
			}
			base := bv.ByteOffset + acc.ByteOffset + k*stride
			if base+12 > len(newBin) {
				return nil, nil, fmt.Errorf("motion: accessor %d overruns buffer", out)
			}
			for a := 0; a < 3; a++ {
				v := float64(math.Float32frombits(binary.LittleEndian.Uint32(newBin[base+4*a:])))
				binary.LittleEndian.PutUint32(newBin[base+4*a:], math.Float32bits(float32(v+local[a])))
			}
		}
		shifted[ch.node] = true
		if len(ch.times) > report.Keys {
			report.Keys = len(ch.times)
		}
	}
	for node := range topmost {
		if !shifted[node] {
			return nil, nil, fmt.Errorf("motion: topmost animated node %q has no translation channel to bake the correction into", m.nodes[node].name)
		}
		report.CorrectedNodes = append(report.CorrectedNodes, m.nodes[node].name)
	}
	// Deterministic node order: file order.
	report.CorrectedNodes = report.CorrectedNodes[:0]
	for i, n := range m.nodes {
		if shifted[i] {
			report.CorrectedNodes = append(report.CorrectedNodes, n.name)
		}
	}

	corrected, err := joinMotion(raw, newBin, isGLB)
	if err != nil {
		return nil, nil, err
	}
	sum = sha256.Sum256(corrected)
	report.CorrectedSHA256 = hex.EncodeToString(sum[:])

	// Measure the delivered file, re-parsed — the same keys a player
	// consumes, with no offset added by the measurement.
	cm, err := ParseMotion(corrected)
	if err != nil {
		return nil, nil, fmt.Errorf("motion: corrected file does not re-parse: %w", err)
	}
	if report.CorrectedDrift, report.CorrectedSeparationMin, report.CorrectedSeparationMax, err = contactMeasure(cm, opts); err != nil {
		return nil, nil, err
	}
	return corrected, report, nil
}

type byteSpan struct{ start, end int }

func spansOverlap(a, b []byteSpan) bool {
	i, j := 0, 0
	for i < len(a) && j < len(b) {
		if a[i].end <= b[j].start {
			i++
			continue
		}
		if b[j].end <= a[i].start {
			j++
			continue
		}
		return true
	}
	return false
}

func accessorByteSpans(g *gltfFile, idx int) ([]byteSpan, error) {
	if idx < 0 || idx >= len(g.Accessors) {
		return nil, fmt.Errorf("accessor %d out of range", idx)
	}
	a := g.Accessors[idx]
	if a.BufferView < 0 || a.BufferView >= len(g.BufferViews) {
		return nil, fmt.Errorf("accessor %d bufferView %d out of range", idx, a.BufferView)
	}
	bv := g.BufferViews[a.BufferView]
	if bv.Buffer != 0 {
		return nil, fmt.Errorf("accessor %d is not in the embedded buffer", idx)
	}
	var compSize int
	switch a.ComponentType {
	case 5120, 5121:
		compSize = 1
	case 5122, 5123:
		compSize = 2
	case 5125, 5126:
		compSize = 4
	default:
		return nil, fmt.Errorf("accessor %d componentType %d unsupported", idx, a.ComponentType)
	}
	var rows, cols int
	switch a.Type {
	case "SCALAR":
		rows, cols = 1, 1
	case "VEC2":
		rows, cols = 2, 1
	case "VEC3":
		rows, cols = 3, 1
	case "VEC4":
		rows, cols = 4, 1
	case "MAT2":
		rows, cols = 2, 2
	case "MAT3":
		rows, cols = 3, 3
	case "MAT4":
		rows, cols = 4, 4
	default:
		return nil, fmt.Errorf("accessor %d type %q unsupported", idx, a.Type)
	}
	// glTF matrix columns are 4-byte aligned even for byte/short
	// component types; scalar/vector elements are packed.
	elemSize := rows * compSize
	if cols > 1 {
		colBytes := (rows*compSize + 3) &^ 3
		elemSize = colBytes * cols
	}
	if a.Count < 0 || a.ByteOffset < 0 || bv.ByteOffset < 0 || bv.ByteLength < 0 {
		return nil, fmt.Errorf("accessor %d has a negative count/offset/length", idx)
	}
	stride := bv.ByteStride
	if stride == 0 {
		stride = elemSize
	}
	if stride < elemSize {
		return nil, fmt.Errorf("accessor %d bufferView stride %d is smaller than element size %d", idx, stride, elemSize)
	}
	base := bv.ByteOffset + a.ByteOffset
	viewEnd := bv.ByteOffset + bv.ByteLength
	spans := make([]byteSpan, 0, a.Count)
	for k := 0; k < a.Count; k++ {
		start := base + k*stride
		end := start + elemSize
		if start < bv.ByteOffset || end > viewEnd {
			return nil, fmt.Errorf("accessor %d element %d range [%d,%d) is outside bufferView [%d,%d)",
				idx, k, start, end, bv.ByteOffset, viewEnd)
		}
		spans = append(spans, byteSpan{start: start, end: end})
	}
	return spans, nil
}

// checkContactBakeIsolation refuses to write any byte that another
// animation channel/take, input-time accessor, mesh/skin/image, other
// accessor descriptor (even a distinct index over the same range), or
// overlapping bufferView also reads. This is deliberately
// conservative: a false refusal leaves the delivered file untouched,
// while a false accept silently changes data outside the selected
// clip.
func checkContactBakeIsolation(g *gltfFile, animIdx int, written map[int]int, ownerSampler map[int]int, order []int) error {
	if len(order) == 0 {
		return nil
	}
	allSpans := make([][]byteSpan, len(g.Accessors))
	for i := range g.Accessors {
		spans, err := accessorByteSpans(g, i)
		if err != nil {
			return fmt.Errorf("motion: cannot prove byte-range isolation for accessor %d: %w", i, err)
		}
		allSpans[i] = spans
	}
	refuseUse := func(kind, animName string, channel int, acc int) error {
		return fmt.Errorf("motion: accessor %d is used as %s by clip %q channel %d; refusing to mutate shared animation data", acc, kind, animName, channel)
	}
	for ai, anim := range g.Animations {
		for ci, ch := range anim.Channels {
			if ch.Sampler < 0 || ch.Sampler >= len(anim.Samplers) {
				return fmt.Errorf("motion: clip %q channel %d sampler %d out of range", anim.Name, ci, ch.Sampler)
			}
			s := anim.Samplers[ch.Sampler]
			if _, ok := written[s.Input]; ok {
				return refuseUse("sampler input", anim.Name, ci, s.Input)
			}
			if owner, ok := written[s.Output]; ok && !(ai == animIdx && ci == owner) {
				return fmt.Errorf("motion: output accessor %d is shared with clip %q channel %d; refusing to mutate aliased take data", s.Output, anim.Name, ci)
			}
		}
		for si, s := range anim.Samplers {
			if _, ok := written[s.Input]; ok {
				return refuseUse("sampler input", anim.Name, si, s.Input)
			}
			if _, ok := written[s.Output]; ok {
				if !(ai == animIdx && si == ownerSampler[s.Output]) {
					return fmt.Errorf("motion: output accessor %d is shared with clip %q sampler %d; refusing to mutate aliased take data", s.Output, anim.Name, si)
				}
			}
		}
	}
	for _, mesh := range g.Meshes {
		for _, prim := range mesh.Primitives {
			for _, acc := range prim.Attributes {
				if _, ok := written[acc]; ok {
					return fmt.Errorf("motion: output accessor %d is referenced by mesh attributes; refusing to mutate mesh data", acc)
				}
			}
			if prim.Indices != nil {
				if _, ok := written[*prim.Indices]; ok {
					return fmt.Errorf("motion: output accessor %d is referenced by mesh indices; refusing to mutate mesh data", *prim.Indices)
				}
			}
			for _, target := range prim.Targets {
				for _, acc := range target {
					if _, ok := written[acc]; ok {
						return fmt.Errorf("motion: output accessor %d is referenced by mesh morph targets; refusing to mutate mesh data", acc)
					}
				}
			}
		}
	}
	for _, skin := range g.Skins {
		if skin.InverseBindMatrices != nil {
			if _, ok := written[*skin.InverseBindMatrices]; ok {
				return fmt.Errorf("motion: output accessor %d is referenced by skin inverseBindMatrices; refusing to mutate skin data", *skin.InverseBindMatrices)
			}
		}
	}
	for _, outIdx := range order {
		if outIdx < 0 || outIdx >= len(g.Accessors) {
			return fmt.Errorf("motion: output accessor %d out of range", outIdx)
		}
		wSpans := allSpans[outIdx]
		wView := g.Accessors[outIdx].BufferView
		for a := range g.Accessors {
			if a == outIdx {
				continue
			}
			if spansOverlap(wSpans, allSpans[a]) {
				return fmt.Errorf("motion: output accessor %d byte range overlaps accessor %d; refusing to mutate shared buffer bytes", outIdx, a)
			}
		}
		for bi, bv := range g.BufferViews {
			if bi == wView || bv.Buffer != 0 {
				continue
			}
			if bv.ByteOffset < 0 || bv.ByteLength < 0 {
				return fmt.Errorf("motion: bufferView %d has a negative offset/length", bi)
			}
			viewSpan := []byteSpan{{start: bv.ByteOffset, end: bv.ByteOffset + bv.ByteLength}}
			if spansOverlap(wSpans, viewSpan) {
				return fmt.Errorf("motion: output accessor %d byte range overlaps bufferView %d; refusing to mutate shared buffer bytes", outIdx, bi)
			}
		}
		for _, img := range g.Images {
			if img.BufferView == nil {
				continue
			}
			if *img.BufferView == wView {
				return fmt.Errorf("motion: output accessor %d bufferView %d is referenced by an image; refusing to mutate shared buffer bytes", outIdx, wView)
			}
		}
	}
	return nil
}

// splitMotion separates a glTF/GLB document from its embedded buffer.
func splitMotion(data []byte) (doc, bin []byte, isGLB bool, err error) {
	if len(data) >= 12 && string(data[:4]) == "glTF" {
		off := 12
		for off+8 <= len(data) {
			length := int(binary.LittleEndian.Uint32(data[off : off+4]))
			kind := string(data[off+4 : off+8])
			if off+8+length > len(data) {
				return nil, nil, false, fmt.Errorf("motion: truncated GLB chunk %q", kind)
			}
			switch kind {
			case "JSON":
				doc = data[off+8 : off+8+length]
			case "BIN\x00":
				bin = data[off+8 : off+8+length]
			}
			off += 8 + length
		}
		if doc == nil || bin == nil {
			return nil, nil, false, fmt.Errorf("motion: GLB needs JSON and BIN chunks to bake")
		}
		return doc, bin, true, nil
	}
	var g gltfFile
	if err := json.Unmarshal(data, &g); err != nil {
		return nil, nil, false, fmt.Errorf("motion: invalid glTF: %w", err)
	}
	if len(g.Buffers) != 1 || g.Buffers[0].URI == "" {
		return nil, nil, false, fmt.Errorf("motion: contact bake needs exactly one embedded buffer")
	}
	uri := g.Buffers[0].URI
	comma := strings.Index(uri, ",")
	if !strings.HasPrefix(uri, "data:") || comma < 0 || !strings.Contains(uri[:comma], ";base64") {
		return nil, nil, false, fmt.Errorf("motion: external buffer URI %q refused; bake must be self-contained", uri)
	}
	bin, err = base64.StdEncoding.DecodeString(uri[comma+1:])
	if err != nil {
		return nil, nil, false, fmt.Errorf("motion: embedded buffer: %w", err)
	}
	return data, bin, false, nil
}

// joinMotion reassembles the document with the modified buffer,
// preserving every other JSON field as written.
func joinMotion(raw map[string]json.RawMessage, bin []byte, isGLB bool) ([]byte, error) {
	if isGLB {
		raw["buffers"] = json.RawMessage(fmt.Sprintf(`[{"byteLength":%d}]`, len(bin)))
		js, err := marshalDoc(raw)
		if err != nil {
			return nil, err
		}
		for len(js)%4 != 0 {
			js = append(js, ' ')
		}
		padded := append([]byte(nil), bin...)
		for len(padded)%4 != 0 {
			padded = append(padded, 0)
		}
		out := make([]byte, 0, 12+8+len(js)+8+len(padded))
		out = append(out, []byte("glTF")...)
		out = binary.LittleEndian.AppendUint32(out, 2)
		out = binary.LittleEndian.AppendUint32(out, uint32(12+8+len(js)+8+len(padded)))
		out = binary.LittleEndian.AppendUint32(out, uint32(len(js)))
		out = append(out, []byte("JSON")...)
		out = append(out, js...)
		out = binary.LittleEndian.AppendUint32(out, uint32(len(padded)))
		out = append(out, []byte("BIN\x00")...)
		out = append(out, padded...)
		return out, nil
	}
	buffers := []map[string]any{{
		"byteLength": len(bin),
		"uri":        "data:application/octet-stream;base64," + base64.StdEncoding.EncodeToString(bin),
	}}
	encoded, err := json.Marshal(buffers)
	if err != nil {
		return nil, err
	}
	raw["buffers"] = encoded
	return marshalDoc(raw)
}

// marshalDoc renders the document with one-space indent, matching
// the committed fixture formatting (fixtures/motion-bake/generate.py
// json.dump(indent=1)), so a regenerated corrected fixture diffs
// only in the buffer.
func marshalDoc(raw map[string]json.RawMessage) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", " ")
	if err := enc.Encode(raw); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
