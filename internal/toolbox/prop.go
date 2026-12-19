package toolbox

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/kayiik/facet/internal/props"
)

// Static props (facet #128 follow-up): prop_create runs the pinned Sculta
// program (forma 0.4.6, `facet install sculta`) to export a GLB, and
// prop_inspect measures an exported GLB — or a mesh record — through
// internal/props, optionally with the pinned Hullyeah inspector
// (`facet install hullyeah`, 0.4.0).
//
// Creation never needs Hullyeah: inspection is an explicit opt-in on both
// tools, and only a request that asks for it fails when hullyeah is absent.
// Welding is likewise opt-in per request (weld:true is the explicit
// selection internal/props requires); without it the split mesh is
// preserved exactly and nothing is written unless output_path names a mesh
// record to write. The input file is only ever read, so its digest is
// unchanged by inspection or welding, which the result reports.

const (
	formaProgram    = "forma"
	hullyeahProgram = "hullyeah"
	// Pinned releases the integrations are written against; the component
	// installer refuses other versions of its own copies.
	scultaVersion   = "0.4.6"
	hullyeahVersion = "0.4.0"
)

type propCreateRequest struct {
	// Program is the inline forma program. It is deliberately not
	// named "source": that key is a path/media field to the MCP path
	// policy, which rewrote the program text as a relative path.
	Program        string `json:"program,omitempty"`
	SourcePath     string `json:"source_path,omitempty"`
	OutputPath     string `json:"output_path"`
	Name           string `json:"name,omitempty"`
	Overwrite      bool   `json:"overwrite,omitempty"`
	Inspect        bool   `json:"inspect,omitempty"`
	TimeoutSeconds int    `json:"timeout_seconds,omitempty"`
}

type propInspectRequest struct {
	InputPath      string          `json:"input_path,omitempty"`
	Mesh           json.RawMessage `json:"mesh,omitempty"`
	MeshPath       string          `json:"mesh_path,omitempty"`
	Weld           bool            `json:"weld,omitempty"`
	Tolerance      float64         `json:"tolerance,omitempty"`
	OutputPath     string          `json:"output_path,omitempty"`
	Overwrite      bool            `json:"overwrite,omitempty"`
	Inspect        bool            `json:"inspect,omitempty"`
	TimeoutSeconds int             `json:"timeout_seconds,omitempty"`
}

// propReport is the result's mesh measurement, mirroring props.Report.
func propReport(r props.Report) map[string]any {
	return map[string]any{
		"name": r.Name, "skinned": r.Skinned, "deforming": r.Deforming,
		// vertices/topology_vertices: welded position count.
		// render_vertices: serialized GLB vertices once split corner
		// attributes are honoured. Never conflated.
		"vertices": r.Vertices, "topology_vertices": r.TopologyVertices,
		"render_vertices": r.RenderVertices, "corners": r.Corners,
		"triangles": r.Triangles, "boundary_edges": r.BoundaryEdges,
		"seam_corners": r.SeamCorners, "volume": r.Volume,
	}
}

func fileDigest(path string) (string, int64, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", 0, err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), int64(len(data)), nil
}

// runProgramStdin runs a resolved program with stdin, keeping stdout and
// stderr apart so a JSON report on stdout is never corrupted.
func runProgramStdin(ctx context.Context, timeout time.Duration, program string, stdin []byte, args ...string) ([]byte, error) {
	resolved, err := lookPath(program)
	if err != nil {
		return nil, failure("dependency_missing",
			fmt.Sprintf("%s is not available; install the pinned component with: facet install %s",
				program, map[string]string{formaProgram: "sculta", hullyeahProgram: "hullyeah"}[program]), nil)
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := newCommand(ctx, resolved, args...)
	cmd.Stdin = bytes.NewReader(stdin)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err = cmd.Run()
	if ctx.Err() != nil {
		return nil, failure("command_timeout", timeoutMessage(program, timeout),
			map[string]any{"stderr": bounded(stderr.String())})
	}
	if err != nil && !exitedCleanly(cmd, err) {
		detail := strings.TrimSpace(stderr.String())
		if detail == "" {
			detail = strings.TrimSpace(stdout.String())
		}
		return nil, failure("command_failed", program+" failed",
			map[string]any{"stderr": bounded(detail), "error": bounded(err.Error())})
	}
	return stdout.Bytes(), nil
}

// programJSON runs a program and parses its single JSON report object.
func programJSON(ctx context.Context, timeout time.Duration, program string, stdin []byte, args ...string) (map[string]any, error) {
	out, err := runProgramStdin(ctx, timeout, program, stdin, args...)
	if err != nil {
		return nil, err
	}
	var report map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(out), &report); err != nil {
		return nil, failure("provider_response_invalid",
			program+" did not answer with a JSON report",
			map[string]any{"stdout": bounded(string(out))})
	}
	if ok, present := report["ok"].(bool); present && !ok {
		return nil, failure("command_failed", program+" reported failure",
			map[string]any{"report": report})
	}
	return report, nil
}

// hullyeahInspect runs the optional pinned inspector over a GLB file.
func hullyeahInspect(ctx context.Context, timeout time.Duration, path string) (map[string]any, error) {
	return programJSON(ctx, timeout, hullyeahProgram, nil, "inspect", "--json", path)
}

func doPropCreateContext(ctx context.Context, op string, data []byte) (any, []string, error) {
	var r propCreateRequest
	if err := decode(data, &r); err != nil {
		return nil, nil, err
	}
	source := r.Program
	switch {
	case strings.TrimSpace(r.Program) != "" && strings.TrimSpace(r.SourcePath) != "":
		return nil, nil, failure("invalid_request", "give program or source_path, not both", nil)
	case strings.TrimSpace(r.SourcePath) != "":
		if err := inputPath(r.SourcePath); err != nil {
			return nil, nil, err
		}
		body, err := os.ReadFile(r.SourcePath)
		if err != nil {
			return nil, nil, failure("input_not_found", "source_path cannot be read: "+bounded(err.Error()), nil)
		}
		source = string(body)
	case strings.TrimSpace(source) == "":
		return nil, nil, failure("invalid_request", "give program (a forma program) or source_path", nil)
	}
	if !strings.EqualFold(filepath.Ext(r.OutputPath), ".glb") {
		return nil, nil, failure("invalid_request", "output_path must name a .glb file", nil)
	}
	timeout, err := positiveTimeout(r.TimeoutSeconds, 120)
	if err != nil {
		return nil, nil, err
	}
	if err := outputPath(r.OutputPath, r.Overwrite, op == "estimate"); err != nil {
		return nil, nil, err
	}
	if op == "estimate" {
		return estimateResult([]string{"prop_create"}), nil, nil
	}

	// Export beside the destination, then publish, so a failed forma run
	// never leaves a partial prop at output_path.
	temp, cleanup, err := temporaryOutput(r.OutputPath)
	if err != nil {
		return nil, nil, err
	}
	defer cleanup()
	report, err := programJSON(ctx, timeout, formaProgram, []byte(source),
		"eval", "--no-fs", "--json", "--out", temp, "-")
	if err != nil {
		return nil, nil, err
	}
	exported, err := os.ReadFile(temp)
	if err != nil {
		return nil, nil, failure("command_failed", "forma reported success but wrote no GLB",
			map[string]any{"error": bounded(err.Error())})
	}
	mesh, err := props.ParseGLB(exported, r.Name)
	if err != nil {
		return nil, nil, failure("provider_response_invalid",
			"forma exported a GLB Facet cannot read as a prop: "+err.Error(), nil)
	}
	measured, err := props.Inspect(mesh)
	if err != nil {
		return nil, nil, failure("provider_response_invalid", err.Error(), nil)
	}
	if err := finalizeOutput(temp, r.OutputPath, r.Overwrite); err != nil {
		return nil, nil, err
	}
	digest, size, err := fileDigest(r.OutputPath)
	if err != nil {
		return nil, nil, failure("command_failed", "exported prop cannot be read back",
			map[string]any{"error": bounded(err.Error())})
	}
	result := map[string]any{
		"operation": "create", "provider": "sculta", "program": formaProgram,
		"version": scultaVersion, "output": r.OutputPath,
		"sha256": digest, "size_bytes": size,
		"mesh": propReport(measured), "forma": report,
	}
	if r.Inspect {
		inspected, err := hullyeahInspect(ctx, timeout, r.OutputPath)
		if err != nil {
			// The prop exists; say so rather than reporting the whole
			// run as failed and inviting a duplicate creation.
			return nil, nil, failure("dependency_missing",
				"prop was created at "+r.OutputPath+" but the requested Hullyeah inspection could not run: "+err.Error(),
				map[string]any{"output": r.OutputPath, "sha256": digest})
		}
		result["hullyeah"] = inspected
		result["hullyeah_version"] = hullyeahVersion
		result["hullyeah_scope"] = "original_input"
	}
	return result, nil, nil
}

func doPropInspectContext(ctx context.Context, op string, data []byte) (any, []string, error) {
	var r propInspectRequest
	if err := decode(data, &r); err != nil {
		return nil, nil, err
	}
	given := 0
	for _, set := range []bool{
		strings.TrimSpace(r.InputPath) != "",
		len(r.Mesh) > 0 && string(r.Mesh) != "null",
		strings.TrimSpace(r.MeshPath) != "",
	} {
		if set {
			given++
		}
	}
	if given != 1 {
		return nil, nil, failure("invalid_request",
			"give exactly one of input_path (a GLB), mesh (a mesh record) or mesh_path", nil)
	}
	if r.Inspect && strings.TrimSpace(r.InputPath) == "" {
		return nil, nil, failure("invalid_request",
			"inspect:true runs Hullyeah over a GLB file; give input_path", nil)
	}
	if r.Tolerance < 0 {
		return nil, nil, failure("invalid_request", "tolerance must not be negative", nil)
	}
	timeout, err := positiveTimeout(r.TimeoutSeconds, 120)
	if err != nil {
		return nil, nil, err
	}
	if r.OutputPath != "" {
		if samePath(r.OutputPath, r.InputPath) || samePath(r.OutputPath, r.MeshPath) {
			return nil, nil, failure("invalid_request",
				"output_path must differ from the input; the original is preserved", nil)
		}
		if err := outputPath(r.OutputPath, r.Overwrite, op == "estimate"); err != nil {
			return nil, nil, err
		}
	}

	var mesh props.Mesh
	input, digestBefore := "", ""
	switch {
	case strings.TrimSpace(r.InputPath) != "":
		if err := inputPath(r.InputPath); err != nil {
			return nil, nil, err
		}
		body, err := os.ReadFile(r.InputPath)
		if err != nil {
			return nil, nil, failure("input_not_found", "input_path cannot be read: "+bounded(err.Error()), nil)
		}
		sum := sha256.Sum256(body)
		digestBefore = hex.EncodeToString(sum[:])
		input = r.InputPath
		if mesh, err = props.ParseGLB(body, ""); err != nil {
			return nil, nil, failure("invalid_request", err.Error(), map[string]any{"path": r.InputPath})
		}
	default:
		var body []byte
		if len(r.Mesh) > 0 && string(r.Mesh) != "null" {
			body = r.Mesh
		} else {
			if err := inputPath(r.MeshPath); err != nil {
				return nil, nil, err
			}
			var err error
			if body, err = os.ReadFile(r.MeshPath); err != nil {
				return nil, nil, failure("input_not_found", "mesh_path cannot be read: "+bounded(err.Error()), nil)
			}
			sum := sha256.Sum256(body)
			digestBefore = hex.EncodeToString(sum[:])
			input = r.MeshPath
		}
		if err := json.Unmarshal(body, &mesh); err != nil {
			return nil, nil, failure("invalid_request", "mesh is not a mesh record: "+bounded(err.Error()), nil)
		}
	}
	if mesh.Name == "" {
		mesh.Name = "prop"
	}
	before, err := props.Inspect(mesh)
	if err != nil {
		return nil, nil, failure("invalid_request", err.Error(), nil)
	}
	if op == "estimate" {
		return estimateResult([]string{"prop_inspect"}), nil, nil
	}

	// Without explicit selection nothing welds — and a skinned actor,
	// whose weld props.Weld refuses outright, stays inspectable.
	welded := props.WeldResult{Mesh: mesh, Before: before, After: before}
	if r.Weld {
		var err error
		welded, err = props.Weld(mesh, props.WeldOptions{
			ExplicitlySelected: true, Tolerance: r.Tolerance,
		})
		if err != nil {
			if errors.Is(err, props.ErrSkinned) {
				return nil, nil, failure("invalid_request", err.Error(),
					map[string]any{"skinned": true})
			}
			if errors.Is(err, props.ErrDeforming) {
				return nil, nil, failure("invalid_request", err.Error(),
					map[string]any{"deforming": true})
			}
			return nil, nil, failure("invalid_request", err.Error(), nil)
		}
	}

	result := map[string]any{
		"operation": "inspect", "input": input,
		"before": propReport(before), "after": propReport(welded.After),
		"welded": welded.Welded,
		// Corner UVs and normals, in order, are the seam record: report
		// whether the weld carried them over untouched.
		"corners_preserved": cornersPreserved(mesh, welded.Mesh),
	}
	if digestBefore != "" {
		digestAfter, _, err := fileDigest(input)
		if err != nil {
			return nil, nil, failure("command_failed", "input cannot be re-read to verify its digest",
				map[string]any{"error": bounded(err.Error())})
		}
		result["input_sha256"] = digestBefore
		result["input_unchanged"] = digestAfter == digestBefore
	}
	if r.OutputPath != "" && welded.Mesh.LossyExport != "" &&
		!strings.EqualFold(filepath.Ext(r.OutputPath), ".glb") {
		return nil, nil, failure("invalid_request",
			"refusing lossy mesh-record export: "+welded.Mesh.LossyExport, nil)
	}
	if r.OutputPath != "" {
		// A .glb output is a downstream-usable prop: split corner
		// attributes are serialized as render vertices, preserved
		// exactly. Any other output is the mesh record JSON, which
		// carries the welded topology positions.
		var body []byte
		format := "mesh_record"
		if strings.EqualFold(filepath.Ext(r.OutputPath), ".glb") {
			var err error
			if body, err = props.WriteGLB(welded.Mesh); err != nil {
				return nil, nil, failure("invalid_request", err.Error(), nil)
			}
			format = "glb"
		} else {
			record, err := json.MarshalIndent(welded.Mesh, "", "  ")
			if err != nil {
				return nil, nil, failure("command_failed", err.Error(), nil)
			}
			body = append(record, '\n')
		}
		temp, cleanup, err := temporaryOutput(r.OutputPath)
		if err != nil {
			return nil, nil, err
		}
		defer cleanup()
		if err := os.WriteFile(temp, body, 0o644); err != nil {
			return nil, nil, failure("command_failed", "prop output could not be written",
				map[string]any{"error": bounded(err.Error())})
		}
		if err := finalizeOutput(temp, r.OutputPath, r.Overwrite); err != nil {
			return nil, nil, err
		}
		result["output"] = r.OutputPath
		result["output_format"] = format
	}
	if r.Inspect {
		inspected, err := hullyeahInspect(ctx, timeout, r.InputPath)
		if err != nil {
			return nil, nil, err
		}
		result["hullyeah"] = inspected
		result["hullyeah_version"] = hullyeahVersion
		result["hullyeah_scope"] = "original_input"
	}
	return result, nil, nil
}

// cornersPreserved reports whether every triangle corner kept its UV,
// normal and seam flag, in order, across a weld.
func cornersPreserved(before, after props.Mesh) bool {
	if len(before.Triangles) != len(after.Triangles) {
		return false
	}
	for t := range before.Triangles {
		for c := 0; c < 3; c++ {
			a, b := before.Triangles[t][c], after.Triangles[t][c]
			if a.UV != b.UV || a.Normal != b.Normal || a.Seam != b.Seam {
				return false
			}
		}
	}
	return true
}
